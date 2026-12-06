import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

/** The sign-in's art pane is never left empty (helix.ts): an engine that
 *  cannot be fetched hands over to the still, and one whose clock never
 *  starts on a showing page draws its finished frame. The engine itself is
 *  stood in for here; dna.test.ts has the real one. */

type Options = { onstate(state: string): void };
const engine = { seek: vi.fn(), stop: vi.fn() };
let options: Options | undefined;
let fetched = true;

vi.mock('$lib/dna.js', () => ({
  get start() {
    if (!fetched) throw new Error('chunk gone');
    return (_canvas: HTMLCanvasElement, o: Options) => {
      options = o;
      o.onstate('waiting');
      return engine;
    };
  },
  signin: () => ({}),
}));

const { helix, WAIT, SEEN } = await import('./helix');

/** Lets the action's dynamic import settle. */
const loaded = () => vi.dynamicImportSettled();

beforeEach(() => {
  vi.useFakeTimers();
  engine.seek.mockClear();
  engine.stop.mockClear();
  options = undefined;
  fetched = true;
  localStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the sign-in helix', () => {
  it('draws the finished frame when its clock has not started on a showing page', async () => {
    const action = helix(document.createElement('canvas'));
    await loaded();
    vi.advanceTimersByTime(WAIT - 1);
    expect(engine.seek).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(engine.seek).toHaveBeenCalledWith(Infinity);
    action.destroy();
  });

  it('leaves a playing helix alone', async () => {
    const action = helix(document.createElement('canvas'));
    await loaded();
    options!.onstate('playing');
    vi.advanceTimersByTime(WAIT);
    options!.onstate('ended');
    vi.advanceTimersByTime(WAIT);
    expect(engine.seek).not.toHaveBeenCalled();
    action.destroy();
  });

  it('waits for a hidden tab to be looked at', async () => {
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    const action = helix(document.createElement('canvas'));
    await loaded();
    vi.advanceTimersByTime(WAIT);
    expect(engine.seek).not.toHaveBeenCalled();
    action.destroy();
  });

  it('remembers a play that ran to its end, and shows the formed helix for the rest of the day', async () => {
    const first = helix(document.createElement('canvas'));
    await loaded();
    options!.onstate('playing');
    expect(localStorage.getItem(SEEN)).toBeNull();
    options!.onstate('ended');
    expect(localStorage.getItem(SEEN)).toBe(new Date().toDateString());
    expect(engine.seek).not.toHaveBeenCalled();
    first.destroy();

    const second = helix(document.createElement('canvas'));
    await loaded();
    expect(engine.seek).toHaveBeenCalledWith(Infinity);
    second.destroy();
  });

  it('plays again on another day, and a frame it was only shown is not a play', async () => {
    localStorage.setItem(SEEN, 'Mon Jan 01 2001');
    const action = helix(document.createElement('canvas'));
    await loaded();
    expect(engine.seek).not.toHaveBeenCalled();
    options!.onstate('ended');
    expect(localStorage.getItem(SEEN)).toBe('Mon Jan 01 2001');
    action.destroy();
  });

  it('asks for the still when the engine cannot be fetched', async () => {
    fetched = false;
    const failed = vi.fn();
    const action = helix(document.createElement('canvas'), failed);
    await loaded();
    await Promise.resolve();
    expect(failed).toHaveBeenCalledOnce();
    action.destroy();
  });

  it('does nothing once the canvas has gone', async () => {
    const failed = vi.fn();
    const action = helix(document.createElement('canvas'), failed);
    action.destroy();
    await loaded();
    vi.advanceTimersByTime(WAIT);
    expect(options).toBeUndefined();
    expect(engine.seek).not.toHaveBeenCalled();
    expect(failed).not.toHaveBeenCalled();
  });
});
