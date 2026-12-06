<script lang="ts">
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import EmptyState from '$lib/EmptyState.svelte';
  import Loading from '$lib/Loading.svelte';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type Doc, type LinkCandidate } from '$lib/types';

  /** Documents this one might link to. Whoever may edit this one adds the
   *  link -- an ordinary edit, under a Related heading at the end; anyone
   *  else suggests it, and the suggestion waits in the inbox of whoever can
   *  edit, since accepting it is the edit. */
  let {
    document: doc,
    onclose,
    onlinked,
  }: { document: Doc; onclose: () => void; onlinked?: () => void } = $props();

  const canEdit = $derived(doc.access.can_write);

  let panel = $state<HTMLElement>();
  $effect(() => {
    panel?.focus();
  });

  let candidates = $state<LinkCandidate[]>([]);
  let loading = $state(true);
  let error = $state<string | null>(null);
  let proposing = $state<string | null>(null);
  let rationale = $state('');
  let busy = $state(false);
  let done = $state<Set<string>>(new Set());

  // Asked again only for another document: adding a link makes this one a
  // new version, and the row just linked should stay on screen saying so
  // rather than vanish from a fresh list.
  const id = $derived(doc.id);
  $effect(() => {
    api
      .linkCandidates(id)
      .then((r) => (candidates = r.candidates))
      .catch((err) => (error = err instanceof Error ? err.message : String(err)))
      .finally(() => (loading = false));
  });

  async function propose(c: LinkCandidate) {
    busy = true;
    error = null;
    try {
      await api.proposeLink(doc.id, { target: c.document.address, rationale: rationale.trim() || undefined });
      done = new Set([...done, c.document.address]);
      proposing = null;
      rationale = '';
      toast.success(`Suggested a link to “${c.document.title}”`);
    } catch (err) {
      // Verbatim: "already proposed and is rejected" is the answer, not a fault.
      error = err instanceof ApiError ? err.message : 'Could not suggest that link.';
    } finally {
      busy = false;
    }
  }

  // For someone who may edit: the same suggestion, accepted at once, so the
  // link goes in under Related as the edit it would have been.
  async function add(c: LinkCandidate) {
    busy = true;
    error = null;
    try {
      const { suggestion } = await api.proposeLink(doc.id, { target: c.document.address });
      await api.acceptSuggestion(suggestion.id);
      done = new Set([...done, c.document.address]);
      toast.success(`Linked to “${c.document.title}” under Related`);
      onlinked?.();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not add that link.';
    } finally {
      busy = false;
    }
  }

  function why(c: LinkCandidate): string {
    const parts = [];
    if (c.shared_tags) parts.push(`${c.shared_tags} shared tag${c.shared_tags === 1 ? '' : 's'}`);
    if (c.co_citations) parts.push(`cited together ${c.co_citations} time${c.co_citations === 1 ? '' : 's'}`);
    return parts.join(' · ');
  }
</script>

<section class="card" id="related-panel" bind:this={panel} tabindex="-1">
  <header>
    <h2>Related pages</h2>
    <button class="icon-btn" aria-label="Close" onclick={onclose}><X /></button>
  </header>
  <p class="muted small">
    Pages this one might link to, found by shared tags and by being cited together.
    {#if canEdit}
      Adding one puts a link under <em>Related</em> at the end of this page, as an ordinary edit.
    {:else}
      Suggesting one asks whoever can edit this page; nothing changes until they accept.
    {/if}
  </p>

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  {#if loading}
    <Loading />
  {:else if candidates.length === 0}
    <EmptyState inline title="Nothing suggests itself yet." hint="Tags and links are what this is built from." />
  {:else}
    <ul>
      {#each candidates as c (c.document.id)}
        <li>
          <div class="what">
            <a href={docHref(c.document.address)}>{c.document.title}</a>
            <span class="faint small">{why(c)}</span>
          </div>
          {#if done.has(c.document.address)}
            <span class="faint small">{canEdit ? 'Linked' : 'Suggested'}</span>
          {:else if canEdit}
            <button class="btn small" disabled={busy} onclick={() => add(c)}>Add link</button>
          {:else if proposing === c.document.address}
            <form class="propose" onsubmit={(e) => { e.preventDefault(); propose(c); }}>
              <input class="input" bind:value={rationale} placeholder="Why? (optional)" aria-label="Why this link" />
              <button class="btn btn-primary small" type="submit" disabled={busy}>Suggest</button>
              <button class="btn small" type="button" onclick={() => (proposing = null)}>Cancel</button>
            </form>
          {:else}
            <button class="btn small" onclick={() => { proposing = c.document.address; rationale = ''; }}>Suggest to editors</button>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  section { padding: var(--space-5); margin-bottom: var(--space-5); display: flex; flex-direction: column; gap: var(--space-4); }
  section:focus { outline: none; }
  header { display: flex; align-items: center; justify-content: space-between; }
  h2 { font-size: var(--step-1); }
  p { margin: 0; }
  ul { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-3); }
  li { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
  .what { display: flex; flex-direction: column; gap: 0.1rem; min-width: 0; }
  .propose { display: flex; gap: var(--space-2); align-items: center; flex-wrap: wrap; }
  .propose .input { width: 16rem; max-width: 100%; }
</style>
