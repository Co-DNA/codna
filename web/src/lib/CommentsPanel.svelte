<script lang="ts">
  import X from '@lucide/svelte/icons/x';
  import Check from '@lucide/svelte/icons/check';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import Pencil from '@lucide/svelte/icons/pencil';
  import MessageSquarePlus from '@lucide/svelte/icons/message-square-plus';
  import { tick } from 'svelte';
  import { api } from '$lib/api';
  import { ask } from '$lib/confirm.svelte';
  import { toast } from '$lib/toast.svelte';
  import { relativeTime } from '$lib/time';
  import { keyLabel } from '$lib/shortcuts.svelte';
  import { readable } from '$lib/comments';
  import type { Comment, CommentPerson, CommentThread } from '$lib/types';

  /** A page's comments (adr/0048), beside the text on a wide window and
   *  above it on a narrow one: its threads, open ones first, each about a
   *  quoted passage or the whole page, with a box to reply, and Resolve.
   *  A new thread starts from a selection in the page (draft), or from
   *  "Comment on the page". */
  let {
    docId,
    threads,
    canComment,
    draft = null,
    active = null,
    showResolved = false,
    resolvedCount = 0,
    detachedHere = new Set<string>(),
    onclose,
    onselect,
    onchanged,
    ondraftdone,
    onwholepage,
    ontoggleresolved,
  }: {
    docId: string;
    threads: CommentThread[];
    canComment: boolean;
    /** A passage picked to comment on, or the whole page (quote null). */
    draft?: { quote: string | null; start?: number; version?: number; save?: () => Promise<{ start?: number; version?: number } | null> } | null;
    active?: string | null;
    showResolved?: boolean;
    /** How many threads on the page are resolved, shown or not. */
    resolvedCount?: number;
    /** Threads whose passage is not in the text being edited now. */
    detachedHere?: Set<string>;
    onclose: () => void;
    onselect: (id: string) => void;
    onchanged: (thread?: CommentThread | null) => void;
    ondraftdone: () => void;
    onwholepage: () => void;
    ontoggleresolved: () => void;
  } = $props();

  let panel = $state<HTMLElement>();
  let draftText = $state('');
  let draftBox = $state<HTMLTextAreaElement>();
  let busy = $state(false);
  let replies = $state<Record<string, string>>({});
  let editing = $state<{ id: string; text: string } | null>(null);

  const open = $derived(threads.filter((t) => t.status === 'open'));
  const resolved = $derived(threads.filter((t) => t.status === 'resolved'));
  const shown = $derived(showResolved ? [...open, ...resolved] : open);
  /** Resolved threads, counted even while only the open ones are loaded. */
  const resolvedTotal = $derived(Math.max(resolved.length, resolvedCount));

  $effect(() => {
    if (draft) tick().then(() => draftBox?.focus());
  });

  // The active thread is brought into view in the list when a mark is
  // clicked in the page.
  $effect(() => {
    const id = active;
    if (!id || !panel) return;
    tick().then(() => panel?.querySelector(`[data-thread-card="${CSS.escape(id)}"]`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }));
  });

  function who(p: CommentPerson): string {
    if (p.agent) return `${p.name}`;
    return p.tool ? `${p.name} through ${p.tool}` : p.name;
  }

  async function run<T>(what: string, f: () => Promise<T>): Promise<T | undefined> {
    busy = true;
    try {
      return await f();
    } catch (err) {
      toast.error(`Could not ${what}: ${err instanceof Error ? err.message : String(err)}`);
      return undefined;
    } finally {
      busy = false;
    }
  }

  async function submitDraft() {
    if (!draft || !draftText.trim() || busy) return;
    const d = draft;
    const body = draftText;
    const res = await run('comment', async () => {
      // Text not saved yet is saved first: a comment quotes the page as
      // it is saved (adr/0048).
      let at: { start?: number; version?: number } | null = { start: d.start, version: d.version };
      if (d.save) at = await d.save();
      if (at === null) throw new Error('the page was not saved');
      return api.openThread(docId, { quote: d.quote ?? undefined, start: at.start, version: at.version, body });
    });
    if (!res) return;
    draftText = '';
    ondraftdone();
    onchanged(res.thread);
    onselect(res.thread.id);
  }

  async function reply(t: CommentThread) {
    const body = replies[t.id]?.trim();
    if (!body || busy) return;
    const res = await run('reply', () => api.replyToThread(t.id, body));
    if (!res) return;
    replies[t.id] = '';
    onchanged(res.thread);
  }

  async function resolve(t: CommentThread) {
    const body = replies[t.id]?.trim();
    const res = await run('resolve', async () => {
      if (body) await api.replyToThread(t.id, body);
      return api.resolveThread(t.id);
    });
    if (!res) return;
    replies[t.id] = '';
    onchanged(res.thread);
  }

  async function reopen(t: CommentThread) {
    const res = await run('reopen', () => api.reopenThread(t.id));
    if (res) onchanged(res.thread);
  }

  async function removeThread(t: CommentThread) {
    if (!(await ask({ title: 'Delete this thread?', body: 'Its comments go with it, for everyone who reads this page.', confirmLabel: 'Delete', danger: true }))) return;
    const ok = await run('delete the thread', async () => {
      await api.deleteThread(t.id);
      return true;
    });
    if (ok) onchanged(null);
  }

  async function saveEdit() {
    if (!editing || !editing.text.trim()) return;
    const e = editing;
    const res = await run('change the comment', () => api.editComment(e.id, e.text));
    if (!res) return;
    editing = null;
    onchanged(res.thread);
  }

  async function removeComment(c: Comment) {
    if (!(await ask({ title: 'Delete your comment?', confirmLabel: 'Delete', danger: true }))) return;
    const res = await run('delete the comment', () => api.deleteComment(c.id));
    if (res) onchanged(res.thread);
  }

  function submitOnKey(e: KeyboardEvent, go: () => void) {
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      go();
    }
  }

  const quoteOf = (md: string) => {
    const q = readable(md);
    return q.length > 160 ? q.slice(0, 159) + '…' : q;
  };
</script>

<section class="comments" id="comments-panel" bind:this={panel} tabindex="-1" aria-labelledby="comments-h">
  <header>
    <h2 id="comments-h">Comments{#if open.length > 0} <span class="count">{open.length}</span>{/if}</h2>
    <button class="icon-btn" aria-label="Close comments" onclick={onclose}><X /></button>
  </header>

  {#if draft}
    <div class="draft card-ish">
      {#if draft.quote}<blockquote class="quote">{quoteOf(draft.quote)}</blockquote>{:else}<p class="small muted">On the whole page</p>{/if}
      <!-- svelte-ignore a11y_autofocus -->
      <textarea
        bind:this={draftBox}
        bind:value={draftText}
        rows="3"
        placeholder="Write a comment. @name@example.com tells them."
        aria-label="New comment"
        onkeydown={(e) => { if (e.key === 'Escape') ondraftdone(); else submitOnKey(e, submitDraft); }}
      ></textarea>
      <div class="row">
        <button class="btn btn-primary small" disabled={busy || !draftText.trim()} onclick={submitDraft}>Comment</button>
        <button class="btn small" onclick={ondraftdone}>Cancel</button>
        <span class="faint small hint">{keyLabel('mod')}↵</span>
      </div>
    </div>
  {:else if canComment}
    <p class="small muted lead">Select text in the page to comment on it.</p>
    <button class="btn small whole" onclick={onwholepage}><MessageSquarePlus /> Comment on the page</button>
  {/if}

  {#if shown.length === 0 && !draft}
    <p class="small faint">{open.length === 0 && resolvedTotal > 0 && !showResolved ? 'Every thread is resolved.' : 'No comments yet.'}</p>
  {/if}

  <ul class="threads">
    {#each shown as t (t.id)}
      {@const gone = t.detached || detachedHere.has(t.id)}
      <li class="thread" class:active={t.id === active} class:resolved={t.status === 'resolved'} data-thread-card={t.id}>
        {#if t.quote !== null}
          <button class="quote-btn" onclick={() => onselect(t.id)} title={gone ? 'This text is no longer on the page' : 'Show it in the page'}>
            <blockquote class="quote" class:gone>{quoteOf(t.quote)}</blockquote>
          </button>
        {:else}
          <p class="small muted on-page">On the whole page</p>
        {/if}
        {#if gone || t.status === 'resolved'}
          <p class="tags small">
            {#if t.detached}<span class="tag warn">Detached: the text is no longer on the page</span>
            {:else if detachedHere.has(t.id)}<span class="tag warn">Not in your text now</span>{/if}
            {#if t.status === 'resolved'}<span class="tag">Resolved{#if t.resolved_by} by {t.resolved_by}{/if}</span>{/if}
          </p>
        {/if}
        <ol class="list">
          {#each t.comments as c (c.id)}
            <li class="comment">
              {#if c.deleted}
                <p class="small faint">Deleted</p>
              {:else}
                <p class="meta small">
                  <strong>{who(c.author)}</strong>
                  {#if c.author.agent}<span class="agent">agent</span>{/if}
                  <span class="faint">{relativeTime(c.created_at)}{#if c.edited_at} · edited{/if}</span>
                  {#if c.mine && editing?.id !== c.id}
                    <span class="mine">
                      <button class="icon-btn tiny" aria-label="Change your comment" title="Change" onclick={() => (editing = { id: c.id, text: c.body })}><Pencil /></button>
                      <button class="icon-btn tiny" aria-label="Delete your comment" title="Delete" onclick={() => removeComment(c)}><Trash2 /></button>
                    </span>
                  {/if}
                </p>
                {#if editing?.id === c.id}
                  <textarea bind:value={editing.text} rows="3" aria-label="Change your comment" onkeydown={(e) => { if (e.key === 'Escape') editing = null; else submitOnKey(e, saveEdit); }}></textarea>
                  <div class="row">
                    <button class="btn btn-primary small" disabled={busy} onclick={saveEdit}>Save</button>
                    <button class="btn small" onclick={() => (editing = null)}>Cancel</button>
                  </div>
                {:else}
                  <p class="body">{c.body}</p>
                {/if}
              {/if}
            </li>
          {/each}
        </ol>
        {#if t.status === 'open'}
          {#if canComment}
            <textarea
              class="reply"
              rows="1"
              placeholder="Reply"
              aria-label="Reply"
              value={replies[t.id] ?? ''}
              oninput={(e) => (replies[t.id] = e.currentTarget.value)}
              onkeydown={(e) => submitOnKey(e, () => reply(t))}
            ></textarea>
          {/if}
          <div class="row">
            {#if replies[t.id]?.trim()}<button class="btn btn-primary small" disabled={busy} onclick={() => reply(t)}>Reply</button>{/if}
            {#if t.can_resolve}<button class="btn small" disabled={busy} onclick={() => resolve(t)}><Check /> {replies[t.id]?.trim() ? 'Reply and resolve' : 'Resolve'}</button>{/if}
            {#if t.can_delete}<button class="icon-btn" aria-label="Delete this thread" title="Delete this thread" disabled={busy} onclick={() => removeThread(t)}><Trash2 /></button>{/if}
          </div>
        {:else if t.can_resolve}
          <div class="row"><button class="btn small" disabled={busy} onclick={() => reopen(t)}><RotateCcw /> Reopen</button></div>
        {/if}
      </li>
    {/each}
  </ul>

  {#if resolvedTotal > 0}
    <button class="link-btn small" onclick={ontoggleresolved}>{showResolved ? 'Hide resolved' : `Show ${resolvedTotal} resolved`}</button>
  {/if}
</section>

<style>
  .comments { display: flex; flex-direction: column; gap: var(--space-3); padding: var(--space-4); }
  .comments:focus { outline: none; }
  header { display: flex; align-items: center; justify-content: space-between; }
  h2 { font-size: var(--step-1); display: flex; align-items: center; gap: var(--space-2); }
  .count { font-size: var(--step--1); color: var(--text-muted); font-weight: 500; }
  p { margin: 0; }
  .lead { margin-top: calc(-1 * var(--space-2)); }
  .whole { align-self: flex-start; }
  .threads { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-3); }
  .thread, .draft {
    border: 1px solid var(--border); border-radius: var(--radius-lg); background: var(--bg-raised);
    padding: var(--space-3); display: flex; flex-direction: column; gap: var(--space-2);
  }
  .thread.active { border-color: var(--border-strong); box-shadow: var(--shadow-sm, none); }
  .thread.resolved { opacity: 0.75; }
  .quote-btn { all: unset; cursor: pointer; display: block; border-radius: var(--radius); }
  .quote-btn:focus-visible { outline: 2px solid var(--focus); outline-offset: 2px; }
  .quote {
    margin: 0; padding: 2px 0 2px var(--space-2); border-left: 3px solid var(--mark-strong, #d9b84a);
    color: var(--text-muted); font-size: var(--step--1); white-space: pre-wrap; overflow-wrap: anywhere;
  }
  .quote.gone { text-decoration: line-through; text-decoration-color: var(--border-strong); border-left-color: var(--border-strong); }
  .on-page { font-style: italic; }
  .tags { display: flex; flex-wrap: wrap; gap: var(--space-1); }
  .tag { padding: 1px 6px; border-radius: 999px; background: var(--bg-hover); color: var(--text-muted); }
  .tag.warn { background: var(--warn-bg); color: var(--warn); }
  .list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-2); }
  .comment { display: flex; flex-direction: column; gap: 2px; }
  .meta { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
  .agent { font-size: 0.75em; padding: 0 5px; border-radius: 999px; background: var(--accent-bg); color: var(--text-muted); }
  .mine { margin-left: auto; display: inline-flex; gap: 2px; }
  .icon-btn.tiny { width: 22px; height: 22px; }
  .icon-btn.tiny :global(svg.lucide) { width: 0.8rem; height: 0.8rem; }
  .body { white-space: pre-wrap; overflow-wrap: anywhere; }
  textarea {
    width: 100%; resize: vertical; font: inherit; font-size: var(--step--1);
    padding: 6px 8px; border: 1px solid var(--border); border-radius: var(--radius); background: var(--bg);
    color: var(--text);
  }
  textarea.reply { min-height: 32px; }
  textarea:focus-visible { outline: 2px solid var(--focus); outline-offset: 0; }
  .row { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
  .hint { margin-left: auto; }
  .link-btn { align-self: flex-start; }
</style>
