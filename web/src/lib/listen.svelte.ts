import { api } from './api';
import { instance } from './instance.svelte';
import { nextSpeed, pieceUrl, refusalOf, savedSpeed, saveSpeed, type ListenKind, type ListenSource } from './listen';
import { ApiError } from './types';

/** The app's one player for reading aloud (docs/speech.md): a page or a
 *  chat answer, one at a time, piece by piece. Each piece is the audio of a
 *  few sentences, fetched from its own address; the next is fetched while
 *  one plays, so the voice runs on without a wait. ListenBar.svelte shows
 *  it; Listen on a page and Read aloud on an answer start it. */
export class Listener {
  /** What is playing, or paused, or null when the player is closed. */
  source = $state.raw<ListenSource | null>(null);
  /** How many pieces it reads in; 0 until known. */
  pieces = $state(0);
  /** The piece playing, from 0. */
  index = $state(0);
  playing = $state(false);
  /** Waiting for the voice: the piece is being made or fetched. */
  waiting = $state(false);
  /** Played to its end. */
  finished = $state(false);
  /** Why it stopped, in words. */
  error = $state<string | null>(null);
  speed = $state(savedSpeed());

  /** Made on first use; a test hands in its own. */
  makeAudio: () => HTMLAudioElement = () => new Audio();

  #audio: HTMLAudioElement | null = null;
  #version: number | undefined;
  /** Each start counts one up, so what an earlier one awaits is let go. */
  #run = 0;
  #prefetched = new Set<number>();
  /** Piece 0 ended before the number of pieces was known. */
  #awaitingNext = false;
  /** A piece whose audio failed and was looked at once already. */
  #retried = -1;
  /** The page changed under the player: it starts again once counted. */
  #restarting = false;

  /** Whether this page or answer is the one in the player. */
  is(kind: ListenKind, id: string): boolean {
    return this.source?.kind === kind && this.source.id === id;
  }

  /** Whether this page or answer is playing now. */
  isPlaying(kind: ListenKind, id: string): boolean {
    return this.is(kind, id) && (this.playing || this.waiting);
  }

  /** Listen pressed: plays this, or, when it is what is in the player,
   *  pauses it or plays it on. */
  toggle(source: ListenSource) {
    if (!this.is(source.kind, source.id)) return this.start(source);
    if (this.finished) return this.#play(0);
    if (this.playing || this.waiting) this.pause();
    else this.resume();
  }

  /** Plays this from its start, in place of whatever played. */
  start(source: ListenSource) {
    this.stop();
    const run = ++this.#run;
    this.source = source;
    this.#version = source.version;
    this.#mediaSession(source.title);
    // The first piece is asked for at once, inside the press, as a browser
    // lets sound start only from one; how many there are comes alongside.
    this.#play(0);
    void this.#count(run);
  }

  pause() {
    this.#audio?.pause();
    this.playing = false;
    this.waiting = false;
  }

  resume() {
    if (!this.source) return;
    if (this.error || !this.#audio?.src) return this.#play(this.index);
    this.#playAudio(this.#run);
  }

  /** Closes the player. */
  stop() {
    this.#run++;
    const a = this.#audio;
    if (a) {
      a.pause();
      a.removeAttribute('src');
      a.load();
    }
    this.source = null;
    this.pieces = 0;
    this.index = 0;
    this.playing = false;
    this.waiting = false;
    this.finished = false;
    this.error = null;
    this.#version = undefined;
    this.#prefetched.clear();
    this.#awaitingNext = false;
    this.#retried = -1;
    this.#restarting = false;
  }

  next() {
    if (this.source && this.index + 1 < this.pieces) this.#play(this.index + 1);
  }

  /** Back to the start of this piece, or to the one before when it has only
   *  just begun. */
  previous() {
    const a = this.#audio;
    if (!this.source) return;
    if (a && a.currentTime > 3) {
      a.currentTime = 0;
      return;
    }
    this.#play(Math.max(0, this.index - 1));
  }

  /** The next speed, kept for next time. */
  cycleSpeed() {
    this.speed = nextSpeed(this.speed);
    saveSpeed(this.speed);
    if (this.#audio) {
      this.#audio.defaultPlaybackRate = this.speed;
      this.#audio.playbackRate = this.speed;
    }
  }

  async #count(run: number) {
    const source = this.source!;
    try {
      const info = await api.speech(source.kind, source.id);
      if (run !== this.#run) return;
      if (info.pieces === 0) return this.#fail('There is nothing here to read aloud.');
      // The page changed since it was shown: read what it says now.
      if (source.kind === 'page' && info.version !== undefined && this.#version !== undefined && info.version !== this.#version) {
        this.#version = info.version;
        this.pieces = info.pieces;
        return this.#play(0);
      }
      this.#version ??= info.version;
      this.pieces = info.pieces;
      if (this.#restarting) {
        this.#restarting = false;
        return this.#play(0);
      }
      if (this.#awaitingNext) {
        this.#awaitingNext = false;
        return this.#ended();
      }
      this.#prefetch(this.index + 1);
    } catch (err) {
      if (run !== this.#run) return;
      if (err instanceof ApiError) this.#refused(err.status, err.code, err.message);
      else this.#fail('The voice could not be reached; try again in a minute.');
    }
  }

  #element(): HTMLAudioElement {
    if (this.#audio) return this.#audio;
    const a = this.makeAudio();
    a.preload = 'auto';
    a.addEventListener('playing', () => {
      this.waiting = false;
      this.playing = true;
    });
    a.addEventListener('waiting', () => {
      if (this.source) this.waiting = true;
    });
    a.addEventListener('pause', () => {
      // Paused from outside: the keyboard's media keys, the phone's lock
      // screen. A piece ending pauses too, and plays on from 'ended'.
      if (!a.ended) this.playing = false;
    });
    a.addEventListener('ended', () => this.#ended());
    a.addEventListener('error', () => void this.#failed(this.#run, this.index));
    this.#audio = a;
    return a;
  }

  #play(n: number) {
    const source = this.source;
    if (!source) return;
    const a = this.#element();
    this.index = n;
    this.finished = false;
    this.error = null;
    this.waiting = true;
    a.src = pieceUrl(source, n, this.#version ?? null);
    // A new source resets the rate to the default one: set both.
    a.defaultPlaybackRate = this.speed;
    a.playbackRate = this.speed;
    this.#playAudio(this.#run);
    this.#prefetch(n + 1);
  }

  #playAudio(run: number) {
    const a = this.#audio;
    if (!a) return;
    this.waiting = true;
    a.play().catch((err: unknown) => {
      if (run !== this.#run) return;
      // The browser would not start sound without a press: wait for one.
      // Anything else arrives as the element's error.
      if (err instanceof DOMException && err.name === 'NotAllowedError') {
        this.waiting = false;
        this.playing = false;
      }
    });
  }

  /** Asks for piece n before it is needed, so the voice has made it by the
   *  time the one before ends. What comes back is kept by the browser and
   *  the server; a failure is left for when the piece is played. */
  #prefetch(n: number) {
    const source = this.source;
    if (!source || n >= this.pieces || this.#prefetched.has(n)) return;
    this.#prefetched.add(n);
    const run = this.#run;
    void fetch(pieceUrl(source, n, this.#version ?? null), { credentials: 'same-origin' })
      .then((r) => (r.ok && run === this.#run ? r.arrayBuffer() : undefined))
      .catch(() => undefined);
  }

  #ended() {
    if (!this.source) return;
    if (this.pieces === 0) {
      this.#awaitingNext = true;
      return;
    }
    if (this.index + 1 < this.pieces) return this.#play(this.index + 1);
    this.playing = false;
    this.waiting = false;
    this.finished = true;
  }

  /** The audio element could not play a piece: the answer was words, not
   *  sound. Ask for them, and say them; or, when the page changed, start
   *  again with what it says now. */
  async #failed(run: number, n: number) {
    const source = this.source;
    if (!source || run !== this.#run) return;
    let response: Response;
    try {
      response = await fetch(pieceUrl(source, n, this.#version ?? null), { credentials: 'same-origin' });
    } catch {
      if (run === this.#run) this.#fail('The voice could not be reached; try again in a minute.');
      return;
    }
    if (run !== this.#run) return;
    if (response.ok) {
      // It works now (the voice was busy a moment ago): play it, once.
      if (this.#retried !== n) {
        this.#retried = n;
        return this.#play(n);
      }
      return this.#fail('This piece could not be played.');
    }
    const r = await refusalOf(response);
    if (run !== this.#run) return;
    if (r.status === 409 && source.kind === 'page') {
      // Read what the page says now, from its start, at its new version.
      this.#version = undefined;
      this.pieces = 0;
      this.#prefetched.clear();
      this.waiting = true;
      this.#restarting = true;
      void this.#count(run);
      return;
    }
    this.#refused(r.status, r.code, r.message);
  }

  #refused(status: number, code: string, message: string) {
    if (code === 'speech_off' && instance.current) {
      // Listen goes until the service says it speaks again.
      instance.current = { ...instance.current, speech: false };
    }
    this.#fail(status === 404 && code !== 'speech_off' ? 'This is no longer here to read aloud.' : message);
  }

  #fail(message: string) {
    this.#audio?.pause();
    this.playing = false;
    this.waiting = false;
    this.error = message;
  }

  /** The phone's lock screen and the keyboard's media keys work the player. */
  #mediaSession(title: string) {
    if (typeof navigator === 'undefined' || !('mediaSession' in navigator) || typeof MediaMetadata === 'undefined') return;
    const ms = navigator.mediaSession;
    ms.metadata = new MediaMetadata({ title, artist: 'CoDNA' });
    const handlers: [MediaSessionAction, () => void][] = [
      ['play', () => this.resume()],
      ['pause', () => this.pause()],
      ['stop', () => this.stop()],
      ['nexttrack', () => this.next()],
      ['previoustrack', () => this.previous()],
    ];
    for (const [action, handler] of handlers) {
      try {
        ms.setActionHandler(action, handler);
      } catch {
        // An action this browser does not take.
      }
    }
  }
}

export const listen = new Listener();
