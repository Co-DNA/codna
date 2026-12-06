<script lang="ts">
  import BadgeCheck from '@lucide/svelte/icons/badge-check';
  import ClockAlert from '@lucide/svelte/icons/clock-alert';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { api } from '$lib/api';
  import { checkLine, markLine } from '$lib/checks';
  import { relativeTime } from '$lib/time';
  import type { CheckMark, CheckPowers, Doc } from '$lib/types';

  /** A wiki page's check, under its title (docs/adr/0056): who checked it and
   *  until when, that it ran out, or who marked it outdated and why. An
   *  unchecked page shows nothing. Its marks open beneath it. */
  let {
    document: doc,
    powers,
    oncheck,
    onclear,
  }: {
    document: Doc;
    powers: CheckPowers;
    oncheck: () => void;
    onclear: () => void;
  } = $props();

  const c = $derived(doc.check);
  const line = $derived(checkLine(c));
  let marksOpen = $state(false);
  let marks = $state<CheckMark[] | null>(null);
  let marksError = $state<string | null>(null);

  async function toggleMarks() {
    marksOpen = !marksOpen;
    if (!marksOpen) return;
    marksError = null;
    try {
      marks = (await api.documentCheck(doc.id)).marks;
    } catch {
      marksError = 'Could not load the marks.';
    }
  }

  // A newer check or mark is a different list.
  $effect(() => {
    void doc.check;
    marks = null;
    marksOpen = false;
  });
</script>

{#if c && line}
  <div class="check-line" data-state={c.state} role="note" aria-label="Check">
    {#if c.state === 'checked'}
      <BadgeCheck aria-hidden="true" />
    {:else if c.state === 'expired'}
      <ClockAlert aria-hidden="true" />
    {:else}
      <TriangleAlert aria-hidden="true" />
    {/if}
    <span class="words">
      {line}{#if c.changed_since && c.state !== 'outdated'}<span class="changed"> · changed since</span>{/if}
    </span>
    <span class="acts">
      {#if powers.check && c.state !== 'checked'}
        <button type="button" class="link-btn small" onclick={oncheck}>Check again</button>
      {/if}
      {#if powers.clear && c.state === 'outdated'}
        <button type="button" class="link-btn small" onclick={onclear}>Take the mark off</button>
      {/if}
      <button type="button" class="link-btn small" aria-expanded={marksOpen} onclick={toggleMarks}>Marks</button>
    </span>
  </div>
  {#if marksOpen}
    <ol class="marks small" aria-label="Marks, newest first">
      {#if marksError}
        <li class="muted">{marksError}</li>
      {:else if marks === null}
        <li class="muted">Loading…</li>
      {:else}
        {#each marks as m (m.id)}
          <li><span>{markLine(m)}</span> <time class="faint" datetime={m.at} title={m.at}>{relativeTime(m.at)}</time></li>
        {/each}
      {/if}
    </ol>
  {/if}
{/if}

<style>
  .check-line {
    display: flex; align-items: baseline; flex-wrap: wrap; gap: var(--space-1) var(--space-2);
    margin: var(--space-2) 0 0; font-size: var(--step--1); color: var(--text-muted);
  }
  .check-line :global(svg.lucide) { width: 0.95rem; height: 0.95rem; flex: none; align-self: center; }
  .check-line[data-state='checked'] :global(svg.lucide) { color: var(--success, var(--accent)); }
  .check-line[data-state='expired'] :global(svg.lucide) { color: var(--warning, var(--text-muted)); }
  .check-line[data-state='outdated'] { color: var(--text); }
  .check-line[data-state='outdated'] :global(svg.lucide) { color: var(--danger); }
  .words { flex: 1 1 18rem; min-width: 0; overflow-wrap: anywhere; }
  .changed { color: var(--text-faint, var(--text-muted)); }
  .acts { display: inline-flex; gap: var(--space-3); }
  .link-btn {
    border: 0; padding: 0; background: none; font: inherit; color: inherit; cursor: pointer;
    text-decoration: underline; text-decoration-color: var(--border-strong); text-underline-offset: 2px;
  }
  .link-btn:hover { color: var(--text); text-decoration-color: currentColor; }
  .marks { list-style: none; margin: var(--space-2) 0 0; padding: var(--space-2) var(--space-3); border-left: 2px solid var(--border); display: flex; flex-direction: column; gap: var(--space-1); }
  .marks li { color: var(--text-muted); }
</style>
