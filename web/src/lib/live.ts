import { api } from './api';
import { ApiError } from './types';

/** Live updates: the open page hears that something this person can see, or
 *  something waiting on them, has changed (GET /api/me/live, server-sent
 *  events), and looks again -- the badge, the tree, the page's own lists --
 *  rather than show what it loaded until the next reload. It also looks again
 *  when the tab comes back into view.
 *
 *  The stream says "access" or "inbox", and everyone listening here fetches
 *  again whichever it was: joining a group arrives as news but changes what
 *  can be seen, and telling the two apart page by page would miss such cases
 *  to save a few requests on something that happens rarely.
 *
 *  Connected only while the tab is visible. A hidden tab looks again when it
 *  is shown anyway, and a stream per background tab would use up the six
 *  connections a browser allows one site over HTTP/1.1.
 *
 *  The page a tab has open can be watched on the same stream: it is told the
 *  version of that document that is current as the stream opens, and again
 *  whenever it changes, or that the document is gone for this person. One
 *  stream, so watching costs no connection; changing what is watched opens
 *  it again. */

type Listener = () => void;

/** What the stream says of the watched document: its current version, or
 *  that this person cannot read it any more -- deleted, or no longer shared. */
export type Watched = { id: string; version: number; gone?: undefined } | { id: string; gone: true; version?: undefined };
type Watcher = { id: string; fn: (w: Watched) => void; state?: () => void; sources?: (what: 'document' | 'state') => void };

/** How long a burst of changes settles before anyone looks: a share is an
 *  "access" and an "inbox" at once, and the page should fetch once. */
const SETTLE_MS = 300;
/** Between tries after the stream was refused -- a proxy's 502 while the
 *  server restarts, say -- doubling up to the most. */
const RETRY_MIN_MS = 2_000;
const RETRY_MAX_MS = 60_000;
/** EventSource.CLOSED, without needing EventSource to exist to read it. */
const CLOSED = 2;

export interface LiveDeps {
  /** Opens the stream. */
  connect: (url: string) => EventSource;
  /** Whether anyone is still signed in. No means stop, for good. */
  signedIn: () => Promise<boolean>;
}

async function signedIn(): Promise<boolean> {
  try {
    await api.me();
    return true;
  } catch (err) {
    // Only a clear "not signed in" stops; a server that is away is tried again.
    return !(err instanceof ApiError && err.isUnauthenticated);
  }
}

export class Live {
  #deps: LiveDeps;
  #listeners = new Set<Listener>();
  #commentListeners = new Set<() => void>();
  #chatListeners = new Set<() => void>();
  #source: EventSource | null = null;
  #running = false;
  /** Counts starts and stops, so an answer that arrives after either is
   *  known to be about a run that is over. */
  #run = 0;
  /** Whether a stream has opened since start: another opening means the
   *  connection was lost in between, and with it whatever was said. */
  #opened = false;
  #settle: ReturnType<typeof setTimeout> | undefined;
  #retry: ReturnType<typeof setTimeout> | undefined;
  #delay = RETRY_MIN_MS;
  #watcher: Watcher | null = null;
  /** The document the open stream watches, or null. */
  #watching: string | null = null;
  #rewatch = false;

  constructor(deps: Partial<LiveDeps> = {}) {
    this.#deps = { connect: (url) => new EventSource(url), signedIn, ...deps };
  }

  /** Starts listening for whoever is signed in; returns how to stop. */
  start(): () => void {
    if (!this.#running) {
      this.#running = true;
      this.#run++;
      this.#opened = false;
      this.#delay = RETRY_MIN_MS;
      document.addEventListener('visibilitychange', this.#onVisibility);
      this.#connect();
    }
    return () => this.stop();
  }

  /** Stops listening: signing out, or the layout going away. */
  stop() {
    this.#running = false;
    this.#run++;
    document.removeEventListener('visibilitychange', this.#onVisibility);
    this.#disconnect();
    clearTimeout(this.#settle);
    this.#settle = undefined;
  }

  /** Calls `fn` whenever there may be something new to show; returns how to
   *  stop. Meant to be returned from an $effect. */
  subscribe(fn: Listener): () => void {
    this.#listeners.add(fn);
    return () => {
      this.#listeners.delete(fn);
    };
  }

  /** Calls `fn` whenever the comments of the watched page may have changed
   *  (adr/0048), and when the stream comes back after a gap. */
  comments(fn: () => void): () => void {
    this.#commentListeners.add(fn);
    return () => {
      this.#commentListeners.delete(fn);
    };
  }

  /** Calls `fn` whenever an answer of the person's chat may have started,
   *  ended or come to wait on them (adr/0070), and when the stream comes back
   *  after a gap. Nothing else hears of it: a chat answering does not make
   *  every page look again. */
  chat(fn: () => void): () => void {
    this.#chatListeners.add(fn);
    return () => {
      this.#chatListeners.delete(fn);
    };
  }

  #chatChanged() {
    for (const fn of this.#chatListeners) {
      try {
        fn();
      } catch (err) {
        console.warn('live chat listener failed', err);
      }
    }
  }

  #commentsChanged() {
    for (const fn of this.#commentListeners) {
      try {
        fn();
      } catch (err) {
        console.warn('live comments listener failed', err);
      }
    }
  }

  /** Watches one document, the page this tab shows, in place of any other;
   *  `fn` hears its version as the stream opens and whenever it changes,
   *  and `state` that what its dashboard keeps changed (adr/0042).
   *  Returns how to stop. Meant to be returned from an $effect. */
  watch(id: string, fn: (w: Watched) => void, state?: () => void, sources?: (what: 'document' | 'state') => void): () => void {
    const watcher = { id, fn, state, sources };
    this.#watcher = watcher;
    this.#watchChanged();
    return () => {
      if (this.#watcher !== watcher) return;
      this.#watcher = null;
      this.#watchChanged();
    };
  }

  /** Opens the stream again watching what is now wanted -- once, however
   *  many times that changed in one go: leaving one page for the next is a
   *  stop and a start within the same update. */
  #watchChanged() {
    if (this.#rewatch) return;
    this.#rewatch = true;
    queueMicrotask(() => {
      this.#rewatch = false;
      const want = this.#watcher?.id ?? null;
      if (want === this.#watching || !this.#source) return;
      // Not a lost connection, so nothing was missed for anyone else.
      this.#source.close();
      this.#source = null;
      this.#opened = false;
      this.#connect();
    });
  }

  #onVisibility = () => {
    if (document.visibilityState === 'visible') {
      // Back in view: a fresh try, rather than wait out a retry.
      clearTimeout(this.#retry);
      this.#retry = undefined;
      this.#connect();
      this.#changed();
      this.#chatChanged();
    } else {
      this.#disconnect();
    }
  };

  #connect() {
    if (!this.#running || this.#source || this.#retry !== undefined) return;
    if (document.visibilityState !== 'visible') return;
    const watching = this.#watcher?.id ?? null;
    const source = this.#deps.connect(watching ? `/api/me/live?watch=${encodeURIComponent(watching)}` : '/api/me/live');
    this.#source = source;
    this.#watching = watching;
    source.onopen = () => {
      this.#delay = RETRY_MIN_MS;
      if (this.#opened) {
        this.#changed();
        this.#commentsChanged();
        this.#chatChanged();
      }
      this.#opened = true;
    };
    source.addEventListener('changed', (e) => {
      let what: string | undefined;
      try {
        what = (JSON.parse((e as MessageEvent<string>).data) as { what?: string }).what;
      } catch {
        what = undefined;
      }
      if (what === 'chat') this.#chatChanged();
      else this.#changed();
    });
    source.addEventListener('document', (e) => {
      let said: Watched;
      try {
        said = JSON.parse((e as MessageEvent<string>).data) as Watched;
      } catch {
        return;
      }
      const watcher = this.#watcher;
      if (!watcher || said.id !== watcher.id) return; // about a page since left
      try {
        watcher.fn(said);
      } catch (err) {
        console.warn('live update watcher failed', err);
      }
    });
    // What the watched page keeps of what people change in its dashboard
    // changed (adr/0042): only that it did, so the page asks again.
    source.addEventListener('state', (e) => {
      let said: { id?: string };
      try {
        said = JSON.parse((e as MessageEvent<string>).data) as { id?: string };
      } catch {
        return;
      }
      const watcher = this.#watcher;
      if (!watcher || said.id !== watcher.id) return;
      try {
        watcher.state?.();
      } catch (err) {
        console.warn('live update watcher failed', err);
      }
    });
    // The watched page's comments changed (adr/0048): only that.
    source.addEventListener('comments', (e) => {
      let said: { id?: string };
      try {
        said = JSON.parse((e as MessageEvent<string>).data) as { id?: string };
      } catch {
        return;
      }
      if (!this.#watcher || said.id !== this.#watcher.id) return;
      this.#commentsChanged();
    });
    // A data page the watched dashboard draws from changed (adr/0042): a
    // new version of one, or what one keeps.
    source.addEventListener('sources', (e) => {
      let said: { id?: string; what?: string };
      try {
        said = JSON.parse((e as MessageEvent<string>).data) as { id?: string; what?: string };
      } catch {
        return;
      }
      const watcher = this.#watcher;
      if (!watcher || said.id !== watcher.id) return;
      try {
        watcher.sources?.(said.what === 'state' ? 'state' : 'document');
      } catch (err) {
        console.warn('live update watcher failed', err);
      }
    });
    // A dropped connection the browser retries by itself. A refused one --
    // any answer but a stream -- it gives up on, and so it is ours to retry.
    source.onerror = () => {
      if (source.readyState === CLOSED) this.#refused(source);
    };
  }

  #refused(source: EventSource) {
    source.close();
    if (this.#source !== source) return;
    this.#source = null;
    if (!this.#running || this.#retry !== undefined) return;
    this.#retry = setTimeout(() => void this.#tryAgain(), this.#delay);
    this.#delay = Math.min(this.#delay * 2, RETRY_MAX_MS);
  }

  /** Whether anyone is still signed in is asked only after the wait, not
   *  when the stream is refused: a page navigating away has its stream
   *  refused too, and would otherwise ask on every navigation. */
  async #tryAgain() {
    this.#retry = undefined;
    const run = this.#run;
    const yes = await this.#deps.signedIn();
    if (run !== this.#run) return; // stopped, and perhaps started for someone else
    if (yes) this.#connect();
    else this.stop();
  }

  #disconnect() {
    this.#source?.close();
    this.#source = null;
    this.#watching = null;
    clearTimeout(this.#retry);
    this.#retry = undefined;
  }

  #changed() {
    if (!this.#running || this.#settle !== undefined) return;
    this.#settle = setTimeout(() => {
      this.#settle = undefined;
      for (const fn of [...this.#listeners]) {
        try {
          fn();
        } catch (err) {
          // One page's failure to look again is not another's.
          console.warn('live update listener failed', err);
        }
      }
    }, SETTLE_MS);
  }
}

export const live = new Live();
