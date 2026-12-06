<script lang="ts">
  import { tick } from 'svelte';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import { suggesterWords } from '$lib/review';
  import type { AiWritten } from '$lib/types';

  /** What AI tools wrote into the page, in its header: a small icon in the
   *  row under the title, and the card it opens -- for each version an AI
   *  wrote that still stands, whose AI wrote it, who accepted it and when
   *  (or, for a version a person's AI tool saved directly, when it did), the
   *  AI's reason, and the way to the change in Activity. While the card is
   *  open the page tints the blocks (StrandBands). A disclosure, not a
   *  dialog: focus stays on the icon, the card next after it; Escape or a
   *  click elsewhere closes it, and focus goes back to the icon. The words
   *  say where the text came from; they are not a warning. */
  let {
    writers,
    me,
    open = $bindable(false),
    onsee,
  }: {
    /** One per version, newest first; changed: some of its text replaced
     *  what was there, rather than was written fresh. */
    writers: { written: AiWritten; changed: boolean }[];
    /** The reader's id: their own AI tool is "your AI tool". */
    me?: string;
    open?: boolean;
    /** Opens Activity at the change that wrote it. */
    onsee: (version: number) => void;
  } = $props();

  const id = $props.id();
  let root = $state<HTMLElement>();
  let button = $state<HTMLButtonElement>();
  let card = $state<HTMLElement>();

  function acceptedOn(iso: string): string {
    const d = new Date(iso);
    const thisYear = d.getFullYear() === new Date().getFullYear();
    return d.toLocaleDateString('en-GB', { day: 'numeric', month: 'long', ...(thisYear ? {} : { year: 'numeric' }) });
  }

  const rows = $derived(
    writers.map(({ written, changed }) => {
      const who = suggesterWords(written, me).replace(/,$/, '');
      const when = written.direct ? written.at : written.accepted_at;
      const date = when ? acceptedOn(when) : null;
      const accepter = written.accepted_by ? (me && written.accepted_by.id === me ? 'You' : written.accepted_by.name) : null;
      return { written, changed, who, date, accepter };
    }),
  );

  const label = $derived.by(() => {
    if (rows.length === 1) {
      const r = rows[0];
      return `${r.changed ? 'Changed' : 'Written'} by ${r.who.replace(/^Your /, 'your ')}${r.date ? `, ${r.written.direct ? '' : 'accepted '}${r.date}` : ''}`;
    }
    return `Parts written by AI, in ${rows.length} changes`;
  });

  async function toggle() {
    open = !open;
    if (!open) return;
    await tick();
    card?.scrollIntoView({ block: 'nearest' });
  }

  async function close(refocus: boolean) {
    open = false;
    if (refocus) {
      await tick();
      button?.focus();
    }
  }

  // While open: a click elsewhere, or focus going elsewhere, closes it.
  $effect(() => {
    if (!open) return;
    const away = (e: Event) => {
      if (root && e.target instanceof Node && !root.contains(e.target)) void close(false);
    };
    document.addEventListener('click', away, true);
    document.addEventListener('focusin', away);
    return () => {
      document.removeEventListener('click', away, true);
      document.removeEventListener('focusin', away);
    };
  });
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<span
  class="ai-written"
  bind:this={root}
  onkeydown={(e) => {
    if (e.key === 'Escape' && open) {
      e.preventDefault();
      void close(true);
    }
  }}
>
  <button
    class="ai-btn"
    type="button"
    bind:this={button}
    aria-expanded={open}
    aria-controls="{id}-card"
    aria-label={label}
    title={label}
    onclick={toggle}
  ><Sparkles aria-hidden="true" /></button>
  {#if open}
    <div class="strand-card" id="{id}-card" bind:this={card}>
      {#each rows as r (r.written.version)}
        <div class="row">
          <p class="who-ai"><span class="ai-dot" aria-hidden="true"></span>{r.who} {r.changed ? 'changed parts of this page' : 'wrote parts of this page'}</p>
          <p class="meta">
            {#if r.written.direct}Saved as version {r.written.version}{r.date ? ` on ${r.date}` : ''}, with no suggestion to accept
            {:else if r.accepter && r.date}{r.accepter} accepted it on {r.date}, version {r.written.version}
            {:else}Accepted into version {r.written.version}{/if}
          </p>
          {#if r.written.reason}<p class="ai-note">{r.written.reason}</p>{/if}
          <button class="btn" onclick={() => { open = false; onsee(r.written.version); }}>See the change</button>
        </div>
      {/each}
    </div>
  {/if}
</span>

<style>
  .ai-written { position: relative; display: inline-flex; }
  .ai-btn {
    display: inline-flex; align-items: center; justify-content: center;
    width: 24px; height: 24px; padding: 0;
    border: 0; border-radius: var(--radius-sm);
    background: transparent; color: var(--strand);
    cursor: pointer;
  }
  .ai-btn :global(svg) { width: 15px; height: 15px; }
  .ai-btn:hover, .ai-btn[aria-expanded="true"] { background: var(--strand-bg); color: var(--strand-hover); }
  .ai-btn:focus-visible { outline: 2px solid var(--focus); outline-offset: 1px; }

  .strand-card {
    position: absolute;
    z-index: 30;
    left: -8px;
    top: calc(100% + 6px);
    width: min(340px, calc(100vw - 32px));
    max-height: min(60vh, 480px);
    overflow-y: auto;
    padding: 4px 14px;
    border: 1px solid transparent;
    border-radius: var(--radius-lg);
    background: var(--bg-raised);
    box-shadow: var(--shadow-lg);
    font-size: var(--step-0);
    line-height: 20px;
    /* Brought into view clear of the top bar. */
    scroll-margin: calc(var(--topbar-h) + 8px) 0 16px;
  }
  .row { padding: 8px 0; }
  .row + .row { border-top: 1px solid var(--border); }
  .strand-card p { margin: 0; }
  .who-ai { display: flex; align-items: center; gap: 6px; font-weight: 600; }
  .strand-card .meta { margin-top: 2px; color: var(--text-faint); font-size: var(--step--1); }
  /* The AI's own words, cut at three lines: Activity has them whole. */
  .strand-card .ai-note { margin-top: 8px; display: -webkit-box; -webkit-line-clamp: 3; line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden; }
  .strand-card .btn { margin: 8px 0 0 -8px; }
  @media (forced-colors: active) { .ai-btn { color: CanvasText; } }
</style>
