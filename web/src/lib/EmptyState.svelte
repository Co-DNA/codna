<script lang="ts">
  import type { Component, Snippet } from 'svelte';
  import Helix from '$lib/Helix.svelte';

  /** Nothing to show, said as a sentence. The full one stands on its own:
   *  the still helix, what is empty, what will fill it, and the one thing to
   *  do about it. The inline one sits under a heading that must stay. */
  let {
    icon: IconC,
    title,
    hint,
    inline = false,
    children,
  }: {
    /** For the inline one only: the full one has the helix. */
    icon?: Component;
    title: string;
    hint?: string;
    inline?: boolean;
    /** The one action, as a .btn-outline. */
    children?: Snippet;
  } = $props();
</script>

{#if inline}
  <p class="inline muted small">
    {#if IconC}<IconC />{/if}
    <span>{title}</span>{#if hint}<span class="faint">{hint}</span>{/if}
  </p>
{:else}
  <div class="empty-state">
    <Helix />
    <p class="title">{title}</p>
    {#if hint}<p class="hint">{hint}</p>{/if}
    {#if children}<div class="action">{@render children()}</div>{/if}
  </div>
{/if}

<style>
  .inline { display: flex; align-items: center; gap: var(--space-2); margin: 0; }
  .inline :global(svg.lucide) { color: var(--text-faint); }
  .empty-state {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
    padding: 40px 0;
  }
  .empty-state :global(.dna-still) { margin-bottom: 14px; }
  .title { margin: 0; font-size: var(--step-1); font-weight: 600; line-height: 1.5; }
  .hint { margin: 0; max-width: 34ch; color: var(--text-muted); font-size: var(--step-0); }
  .hint:lang(ka), :global(:lang(ka)) .hint { line-height: 1.6; }
  .action { margin-top: 10px; display: flex; gap: var(--space-2); flex-wrap: wrap; }
</style>
