<script lang="ts">
  import { tick } from 'svelte';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { suggesterWords, toolCall } from '$lib/review';
  import { session } from '$lib/session.svelte';
  import { initialsOf } from '$lib/sharing';
  import { relativeTime } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import WordDiff from '$lib/WordDiff.svelte';
  import type { EditSuggestion } from '$lib/types';

  /** A change an AI suggested to a page (adr/0024), for someone who can edit
   *  it to accept or reject in one step. In the inbox, a review row: whose
   *  AI suggested an edit to which page, with Accept and Reject… on hover,
   *  opening to the rest. On the page, the same, always open, without
   *  naming the page. The rest: the AI's reason in its own words, the change
   *  as a word diff, the decision, and the call that made it. */
  let {
    suggestion: s,
    showPage = true,
    open = $bindable(false),
    ondecided,
  }: {
    suggestion: EditSuggestion;
    /** In the inbox: a row naming the page, opened and closed by its toggle. */
    showPage?: boolean;
    open?: boolean;
    /** Accepted (with the version it made) or rejected. */
    ondecided: (decided: EditSuggestion, version?: number) => void;
  } = $props();

  const id = $props.id();
  let busy = $state(false);
  let error = $state<string | null>(null);
  let rejecting = $state(false);
  let why = $state('');
  let whyInput = $state<HTMLInputElement>();

  // The diff's own header ("--- before", "+++ after") says nothing here.
  const diff = $derived(s.diff.replace(/^--- .*\n\+\+\+ .*\n/, ''));
  const who = $derived(s.suggested_by.name);
  // A routine suggests as the person who made it, who then decides their own
  // suggestion: nobody else is told.
  const mine = $derived(Boolean(s.suggested_by.id) && s.suggested_by.id === session.user?.id);
  const movedOn = $derived(s.current_version > s.base_version);
  const shown = $derived(open || !showPage);

  async function accept() {
    busy = true;
    error = null;
    try {
      const { suggestion, version } = await api.acceptEdit(s.id);
      toast.success(`Accepted: “${s.document.title}” is now v${version}`);
      ondecided(suggestion, version);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
      open = true;
    } finally {
      busy = false;
    }
  }

  async function startRejecting() {
    open = true;
    rejecting = true;
    why = '';
    await tick();
    whyInput?.focus();
  }

  async function reject() {
    busy = true;
    error = null;
    try {
      const { suggestion } = await api.rejectEdit(s.id, why.trim());
      toast.success(mine ? 'Rejected' : `Rejected; ${who} is told`);
      ondecided(suggestion);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      busy = false;
    }
  }
</script>

<li class="review" class:open={shown}>
  <div class="irow" class:flush={!showPage}>
    {#if showPage}
      <button
        class="tg"
        aria-expanded={open}
        aria-controls="{id}-body"
        aria-label={open ? 'Hide the change' : 'Show the change'}
        onclick={() => (open = !open)}><ChevronRight /></button
      >
    {/if}
    <span class="ava" class:ai={!s.suggested_by.automation} aria-hidden="true">{initialsOf(s.suggested_by.name)}</span>
    <p class="s">
      <span class="who">{suggesterWords(s, session.user?.id)}</span>
      {#if showPage}
        suggested an edit to <a href={docHref(s.document.address)}>{s.document.title}</a>
      {:else}
        suggested this edit
      {/if}
    </p>
    {#if showPage && !shown}
      <span class="acts">
        {#if !s.no_longer_applies}
          <button class="btn btn-outline" disabled={busy} onclick={accept}>Accept</button>
        {/if}
        <button class="btn" disabled={busy} onclick={startRejecting}>Reject…</button>
      </span>
    {/if}
    <time datetime={s.created_at}>{relativeTime(s.created_at)}</time>
  </div>

  {#if shown}
    <div class="ibody" class:flush={!showPage} id="{id}-body">
      <p class="ai-note">{s.reason}</p>

      {#if s.title !== undefined || s.tags !== undefined}
        <dl class="props small">
          {#if s.title !== undefined}<dt>New title</dt><dd>{s.title}</dd>{/if}
          {#if s.tags !== undefined}<dt>New tags</dt><dd>{s.tags.length ? s.tags.join(', ') : 'none'}</dd>{/if}
        </dl>
      {/if}
      {#if diff}<div class="diff-box"><WordDiff unified={diff} /></div>{/if}

      {#if s.no_longer_applies}
        <div class="moved small" role="status">
          <p>
            The page changed after this was suggested (v{s.base_version}, now v{s.current_version}), and it no
            longer applies, so it can only be rejected. CoDNA does not guess where its text went.
          </p>
          <p class="detail">{s.no_longer_applies}</p>
        </div>
      {:else if movedOn}
        <p class="faint small">
          Suggested for v{s.base_version}; the page is now v{s.current_version}. Accepting makes the same edits to it.
        </p>
      {/if}
      {#if error}<p class="notice notice-error small" role="alert">{error}</p>{/if}

      {#if rejecting}
        <form class="decide" onsubmit={(e) => { e.preventDefault(); reject(); }}>
          <input class="input" bind:this={whyInput} bind:value={why} placeholder="Why? (optional)" aria-label="Why reject it" maxlength="2000" />
          <button class="btn btn-danger" type="submit" disabled={busy}>Reject</button>
          <button class="btn" type="button" disabled={busy} onclick={() => (rejecting = false)}>Cancel</button>
        </form>
        <p class="after">
          {#if !mine}{who} is told, with your reason if you give one.{/if}
          The same change can’t be suggested again.
        </p>
      {:else}
        <div class="decide">
          {#if !s.no_longer_applies}
            <button class="btn btn-primary" disabled={busy} onclick={accept}>Accept</button>
          {/if}
          <button class="btn" disabled={busy} onclick={startRejecting}>Reject…</button>
        </div>
        {#if !s.no_longer_applies}
          <p class="after">Accepting saves a new version by you; its history names {who} and the reason.</p>
        {/if}
      {/if}
      <code class="toolcall">{toolCall(s)}</code>
    </div>
  {/if}
</li>

<style>
  .ai-note { max-width: 60ch; }
  /* Borderless: the warning colour and the words carry it. */
  .moved { display: flex; flex-direction: column; gap: var(--space-1); color: var(--warn); }
  .detail { font-family: var(--font-mono); font-weight: 450; font-synthesis: none; font-variant-ligatures: none; overflow-wrap: anywhere; color: var(--text-muted); }
  .props { display: grid; grid-template-columns: max-content 1fr; gap: var(--space-1) var(--space-3); margin: 0; }
  .props dt { color: var(--text-muted); }
  .props dd { margin: 0; overflow-wrap: anywhere; }
  .diff-box { max-height: 24rem; overflow: auto; border-radius: var(--radius-lg); }
  .decide .input { flex: 1; min-width: 12rem; }
</style>
