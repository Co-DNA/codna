<script lang="ts">
  import { tick } from 'svelte';
  import SearchX from '@lucide/svelte/icons/search-x';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { relativeTime, dateTime } from '$lib/time';
  import { ApiError, type Gap } from '$lib/types';

  /** What AI tools searched for in this folder and could not find
   *  (docs/adr/0058). Everyone who can read a page here sees it, with no
   *  names; anyone may say which page now answers a gap, and dismiss one.
   *  Nothing shows when nothing was reported. */
  let { folder }: { folder: string } = $props();

  let gaps = $state<Gap[]>([]);
  let closing = $state<{ id: string; mode: 'answer' | 'dismiss' } | null>(null);
  let value = $state('');
  let busy = $state(false);
  let error = $state<string | null>(null);
  let closedOpen = $state(false);

  const open = $derived(gaps.filter((g) => g.status === 'open'));
  const closed = $derived(gaps.filter((g) => g.status !== 'open'));

  async function load(f: string) {
    try {
      gaps = (await api.gaps(f)).gaps;
    } catch {
      gaps = [];
    }
  }
  $effect(() => {
    void load(folder);
  });

  function start(id: string, mode: 'answer' | 'dismiss') {
    closing = { id, mode };
    value = '';
    error = null;
    // Straight into the field, as a dialog would.
    tick().then(() => document.getElementById(`gap-${id}`)?.focus());
  }

  /** A page's address from what was typed or pasted: an address, or a link
   *  to the page. */
  function addressOf(v: string): string {
    const t = v.trim();
    const m = t.match(/\/d\/([^?#]+)/);
    return m ? decodeURIComponent(m[1]) : t;
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!closing || !value.trim() || busy) return;
    busy = true;
    error = null;
    try {
      const body = closing.mode === 'answer' ? { answer: addressOf(value) } : { dismiss: value.trim() };
      const { gap } = await api.closeGap(closing.id, body);
      gaps = gaps.map((g) => (g.id === gap.id ? gap : g));
      closing = null;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not close it.';
    } finally {
      busy = false;
    }
  }

  function who(g: Gap): string {
    const people = `${g.people} ${g.people === 1 ? 'person' : 'people'}`;
    return g.tools.length ? `${people}, through ${g.tools.join(', ')}` : people;
  }
</script>

{#if gaps.length > 0}
  <section class="gaps" aria-labelledby="gaps-title">
    <h2 id="gaps-title" class="sec-label"><SearchX aria-hidden="true" /> Asked here and not found</h2>
    {#if open.length}
      <ul class="rows">
        {#each open as g (g.id)}
          <li>
            <div class="row">
              <span class="topic">{g.topic}</span>
              <span class="meta faint small">{who(g)} · last <time datetime={g.last_at} title={dateTime(g.last_at)}>{relativeTime(g.last_at)}</time></span>
              <span class="acts small">
                <button type="button" class="link-btn" onclick={() => start(g.id, 'answer')}>Answered by…</button>
                <button type="button" class="link-btn" onclick={() => start(g.id, 'dismiss')}>Dismiss…</button>
              </span>
            </div>
            {#if closing?.id === g.id}
              <form class="close" onsubmit={save}>
                <label class="sr-only" for="gap-{g.id}">{closing.mode === 'answer' ? 'The page that answers it' : 'Why it will not be written down'}</label>
                <input id="gap-{g.id}" class="input" bind:value autocomplete="off"
                  placeholder={closing.mode === 'answer' ? 'Page address or link, such as wiki:ops/refunds' : 'Why it won’t be written down'} />
                <button type="submit" class="btn btn-primary" disabled={busy || !value.trim()}>{closing.mode === 'answer' ? 'Answered' : 'Dismiss'}</button>
                <button type="button" class="btn btn-outline" onclick={() => (closing = null)}>Cancel</button>
                {#if error}<p class="notice notice-error small" role="alert">{error}</p>{/if}
              </form>
            {/if}
          </li>
        {/each}
      </ul>
    {:else}
      <p class="muted small">Nothing open: every topic asked here has been answered or dismissed.</p>
    {/if}
    {#if closed.length}
      <button type="button" class="link-btn small" aria-expanded={closedOpen} onclick={() => (closedOpen = !closedOpen)}>
        {closedOpen ? 'Hide' : 'Show'} the {closed.length} closed
      </button>
      {#if closedOpen}
        <ul class="rows closed small">
          {#each closed as g (g.id)}
            <li class="row">
              <span class="topic">{g.topic}</span>
              <span class="meta faint">
                {#if g.status === 'answered'}
                  answered by {#if g.answer}<a href={docHref(g.answer.address)}>{g.answer.title}</a>{:else}a page you can't open{/if}
                {:else}
                  dismissed{#if g.reason}: {g.reason}{/if}
                {/if}
                {#if g.closed_by} · {g.closed_by}{/if}
              </span>
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
    <p class="faint small note">What people's AI tools searched for and couldn't find, as the tools put it. Nobody is named.</p>
  </section>
{/if}

<style>
  .gaps { display: flex; flex-direction: column; gap: var(--space-2); margin-top: var(--space-5); padding-top: var(--space-4); border-top: 1px solid var(--border); }
  .sec-label { display: flex; align-items: center; gap: var(--space-2); font-size: var(--step-0); }
  .sec-label :global(svg.lucide) { width: 1rem; height: 1rem; color: var(--text-muted); }
  .rows { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-2); }
  .row { display: flex; flex-wrap: wrap; align-items: baseline; gap: var(--space-1) var(--space-3); }
  .topic { flex: 1 1 20rem; min-width: 0; overflow-wrap: anywhere; }
  .meta { flex: 0 1 auto; }
  .acts { display: inline-flex; gap: var(--space-3); }
  .close { display: flex; flex-wrap: wrap; gap: var(--space-2); margin-top: var(--space-2); }
  .close .input { flex: 1 1 18rem; }
  .close .notice { width: 100%; margin: 0; }
  .note { margin: 0; }
  .link-btn {
    border: 0; padding: 0; background: none; font: inherit; color: inherit; cursor: pointer;
    text-decoration: underline; text-decoration-color: var(--border-strong); text-underline-offset: 2px;
  }
  .link-btn:hover { color: var(--text); text-decoration-color: currentColor; }
  .gaps > .link-btn { align-self: flex-start; }
</style>
