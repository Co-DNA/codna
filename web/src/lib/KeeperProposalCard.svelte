<script lang="ts">
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { relativeTime } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import WordDiff from '$lib/WordDiff.svelte';
  import type { KeeperProposal, KeeperState } from '$lib/types';

  /** A change the keeper proposed from one of this person's own raw pages
   *  (adr/0063). Only they see it, here: they send it on to the page's
   *  editors, apply it themselves where they can edit the page, or drop it. */
  let {
    proposal: p,
    open = $bindable(false),
    ondecided,
  }: {
    proposal: KeeperProposal;
    open?: boolean;
    /** Settled: the keeper's state after it, with what is still held. */
    ondecided: (state: KeeperState) => void;
  } = $props();

  const id = $props.id();
  let busy = $state(false);
  let error = $state<string | null>(null);

  // The diff's own header ("--- before", "+++ after") says nothing here.
  const diff = $derived(p.diff.replace(/^--- .*\n\+\+\+ .*\n/, ''));

  async function decide(decision: 'send' | 'apply' | 'drop') {
    busy = true;
    error = null;
    try {
      const got = await api.decideProposal(p.id, decision);
      if (decision === 'send') toast.success(`Sent on: the editors of “${p.document.title}” now have it as your suggestion`);
      else if (decision === 'apply') toast.success(`Applied: “${p.document.title}” is now v${got.version}`);
      else toast.success('Dropped');
      ondecided(got);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
      open = true;
    } finally {
      busy = false;
    }
  }
</script>

<li class="review" class:open>
  <div class="irow">
    <button
      class="tg"
      aria-expanded={open}
      aria-controls="{id}-body"
      aria-label={open ? 'Hide the change' : 'Show the change'}
      onclick={() => (open = !open)}><ChevronRight /></button
    >
    <span class="ava ai" aria-hidden="true">K</span>
    <p class="s">
      <span class="who">Your keeper</span>
      proposes an edit to {#if p.document.address}<a href={docHref(p.document.address)}>{p.document.title}</a
        >{:else}{p.document.title}{/if}{#if p.source.address}, from
        <a href={docHref(p.source.address)}>{p.source.title}</a>{/if}
    </p>
    {#if !open}
      <span class="acts">
        {#if !p.problem}
          {#if p.can_apply}
            <button class="btn btn-outline" disabled={busy} onclick={() => decide('apply')}>Apply</button>
          {:else}
            <button class="btn btn-outline" disabled={busy} onclick={() => decide('send')}>Send on</button>
          {/if}
        {/if}
        <button class="btn" disabled={busy} onclick={() => decide('drop')}>Drop</button>
      </span>
    {/if}
    <time datetime={p.created_at}>{relativeTime(p.created_at)}</time>
  </div>

  {#if open}
    <div class="ibody" id="{id}-body">
      <p class="ai-note">{p.reason}</p>
      {#if diff}<div class="diff-box"><WordDiff unified={diff} /></div>{/if}

      {#if p.problem}
        <div class="moved small" role="status">
          <p>It can only be dropped: {p.problem}</p>
        </div>
      {:else if p.current_version > p.base_version}
        <p class="faint small">Proposed for v{p.base_version}; the page is now v{p.current_version}. The same edits are made to it.</p>
      {/if}
      {#if error}<p class="notice notice-error small" role="alert">{error}</p>{/if}

      <div class="decide">
        {#if !p.problem}
          {#if p.can_apply}
            <button class="btn btn-primary" disabled={busy} onclick={() => decide('apply')}>Apply</button>
            <button class="btn" disabled={busy} onclick={() => decide('send')}>Send on</button>
          {:else}
            <button class="btn btn-primary" disabled={busy} onclick={() => decide('send')}>Send on</button>
          {/if}
        {/if}
        <button class="btn" disabled={busy} onclick={() => decide('drop')}>Drop</button>
      </div>
      <p class="after">
        Only you see this until you decide.
        {#if p.can_apply}Apply saves it as a new version by you.{/if}
        Send on makes it a suggestion in your name, which the page’s editors accept or reject. Dropped, the same change
        isn’t proposed again.
      </p>
    </div>
  {/if}
</li>

<style>
  .ai-note { max-width: 60ch; }
  .moved { color: var(--warn); }
  .moved p { margin: 0; }
  .diff-box { max-height: 24rem; overflow: auto; border-radius: var(--radius-lg); }
</style>
