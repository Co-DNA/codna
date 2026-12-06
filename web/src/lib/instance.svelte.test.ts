import { flushSync } from 'svelte';
import { describe, expect, it, vi } from 'vitest';
import type { Instance } from './types';

vi.mock('./api', () => ({ api: { instance: vi.fn() } }));
const { api } = await import('./api');
const { instance } = await import('./instance.svelte');

describe('instance store', () => {
  it('asks once, and an effect that loads it does not run again when it answers', async () => {
    const answer = { org_name: 'Acme' } as Instance;
    vi.mocked(api.instance).mockResolvedValue(answer);

    // Home and Connect call load() from an effect that fetches other things
    // too; were load() to read `current`, the answer would run them all again.
    let loads = 0;
    let seen: Instance | null = null;
    const stop = $effect.root(() => {
      $effect(() => {
        loads++;
        void instance.load();
      });
      $effect(() => {
        seen = instance.current;
      });
    });
    flushSync();
    expect(await instance.load()).toBe(answer);
    flushSync();

    expect(loads).toBe(1);
    expect(api.instance).toHaveBeenCalledTimes(1);
    // Readers of `current` still see the answer arrive.
    expect(seen).toBe(answer);
    stop();
  });
});
