<script lang="ts">
  /* What a dashboard keeps of what people change in it (adr/0042): each key,
   * its value, and who had the dashboard open when it was last changed.
   * Whoever can edit the page can take a key out, or all of them. It is
   * folded away until asked for: the dashboard is what people came for. */
  import { ask } from './confirm.svelte';
  import type { PageState } from './dashboard';
  import { relativeTime } from './time';

  let { kept, onForget }: {
    kept: PageState;
    /** Takes one key out, or all of them; given only to whoever may. */
    onForget?: (key?: string) => Promise<void>;
  } = $props();

  const keys = $derived(Object.keys(kept.state).sort());
  const used = $derived(Math.max(1, Math.round(kept.bytes / 1024)));
  let error = $state('');

  async function forget(key?: string) {
    if (!onForget) return;
    const ok = await ask({
      title: key === undefined ? 'Forget everything this dashboard keeps?' : `Forget ${key}?`,
      body: key === undefined
        ? 'Every tick, note and change people made in it goes. The page and its data stay as they are. This cannot be undone.'
        : 'The dashboard is given no value for this key. This cannot be undone.',
      confirmLabel: 'Forget', danger: true,
    });
    if (!ok) return;
    error = '';
    try {
      await onForget(key);
    } catch (err) {
      error = err instanceof Error ? err.message : 'Could not forget it.';
    }
  }
</script>

<details class="kept-state">
  <summary>
    <span>What it keeps</span>
    <span class="faint small">{keys.length} {keys.length === 1 ? 'value' : 'values'} · {used} of {Math.round(kept.max_bytes / 1024)} KB</span>
  </summary>
  <p class="faint small">
    What people changed in the dashboard. It is kept beside the page, not in its history. The name is who had the
    dashboard open when its code made the change.
  </p>
  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
  <ul>
    {#each keys as key (key)}
      {@const by = kept.changed[key]}
      <li>
        <span class="mono small key">{key}</span>
        <code class="small">{JSON.stringify(kept.state[key])}</code>
        <span class="faint small who">
          {#if by}{by.by || 'Someone no longer here'}, <time datetime={by.at} title={new Date(by.at).toLocaleString()}>{relativeTime(by.at)}</time>{/if}
        </span>
        {#if onForget}
          <button class="btn btn-sm" onclick={() => forget(key)} aria-label="Forget {key}">Forget</button>
        {/if}
      </li>
    {/each}
  </ul>
  {#if onForget && keys.length > 1}
    <p><button class="btn btn-sm" onclick={() => forget()}>Forget everything</button></p>
  {/if}
</details>

<style>
  .kept-state { margin-top: var(--space-4); border-top: 1px solid var(--border); padding-top: var(--space-3); }
  summary { cursor: pointer; display: flex; gap: var(--space-3); align-items: baseline; flex-wrap: wrap; color: var(--text-muted); }
  summary:hover { color: var(--text); }
  p { margin: var(--space-2) 0; }
  ul { list-style: none; padding: 0; margin: var(--space-2) 0; display: grid; gap: var(--space-2); }
  li { display: grid; grid-template-columns: minmax(6rem, 14rem) 1fr auto auto; gap: var(--space-3); align-items: center; }
  .key { overflow-wrap: anywhere; }
  code { overflow-wrap: anywhere; max-height: 6rem; overflow: auto; }
  .who { white-space: nowrap; }
  /* Narrow: the key and Forget on one line, the value and who under them. */
  @media (max-width: 640px) {
    li { grid-template-columns: 1fr auto; grid-template-areas: 'key forget' 'value value' 'who who'; gap: var(--space-1) var(--space-3); padding-bottom: var(--space-2); }
    .key { grid-area: key; }
    code { grid-area: value; }
    .who { grid-area: who; white-space: normal; }
    li button { grid-area: forget; }
  }
</style>
