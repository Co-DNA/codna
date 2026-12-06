<script lang="ts">
  import X from '@lucide/svelte/icons/x';
  import { keyLabel, shortcuts } from '$lib/shortcuts.svelte';

  let el = $state<HTMLDialogElement>();

  $effect(() => {
    if (!el) return;
    if (shortcuts.sheetOpen && !el.open) el.showModal();
    else if (!shortcuts.sheetOpen && el.open) el.close();
  });

  const groups = $derived.by(() => {
    const out = new Map<string, typeof shortcuts.list>();
    for (const s of shortcuts.list) out.set(s.group, [...(out.get(s.group) ?? []), s]);
    return [...out.entries()];
  });
</script>

<dialog bind:this={el} class="sheet" aria-labelledby="shortcuts-title" onclose={() => { if (!el?.open) shortcuts.sheetOpen = false; }}>
  <div class="head">
    <h2 id="shortcuts-title">Keyboard shortcuts</h2>
    <button class="icon-btn" aria-label="Close" onclick={() => (shortcuts.sheetOpen = false)}><X /></button>
  </div>
  {#each groups as [group, entries] (group)}
    <section>
      <h3 class="small muted">{group}</h3>
      <dl>
        {#each entries as s (s.keys + s.description)}
          <!-- Keys held together are joined by +, keys pressed in turn by "then". -->
          <dt>{#each s.keys.split(' ') as part, p (p)}{#if p > 0}<span class="plus">then</span>{/if}{#each part.split('+') as k, i (i)}{#if i > 0}<span class="plus">+</span>{/if}<kbd>{keyLabel(k)}</kbd>{/each}{/each}</dt>
          <dd>{s.description}</dd>
        {/each}
      </dl>
    </section>
  {/each}
</dialog>

<style>
  .sheet { width: min(26rem, calc(100vw - 2 * var(--space-4))); padding: var(--space-5); }
  .head { display: flex; align-items: center; justify-content: space-between; margin-bottom: var(--space-4); }
  h2 { font-size: var(--step-1); }
  section + section { margin-top: var(--space-4); }
  h3 { font-size: var(--step--2); font-weight: 500; margin-bottom: var(--space-2); }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: var(--space-2) var(--space-4); margin: 0; align-items: baseline; }
  dt { white-space: nowrap; }
  dd { margin: 0; font-size: var(--step--1); }
  .plus { margin: 0 0.2em; color: var(--text-faint); }
</style>
