import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { nextSpeed, pieceUrl, refusalOf, savedSpeed, saveSpeed, speedLabel } from './listen';
import type { Instance } from './types';

vi.mock('./api', () => ({ api: { speech: vi.fn() } }));
const { api } = await import('./api');
const { Listener } = await import('./listen.svelte');
const { instance } = await import('./instance.svelte');

/** An audio element that plays when told and ends when the test says. */
class FakeAudio extends EventTarget {
  src = '';
  preload = '';
  currentTime = 0;
  ended = false;
  paused = true;
  playbackRate = 1;
  defaultPlaybackRate = 1;
  plays: string[] = [];
  play() {
    this.plays.push(this.src);
    this.paused = false;
    this.ended = false;
    queueMicrotask(() => this.dispatchEvent(new Event('playing')));
    return Promise.resolve();
  }
  pause() {
    this.paused = true;
  }
  load() {}
  removeAttribute(name: string) {
    if (name === 'src') this.src = '';
  }
  end() {
    this.ended = true;
    this.paused = true;
    this.dispatchEvent(new Event('ended'));
  }
  fail() {
    this.dispatchEvent(new Event('error'));
  }
}

const tick = () => new Promise((r) => setTimeout(r, 0));

function player() {
  const audio = new FakeAudio();
  const p = new Listener();
  p.makeAudio = () => audio as unknown as HTMLAudioElement;
  return { p, audio };
}

let fetched: string[];
let answer: (url: string) => Response;

beforeEach(() => {
  fetched = [];
  answer = () => new Response(new ArrayBuffer(4), { status: 200, headers: { 'Content-Type': 'audio/mpeg' } });
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    fetched.push(url);
    return answer(url);
  }));
  localStorage.clear();
});
afterEach(() => vi.unstubAllGlobals());

describe('listen helpers', () => {
  it('names a piece with the version it belongs to, for a page', () => {
    expect(pieceUrl({ kind: 'page', id: 'd1', title: 'T', version: 3 }, 0)).toBe('/api/documents/d1/speech/0?version=3');
    expect(pieceUrl({ kind: 'answer', id: 'm1', title: 'T', version: 3 }, 2)).toBe('/api/chat/messages/m1/speech/2');
  });

  it('steps through the speeds and keeps the one chosen', () => {
    expect([1, 1.25, 1.5, 2].map(nextSpeed)).toEqual([1.25, 1.5, 2, 1]);
    expect(speedLabel(1.25)).toBe('1.25×');
    expect(savedSpeed()).toBe(1);
    saveSpeed(1.5);
    expect(savedSpeed()).toBe(1.5);
    localStorage.setItem('codna.listen.speed', '7');
    expect(savedSpeed()).toBe(1);
  });

  it('reads the words of a refusal', async () => {
    const r = await refusalOf(new Response(JSON.stringify({ error: { code: 'speech_busy', message: 'The voice is busy.' } }), { status: 503 }));
    expect(r).toEqual({ status: 503, code: 'speech_busy', message: 'The voice is busy.' });
    expect((await refusalOf(new Response('nope', { status: 502 }))).message).toMatch(/try again/);
  });
});

describe('the player', () => {
  it('plays piece by piece, asking for the next while one plays', async () => {
    vi.mocked(api.speech).mockResolvedValue({ version: 3, pieces: 3, characters: 900 });
    const { p, audio } = player();
    p.start({ kind: 'page', id: 'd1', title: 'Minutes', version: 3 });
    // The first piece is asked for at once, inside the press.
    expect(audio.plays).toEqual(['/api/documents/d1/speech/0?version=3']);
    await tick();
    expect(p.pieces).toBe(3);
    expect(p.playing).toBe(true);
    expect(fetched).toEqual(['/api/documents/d1/speech/1?version=3']);

    audio.end();
    expect(p.index).toBe(1);
    expect(audio.plays.at(-1)).toBe('/api/documents/d1/speech/1?version=3');
    expect(fetched.at(-1)).toBe('/api/documents/d1/speech/2?version=3');
    audio.end();
    audio.end();
    expect(p.finished).toBe(true);
    expect(p.playing).toBe(false);

    // Pressed again once done, it starts over.
    p.toggle({ kind: 'page', id: 'd1', title: 'Minutes', version: 3 });
    expect(p.index).toBe(0);
    expect(p.finished).toBe(false);
  });

  it('pauses and plays on when pressed again, and plays one thing at a time', async () => {
    vi.mocked(api.speech).mockResolvedValue({ pieces: 1, characters: 20 });
    const { p, audio } = player();
    const a = { kind: 'answer' as const, id: 'm1', title: 'Answer' };
    p.toggle(a);
    await tick();
    expect(p.isPlaying('answer', 'm1')).toBe(true);
    p.toggle(a);
    expect(p.playing).toBe(false);
    expect(audio.paused).toBe(true);
    p.toggle(a);
    expect(audio.plays.length).toBe(2);

    p.toggle({ kind: 'page', id: 'd2', title: 'Other', version: 1 });
    expect(p.is('answer', 'm1')).toBe(false);
    expect(audio.src).toBe('/api/documents/d2/speech/0?version=1');
  });

  it('keeps the speed across pieces', async () => {
    vi.mocked(api.speech).mockResolvedValue({ version: 1, pieces: 2, characters: 20 });
    const { p, audio } = player();
    p.start({ kind: 'page', id: 'd1', title: 'T', version: 1 });
    await tick();
    p.cycleSpeed();
    expect(audio.playbackRate).toBe(1.25);
    audio.end();
    expect(audio.playbackRate).toBe(1.25);
    expect(savedSpeed()).toBe(1.25);
  });

  it('says why a piece cannot be played, in the API’s words', async () => {
    vi.mocked(api.speech).mockResolvedValue({ version: 1, pieces: 2, characters: 20 });
    const { p, audio } = player();
    p.start({ kind: 'page', id: 'd1', title: 'T', version: 1 });
    await tick();
    answer = () => new Response(JSON.stringify({ error: { code: 'speech_busy', message: 'The voice is busy or not ready; try again in a minute.' } }), { status: 503 });
    audio.fail();
    await tick();
    await tick();
    expect(p.error).toBe('The voice is busy or not ready; try again in a minute.');
    expect(p.playing).toBe(false);
  });

  it('hides Listen when the workspace switches reading aloud off', async () => {
    instance.current = { speech: true } as Instance;
    vi.mocked(api.speech).mockResolvedValue({ version: 1, pieces: 1, characters: 20 });
    const { p, audio } = player();
    p.start({ kind: 'page', id: 'd1', title: 'T', version: 1 });
    await tick();
    answer = () => new Response(JSON.stringify({ error: { code: 'speech_off', message: 'Read aloud is off for this workspace.' } }), { status: 404 });
    audio.fail();
    await tick();
    await tick();
    expect(p.error).toBe('Read aloud is off for this workspace.');
    expect(instance.current?.speech).toBe(false);
  });

  it('starts again when the page changed while it played', async () => {
    vi.mocked(api.speech).mockResolvedValue({ version: 1, pieces: 2, characters: 20 });
    const { p, audio } = player();
    p.start({ kind: 'page', id: 'd1', title: 'T', version: 1 });
    await tick();
    audio.end();
    expect(p.index).toBe(1);
    vi.mocked(api.speech).mockResolvedValue({ version: 2, pieces: 4, characters: 40 });
    answer = (url) =>
      url.includes('version=1')
        ? new Response(JSON.stringify({ error: { code: 'version_conflict', message: 'The page changed.' } }), { status: 409 })
        : new Response(new ArrayBuffer(4), { status: 200 });
    audio.fail();
    await tick();
    await tick();
    expect(p.index).toBe(0);
    expect(p.error).toBeNull();
    expect(p.pieces).toBe(4);
    // At the version it has now, so the browser never plays an old one kept.
    expect(audio.src).toBe('/api/documents/d1/speech/0?version=2');
  });

  it('says so when there is nothing to read', async () => {
    vi.mocked(api.speech).mockResolvedValue({ pieces: 0, characters: 0 });
    const { p } = player();
    p.start({ kind: 'answer', id: 'm1', title: 'T' });
    await tick();
    expect(p.error).toBe('There is nothing here to read aloud.');
  });

  it('closes, forgetting what played', async () => {
    vi.mocked(api.speech).mockResolvedValue({ version: 1, pieces: 2, characters: 20 });
    const { p, audio } = player();
    p.start({ kind: 'page', id: 'd1', title: 'T', version: 1 });
    await tick();
    p.stop();
    expect(p.source).toBeNull();
    expect(audio.src).toBe('');
    expect(p.pieces).toBe(0);
  });
});
