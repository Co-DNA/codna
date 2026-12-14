import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Live, type Watched } from './live';

/** An EventSource the test drives: it opens, says something changed, drops,
 *  or is refused, when told to. */
class FakeSource {
  static made: FakeSource[] = [];
  readyState = 0;
  closed = false;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  #changed: ((e?: { data: string }) => void)[] = [];
  #document: ((e: { data: string }) => void)[] = [];

  constructor(public url: string) {
    FakeSource.made.push(this);
  }
  addEventListener(type: string, fn: (e: { data: string }) => void) {
    if (type === 'changed') this.#changed.push(fn as (e?: { data: string }) => void);
    if (type === 'document') this.#document.push(fn);
  }
  close() {
    this.closed = true;
    this.readyState = 2;
  }

  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  changed(what?: string) {
    this.#changed.forEach((fn) => fn(what ? { data: JSON.stringify({ what }) } : undefined));
  }
  document(said: object) {
    this.#document.forEach((fn) => fn({ data: JSON.stringify(said) }));
  }
  /** The connection dropped; the browser is trying again by itself. */
  drop() {
    this.readyState = 0;
    this.onerror?.();
  }
  /** Any answer but a stream: the browser gives up. */
  refuse() {
    this.readyState = 2;
    this.onerror?.();
  }
}

function setVisibility(state: 'visible' | 'hidden') {
  Object.defineProperty(document, 'visibilityState', { value: state, configurable: true });
  document.dispatchEvent(new Event('visibilitychange'));
}

const latest = () => FakeSource.made[FakeSource.made.length - 1];

describe('live updates', () => {
  let signedIn: boolean;
  let live: Live;
  let looks: number;

  beforeEach(() => {
    vi.useFakeTimers();
    FakeSource.made = [];
    signedIn = true;
    looks = 0;
    Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
    live = new Live({
      connect: (url) => new FakeSource(url) as unknown as EventSource,
      signedIn: async () => signedIn,
    });
    live.subscribe(() => looks++);
  });

  afterEach(() => {
    live.stop();
    vi.useRealTimers();
  });

  it('listens on the stream, and looks again once for a burst of changes', () => {
    live.start();
    expect(FakeSource.made).toHaveLength(1);
    expect(latest().url).toBe('/api/me/live');
    latest().open();
    vi.advanceTimersByTime(1000);
    expect(looks).toBe(0); // opening is not news

    latest().changed();
    latest().changed();
    latest().changed();
    vi.advanceTimersByTime(299);
    expect(looks).toBe(0);
    vi.advanceTimersByTime(1);
    expect(looks).toBe(1);
  });

  it("tells the chat alone that an answer of the person's chat changed", () => {
    let chats = 0;
    live.chat(() => chats++);
    live.start();
    latest().open();
    latest().changed('chat');
    vi.advanceTimersByTime(1000);
    expect(chats).toBe(1);
    expect(looks).toBe(0); // no other page looks again

    latest().changed('inbox');
    vi.advanceTimersByTime(1000);
    expect(looks).toBe(1);
    expect(chats).toBe(1);

    // Back after a gap, the chat looks again too.
    latest().drop();
    latest().open();
    expect(chats).toBe(2);
  });

  it('looks again after the connection drops and comes back, since it may have missed something', () => {
    live.start();
    latest().open();
    latest().drop();
    latest().open();
    vi.advanceTimersByTime(300);
    expect(looks).toBe(1);
    expect(FakeSource.made).toHaveLength(1); // the browser reconnected the same one
  });

  it('lets go of the stream while the tab is hidden, and looks again when it is shown', () => {
    live.start();
    const first = latest();
    first.open();
    setVisibility('hidden');
    expect(first.closed).toBe(true);
    setVisibility('visible');
    expect(FakeSource.made).toHaveLength(2);
    vi.advanceTimersByTime(300);
    expect(looks).toBe(1);
  });

  it('tries again later when refused while still signed in', async () => {
    live.start();
    latest().refuse();
    await vi.advanceTimersByTimeAsync(0);
    expect(FakeSource.made).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(2000);
    expect(FakeSource.made).toHaveLength(2);
    // And waits longer each time.
    latest().refuse();
    await vi.advanceTimersByTimeAsync(2000);
    expect(FakeSource.made).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(2000);
    expect(FakeSource.made).toHaveLength(3);
  });

  it('asks nothing when the stream is refused on the way out of the page', async () => {
    let asked = 0;
    live = new Live({
      connect: (url) => new FakeSource(url) as unknown as EventSource,
      signedIn: async () => (asked++, true),
    });
    live.start();
    latest().refuse(); // a navigation aborts the stream...
    live.stop(); // ...and the layout goes away
    await vi.advanceTimersByTimeAsync(120_000);
    expect(asked).toBe(0);
    expect(FakeSource.made).toHaveLength(1);
  });

  it('does not try again while hidden, and does when shown', async () => {
    live.start();
    latest().refuse();
    setVisibility('hidden');
    await vi.advanceTimersByTimeAsync(120_000);
    expect(FakeSource.made).toHaveLength(1);
    setVisibility('visible');
    expect(FakeSource.made).toHaveLength(2);
  });

  it('stops for good when refused because nobody is signed in', async () => {
    live.start();
    signedIn = false;
    latest().refuse();
    await vi.advanceTimersByTimeAsync(120_000);
    setVisibility('hidden');
    setVisibility('visible');
    await vi.advanceTimersByTimeAsync(120_000);
    expect(FakeSource.made).toHaveLength(1);
  });

  it('closes the stream when stopped, as on signing out', () => {
    const stop = live.start();
    const source = latest();
    source.open();
    stop();
    expect(source.closed).toBe(true);
    source.changed();
    vi.advanceTimersByTime(1000);
    expect(looks).toBe(0);
  });

  describe('watching the open page', () => {
    let heard: Watched[];
    const hear = (w: Watched) => heard.push(w);
    beforeEach(() => (heard = []));

    it('opens the stream again watching it, and hears its versions', async () => {
      live.start();
      latest().open();
      live.watch('doc-1', hear);
      await Promise.resolve();
      expect(FakeSource.made).toHaveLength(2);
      expect(FakeSource.made[0].closed).toBe(true);
      expect(latest().url).toBe('/api/me/live?watch=doc-1');
      latest().open();
      latest().document({ id: 'doc-1', version: 3 });
      latest().document({ id: 'doc-1', gone: true });
      expect(heard).toEqual([{ id: 'doc-1', version: 3 }, { id: 'doc-1', gone: true }]);
      // Choosing what to watch is not a lost connection: nobody else looks.
      vi.advanceTimersByTime(1000);
      expect(looks).toBe(0);
    });

    it('moves from one page to the next with one new stream', async () => {
      live.start();
      latest().open();
      const stop = live.watch('doc-1', hear);
      await Promise.resolve();
      latest().open();
      stop();
      live.watch('doc-2', hear);
      await Promise.resolve();
      expect(FakeSource.made.map((s) => s.url)).toEqual(['/api/me/live', '/api/me/live?watch=doc-1', '/api/me/live?watch=doc-2']);
      // A word about the page left behind, still on its way, is not heard.
      latest().document({ id: 'doc-1', version: 9 });
      expect(heard).toEqual([]);
    });

    it('watches nothing once stopped, and a stale stop does not undo a newer watch', async () => {
      live.start();
      const first = live.watch('doc-1', hear);
      await Promise.resolve();
      live.watch('doc-2', hear);
      first();
      await Promise.resolve();
      expect(latest().url).toBe('/api/me/live?watch=doc-2');
      live.watch('doc-2', hear)();
      await Promise.resolve();
      expect(latest().url).toBe('/api/me/live');
    });

    it('watches while hidden by connecting when shown', async () => {
      live.start();
      setVisibility('hidden');
      live.watch('doc-1', hear);
      await Promise.resolve();
      expect(FakeSource.made).toHaveLength(1);
      setVisibility('visible');
      expect(latest().url).toBe('/api/me/live?watch=doc-1');
    });
  });
});
