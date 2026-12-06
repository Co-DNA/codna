<script lang="ts">
  import BookMarked from '@lucide/svelte/icons/book-marked';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { toast } from '$lib/toast.svelte';
  import type { KeeperState } from '$lib/types';

  // The person's keeper (docs/adr/0063), on the Chat page beside their
  // memory: whether it is on, with the one switch, and what its last night
  // left. The proposals themselves are in the inbox.

  let view = $state<KeeperState | null>(null);
  let busy = $state(false);

  $effect(() => {
    // An older server has no keeper: the page stands without it.
    api.keeper().then((k) => (view = k)).catch(() => (view = null));
  });

  async function run(change: () => Promise<KeeperState>, done?: string) {
    busy = true;
    try {
      view = await change();
      if (done) toast.success(done);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not change it.');
    } finally {
      busy = false;
    }
  }

  const keeper = $derived(view?.keeper);
  const note = $derived(keeper?.note);
  const many = (n: number, one: string, more: string) => (n === 1 ? `1 ${one}` : `${n} ${more}`);
</script>

{#if keeper}
  <p class="status small faint">
    {#if !keeper.allowed}
      Keepers are switched off for everyone here.
    {:else if keeper.on}
      Your keeper is on: each night it reads the raw pages you brought in and proposes changes to wiki pages, which only
      you see until you send them on.
      {#if keeper.held > 0}<a href="/inbox">{many(keeper.held, 'proposal waits', 'proposals wait')} in your inbox.</a>{/if}
      <button class="link" type="button" disabled={busy} onclick={() => run(() => api.setKeeper(false), 'Your keeper is off.')}>Turn it off</button>
    {:else}
      Your keeper is off. On, it reads the raw pages you bring in (transcripts, notes of work sessions, documents) each night
      and proposes changes to wiki pages from them, for you to send on, apply or drop. It is paid from your chat budget.
      <button class="link" type="button" disabled={busy} onclick={() => run(() => api.setKeeper(true), 'Your keeper is on: its first night reads the last week.')}>Turn it on</button>
    {/if}
  </p>

  {#if note && note.proposed + note.uncovered.length > 0}
    <section class="note" aria-label="What your keeper found last night">
      <BookMarked />
      <div class="body">
        {#if note.proposed > 0}
          <p class="small">
            <strong>Last night your keeper proposed {many(note.proposed, 'change', 'changes')}</strong>
            to {#each note.pages as pg, i (pg.address)}{#if i > 0}, {/if}<a href={docHref(pg.address)}>{pg.title}</a>{/each}.
            {#if keeper.held > 0}<a href="/inbox">Decide them in your inbox.</a>{/if}
          </p>
        {/if}
        {#if note.uncovered.length > 0}
          <p class="small">No wiki page covers:</p>
          <ul class="small">
            {#each note.uncovered as u (u.topic + u.source.address)}
              <li>{u.topic}, from <a href={docHref(u.source.address)}>{u.source.title}</a></li>
            {/each}
          </ul>
        {/if}
        <div class="acts">
          <button class="btn small" type="button" disabled={busy} onclick={() => run(api.keeperDismiss)}>Dismiss</button>
        </div>
      </div>
    </section>
  {/if}
{/if}

<style>
  .note {
    display: flex; gap: var(--space-3); align-items: flex-start; padding: var(--space-3);
    border: 1px solid var(--border); border-radius: var(--radius-lg); background: var(--bg-raised);
  }
  .note > :global(svg) { width: 18px; height: 18px; flex: none; color: var(--text-muted); margin-top: 2px; }
  .body { display: flex; flex-direction: column; gap: var(--space-2); min-width: 0; }
  .body p, .body ul { margin: 0; }
  .body ul { padding-left: 1.2em; }
  .acts { display: flex; gap: var(--space-2); }
  .status { margin: 0; }
  .link { padding: 0; border: 0; background: none; color: var(--text-muted); font: inherit; text-decoration: underline; cursor: pointer; }
  .link:hover:not(:disabled) { color: var(--text); }
</style>
