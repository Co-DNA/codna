<script lang="ts">
  import { wordDiff } from '$lib/wordDiff';

  /** A suggested change at page size: each paragraph it changes, with what
   *  it takes out struck through and what it puts in underlined, under the
   *  heading nearest above it. The strike and the line say it without the
   *  colours; a screen reader hears "removed" and "added". */
  let { unified, small = false }: { unified: string; small?: boolean } = $props();

  const blocks = $derived(wordDiff(unified));
</script>

<div class="wdiff" class:small>
  {#each blocks as b, i (i)}
    <div class="block">
      {#if b.heading}<div class="ctx">{b.heading}</div>{/if}
      <p>{#each b.pieces as p, j (j)}{#if p.kind === 'same'}{p.text}{:else if p.kind === 'del'}<del><span class="sr-only">{'removed: '}</span>{p.text}</del>{:else}<ins><span class="sr-only">{'added: '}</span>{p.text}</ins>{/if}{/each}</p>
    </div>
  {/each}
</div>

<style>
  .wdiff {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 12px 16px;
    border-radius: var(--radius-lg);
    background: var(--bg-code);
    font-size: var(--step-1);
    line-height: 1.5;
  }
  .wdiff.small { gap: 8px; padding: 8px 10px; font-size: var(--step--1); }
  .ctx { margin-bottom: 2px; color: var(--text-faint); font-size: var(--step--1); }
  p { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
  ins { text-decoration: underline 2px var(--success); text-underline-offset: 3px; background: var(--diff-add-bg); border-radius: 2px; }
  /* A phrase out and the one that replaces it, a hair apart. */
  del + ins { margin-left: 0.2em; }
  del { color: var(--danger); text-decoration: line-through; background: var(--diff-del-bg); border-radius: 2px; }
</style>
