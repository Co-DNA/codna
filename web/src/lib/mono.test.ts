import { afterEach, describe, expect, it } from 'vitest';
import { checkMono } from './mono';

const fonts = (load: () => Promise<FontFace[]>) => ({ load }) as unknown as FontFaceSet;

afterEach(() => {
  delete document.documentElement.dataset.mono;
  localStorage.clear();
});

describe('checkMono', () => {
  it('uses Dank Mono where it is installed, and remembers', async () => {
    expect(await checkMono(fonts(async () => [{} as FontFace]))).toBe(true);
    expect(document.documentElement.dataset.mono).toBe('dank');
    expect(localStorage.getItem('codna.mono')).toBe('dank');
  });

  it('falls back to CoDNA Mono where it is not, or the check fails', async () => {
    document.documentElement.dataset.mono = 'dank';
    localStorage.setItem('codna.mono', 'dank');
    expect(await checkMono(fonts(async () => []))).toBe(false);
    expect(document.documentElement.dataset.mono).toBeUndefined();
    expect(localStorage.getItem('codna.mono')).toBeNull();

    document.documentElement.dataset.mono = 'dank';
    expect(await checkMono(fonts(() => Promise.reject(new Error('no such font'))))).toBe(false);
    expect(document.documentElement.dataset.mono).toBeUndefined();
  });
});
