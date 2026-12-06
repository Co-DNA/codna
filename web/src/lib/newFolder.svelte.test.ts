import { describe, expect, it } from 'vitest';
import { newFolder, placeHere } from './newFolder.svelte';

const at = (href: string, route: string | null = null, params: Record<string, string> = {}) => ({
  url: new URL(href, 'http://codna.test'),
  route: { id: route },
  params,
});

describe('where something new starts', () => {
  it('is the folder being browsed', () => {
    expect(placeHere(at('/browse?space=wiki&path=ops%2Frunbooks'))).toEqual({ space: 'wiki', path: 'ops/runbooks' });
    expect(placeHere(at('/browse?space=output'))).toEqual({ space: 'output', path: '' });
  });

  it('is beside the document being read', () => {
    expect(placeHere(at('/d/wiki:ops/runbooks/deploys', '/d/[...address]', { address: 'wiki:ops/runbooks/deploys' }))).toEqual({
      space: 'wiki',
      path: 'ops/runbooks',
    });
    expect(placeHere(at('/d/wiki:welcome', '/d/[...address]', { address: 'wiki:welcome' }))).toEqual({ space: 'wiki', path: '' });
  });

  it('is the top of Wiki from Raw, which is never written by hand, and from anywhere else', () => {
    expect(placeHere(at('/browse?space=raw&path=2026%2F11'))).toEqual({ space: 'wiki', path: '' });
    expect(placeHere(at('/d/raw:2026/11/call', '/d/[...address]', { address: 'raw:2026/11/call' }))).toEqual({ space: 'wiki', path: '' });
    expect(placeHere(at('/browse'))).toEqual({ space: 'wiki', path: '' });
    expect(placeHere(at('/inbox', '/inbox'))).toEqual({ space: 'wiki', path: '' });
  });
});

describe('asking for a new folder', () => {
  it('opens on the place asked for, and closes', () => {
    newFolder.ask({ space: 'output', path: 'reports' });
    expect(newFolder.open).toBe(true);
    expect([newFolder.space, newFolder.path]).toEqual(['output', 'reports']);
    newFolder.close();
    expect(newFolder.open).toBe(false);
  });
});
