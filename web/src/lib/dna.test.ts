import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { signin, start } from './dna.js';

/** The sign-in helix (dna.js) owns time: it plays once when it is on
 *  screen, never while the tab is hidden, the same at 60 and 120 Hz, not at
 *  all under reduced motion, and stop() takes back everything it set up.
 *  Once it has ended it moves only as the pointer does.
 *  The browser's observers, media queries and frames are stood in for here,
 *  so what it leaves behind can be counted. */

type Media = { matches: boolean; listeners: Set<() => void> };
let observers: Set<object>;
let io: ((entries: unknown[]) => void) | null;
let mo: (() => void) | null;
let frames: Map<number, (t: number) => void>;
let media: Map<string, Media>;
let visibility: Set<() => void>;
let hidden: boolean;
let reduce: boolean;

class Observer {
  constructor(public cb: (...a: unknown[]) => void, public kind: string) {}
  observe() {
    observers.add(this);
    if (this.kind === 'io') io = this.cb as typeof io;
    if (this.kind === 'mo') mo = this.cb as typeof mo;
  }
  disconnect() {
    observers.delete(this);
  }
}

function canvas(): HTMLCanvasElement {
  const el = document.createElement('canvas');
  document.body.append(el);
  // Every drawing call is accepted and does nothing.
  const ctx = new Proxy({}, { get: (_, key) => (key === 'canvas' ? el : () => {}) });
  el.getContext = (() => ctx) as unknown as HTMLCanvasElement['getContext'];
  el.getBoundingClientRect = () => ({ width: 480, height: 320, top: 0, left: 0, right: 480, bottom: 320, x: 0, y: 0, toJSON() {} });
  return el;
}

/** The canvas comes on screen, as the IntersectionObserver reports it. */
const onScreen = () => io?.([{ isIntersecting: true, boundingClientRect: { height: 320 }, intersectionRect: { height: 320 } }]);

/** Runs frames every `ms` until none is asked for, or `limit` frames. */
function play(ms: number, limit = 5000): { frames: number; elapsed: number } {
  let now = 1000;
  let n = 0;
  while (frames.size && n < limit) {
    const [id, cb] = frames.entries().next().value!;
    frames.delete(id);
    now += ms;
    cb(now);
    n++;
  }
  return { frames: n, elapsed: (n - 1) * ms };
}

beforeEach(() => {
  observers = new Set();
  frames = new Map();
  media = new Map();
  visibility = new Set();
  io = mo = null;
  hidden = false;
  reduce = false;
  let next = 0;
  vi.useFakeTimers();
  vi.stubGlobal('ResizeObserver', class extends Observer { constructor(cb: () => void) { super(cb, 'ro'); } });
  vi.stubGlobal('IntersectionObserver', class extends Observer { constructor(cb: () => void) { super(cb, 'io'); } });
  vi.stubGlobal('MutationObserver', class extends Observer { constructor(cb: () => void) { super(cb, 'mo'); } });
  vi.stubGlobal('requestAnimationFrame', (cb: (t: number) => void) => {
    frames.set(++next, cb);
    return next;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => frames.delete(id));
  vi.stubGlobal('matchMedia', (q: string) => {
    let m = media.get(q);
    if (!m) {
      const entry: Media = { matches: q.includes('reduced-motion') ? reduce : false, listeners: new Set() };
      m = entry;
      media.set(q, entry);
    }
    const entry = m;
    return {
      get matches() { return entry.matches; },
      addEventListener: (_: string, fn: () => void) => entry.listeners.add(fn),
      removeEventListener: (_: string, fn: () => void) => entry.listeners.delete(fn),
    };
  });
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
  const add = document.addEventListener.bind(document);
  const remove = document.removeEventListener.bind(document);
  vi.spyOn(document, 'addEventListener').mockImplementation((type: string, fn: EventListenerOrEventListenerObject, opts?: boolean | AddEventListenerOptions) => {
    if (type === 'visibilitychange') visibility.add(fn as () => void);
    add(type, fn, opts);
  });
  vi.spyOn(document, 'removeEventListener').mockImplementation((type: string, fn: EventListenerOrEventListenerObject, opts?: boolean | EventListenerOptions) => {
    if (type === 'visibilitychange') visibility.delete(fn as () => void);
    remove(type, fn, opts);
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = '';
});

const listening = () => [...media.values()].reduce((n, m) => n + m.listeners.size, 0);

/** The pointer moves, as a mouse unless said otherwise. */
const point = (clientX: number, pointerType = 'mouse') =>
  window.dispatchEvent(Object.assign(new Event('pointermove'), { clientX, clientY: 100, pointerType }));

describe('the sign-in helix', () => {
  it('waits until it is on screen, and stop() leaves no observer, listener, timer or frame', () => {
    const states: string[] = [];
    const dna = start(canvas(), { scene: signin, tokens: { bg: '--bg-sunken' }, onstate: (s: string) => states.push(s) });
    expect(frames.size).toBe(0);
    expect(states.at(-1)).toBe('waiting');
    onScreen();
    expect(frames.size).toBe(1);
    expect(states.at(-1)).toBe('playing');
    // A theme change while it plays sets a timer to read the colours again.
    mo?.();
    expect(observers.size).toBe(3);
    expect(listening()).toBeGreaterThan(0);
    expect(visibility.size).toBe(1);

    dna.stop();
    expect(observers.size).toBe(0);
    expect(listening()).toBe(0);
    expect(visibility.size).toBe(0);
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('plays once, for the same time at 60 and 120 Hz, and then rests', () => {
    const at60: string[] = [];
    const a = start(canvas(), { scene: signin, onstate: (s: string) => at60.push(s) });
    onScreen();
    const sixty = play(1000 / 60);
    a.stop();

    const at120: string[] = [];
    const b = start(canvas(), { scene: signin, onstate: (s: string) => at120.push(s) });
    onScreen();
    const oneTwenty = play(1000 / 120);
    b.stop();

    expect(at60.at(-1)).toBe('ended');
    expect(at120.at(-1)).toBe('ended');
    // About 4.7 s either way, and under the 5 s that would need a pause
    // control (WCAG 2.2.2); at 120 Hz in twice the frames.
    expect(sixty.elapsed).toBeGreaterThan(4000);
    expect(sixty.elapsed).toBeLessThan(5000);
    expect(Math.abs(oneTwenty.elapsed - sixty.elapsed)).toBeLessThan(40);
    expect(oneTwenty.frames).toBeGreaterThan(sixty.frames * 1.9);
  });

  it('stops its clock while the tab is hidden, and goes on when it is shown', () => {
    const dna = start(canvas(), { scene: signin });
    onScreen();
    expect(frames.size).toBe(1);
    hidden = true;
    for (const fn of visibility) fn();
    expect(frames.size).toBe(0);
    hidden = false;
    for (const fn of visibility) fn();
    expect(frames.size).toBe(1);
    dna.stop();
  });

  it('under reduced motion, draws the finished frame and asks for none', () => {
    reduce = true;
    const states: string[] = [];
    const dna = start(canvas(), { scene: signin, onstate: (s: string) => states.push(s) });
    onScreen();
    expect(frames.size).toBe(0);
    expect(states.at(-1)).toBe('still');
    dna.stop();
  });

  it('once ended, moves only while the pointer leads it somewhere', () => {
    const dna = start(canvas(), { scene: signin });
    onScreen();
    // While it plays, the pointer changes nothing: one frame is asked for, the clock's.
    point(10);
    expect(frames.size).toBe(1);
    play(1000 / 60);
    expect(frames.size).toBe(0);

    point(900);
    expect(frames.size).toBe(1);
    const led = play(1000 / 60);
    // It reaches the pointer and stops asking: well under a second.
    expect(led.frames).toBeGreaterThan(5);
    expect(led.frames).toBeLessThan(120);
    expect(frames.size).toBe(0);

    // A finger is not a pointer to follow.
    point(10, 'touch');
    expect(frames.size).toBe(0);

    point(10);
    expect(frames.size).toBe(1);
    dna.stop();
    expect(frames.size).toBe(0);
    point(900);
    expect(frames.size).toBe(0);
  });

  it('under reduced motion, the pointer moves nothing', () => {
    reduce = true;
    const dna = start(canvas(), { scene: signin });
    onScreen();
    point(900);
    expect(frames.size).toBe(0);
    dna.stop();
  });
});
