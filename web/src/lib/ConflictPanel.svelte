<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from '$lib/api';
  import { relativeTime } from '$lib/time';
  import UnifiedDiff from '$lib/UnifiedDiff.svelte';
  import { editText } from '$lib/editor/session.svelte';
  import type { Doc } from '$lib/types';

  /** Someone else saved while this person was writing. Shows what differs
   *  between the version now on the server and the text in the editor, and
   *  the three ways out. The diff is computed here because the draft exists
   *  nowhere the server could compare it. */
  let {
    latest,
    mine,
    busy = false,
    onoverwrite,
    onreload,
    oncancel,
  }: {
    latest: Doc;
    mine: { title: string; content: string };
    busy?: boolean;
    onoverwrite: () => void;
    onreload: () => void;
    oncancel: () => void;
  } = $props();

  let unified = $state('');
  let who = $state('');

  onMount(async () => {
    const { createTwoFilesPatch } = await import('diff');
    // Theirs as the editor writes it, frontmatter block and all, as mine is.
    unified = createTwoFilesPatch(`v${latest.version} (theirs)`, 'mine', editText(latest), mine.content, '', '', { context: 3 });
    try {
      const { revisions } = await api.history(latest.id);
      const top = revisions[0];
      if (top) who = `${top.author?.name ?? 'someone'} ${relativeTime(top.created_at)}`;
    } catch {
      // The diff is the point; who made it is a nicety.
    }
  });
</script>

<section class="card conflict" role="alert" aria-labelledby="conflict-title">
  <h2 id="conflict-title">Someone else saved first</h2>
  <p class="muted small">
    This document is now v{latest.version}{#if who}, edited by {who}{/if}. Your text is still here;
    below is what differs between theirs and yours.
  </p>
  {#if unified}<UnifiedDiff {unified} />{/if}
  <div class="actions">
    <button class="btn" onclick={onreload} disabled={busy}>Reload theirs (keep my draft copy)</button>
    <button class="btn btn-primary" onclick={onoverwrite} disabled={busy}>Overwrite with mine</button>
    <button class="btn" onclick={oncancel} disabled={busy}>Cancel</button>
  </div>
</section>

<style>
  .conflict {
    padding: var(--space-5);
    margin-bottom: var(--space-5);
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
    border-color: color-mix(in srgb, var(--warn) 45%, transparent);
  }
  h2 { font-size: var(--step-1); }
  p { margin: 0; }
  .actions { display: flex; gap: var(--space-2); flex-wrap: wrap; }
</style>
