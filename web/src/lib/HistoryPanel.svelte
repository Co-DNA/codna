<script lang="ts">
  import { tick, untrack } from 'svelte';
  import X from '@lucide/svelte/icons/x';
  import { acceptedBy, isAiVersion, versionVerb, versionWho } from '$lib/activity';
  import { api } from '$lib/api';
  import { drawDiagrams, onSchemeChange } from '$lib/diagram';
  import { renderMarkdown } from '$lib/markdown';
  import { toolCall } from '$lib/review';
  import { session } from '$lib/session.svelte';
  import { dateTime, relativeTime } from '$lib/time';
  import Loading from '$lib/Loading.svelte';
  import WordDiff from '$lib/WordDiff.svelte';
  import { agentSaid, anyReads, anySaid, times, toolName, toolRead, toolSaid } from '$lib/readsWords';
  import type { Doc, DocumentReads, Revision } from '$lib/types';

  /** The page's activity, in a panel at the window's right edge: its
   *  versions on a strand, newest first, each marked by who made it -- an
   *  ink ring for a person, a strand square for an AI -- with the version's
   *  number, what was said about it, and its change on demand. Any version
   *  can be read as it was, compared with any other, and brought back as a
   *  new version, so nothing in history is lost by restoring from it.
   *
   *  Reads, its second tab, says what AI tools read the page (docs/adr/0033):
   *  this week and the last 30 days by tool, with no one named; agent
   *  accounts by name; your own; and who each tool read for only where the
   *  instance names people. */
  let {
    document: doc,
    canRevert = false,
    show,
    onclose,
    onrevert,
  }: {
    document: Doc;
    canRevert?: boolean;
    /** A version to open at, its change shown: the strand margin's "See
     *  the change". */
    show?: number;
    onclose: () => void;
    onrevert?: (rev: Revision) => Promise<void>;
  } = $props();

  // Focus the panel itself on open, so its heading is announced before its
  // first control.
  let panel = $state<HTMLElement>();
  $effect(() => {
    panel?.focus();
  });

  let revisions = $state<Revision[]>([]);
  let loading = $state(true);
  let error = $state<string | null>(null);
  let from = $state(1);
  let to = $state(1);
  /** The change shown: one version's against the one before (under its
   *  row), or any two compared (under the picker). */
  let diff = $state<{ from: number; to: number; unified: string; row: boolean } | null>(null);
  let diffBusy = $state(false);
  let viewing = $state<Revision | null>(null);
  let viewBusy = $state<number | null>(null);
  let reverting = $state(false);
  const me = $derived(session.user?.id);

  /** Which tab shows: Versions, or Reads. "See the change" opens Versions. */
  let tab = $state<'versions' | 'reads'>('versions');
  let readsOf = $state<DocumentReads | null>(null);
  let readsBusy = $state(false);
  // Asked for when Reads is first opened, and again for another page.
  $effect(() => {
    if (tab !== 'reads') return;
    const id = doc.id;
    untrack(() => void loadReads(id));
  });
  async function loadReads(id: string) {
    readsBusy = true;
    error = null;
    try {
      readsOf = (await api.reads(id)).reads;
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      readsBusy = false;
    }
  }
  // The arrow keys move between the two tabs, as a tab list's do.
  function tabKey(e: KeyboardEvent) {
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight' && e.key !== 'Home' && e.key !== 'End') return;
    e.preventDefault();
    tab = tab === 'versions' ? 'reads' : 'versions';
    void tick().then(() => panel?.querySelector<HTMLElement>(`#activity-tab-${tab}`)?.focus());
  }
  /** "4 Nov", for a day a read was counted on. */
  const onDay = (day: string) => new Date(`${day}T00:00:00Z`).toLocaleDateString(undefined, { day: 'numeric', month: 'short', timeZone: 'UTC' });
  /** Last 30 days, shown only when it says more than this week. */
  const monthMore = $derived(
    readsOf ? readsOf.month.reduce((n, r) => n + r.reads, 0) > readsOf.week.reduce((n, r) => n + r.reads, 0) : false,
  );

  // Reloads when the document reaches a new version, which a revert does.
  // The list stays while it reloads (Loading shows only before there is
  // one), so the row a restore was pressed in is not taken from under the
  // keyboard.
  $effect(() => {
    const id = doc.id;
    void doc.version;
    loading = true;
    api
      .history(id)
      .then((r) => {
        revisions = r.revisions;
        // Newest first from the server; the picker starts on the last change.
        const versions = revisions.map((x) => x.version);
        to = Math.max(...versions, 1);
        from = versions.filter((v) => v < to)[0] ?? to;
        focusMade();
      })
      .catch((err) => (error = err instanceof Error ? err.message : String(err)))
      .finally(() => (loading = false));
  });

  /** The version a restore made, whose row takes focus once the list has
   *  it: the button pressed is gone ("Restore this version" closes with the
   *  text it was under) or disabled, and focus left on nothing would leave
   *  the panel, and its Escape, behind. */
  let focusFor: number | null = null;
  function focusMade() {
    const v = focusFor;
    if (v === null || !revisions.some((r) => r.version === v)) return;
    focusFor = null;
    void tick().then(() => panel?.querySelector<HTMLElement>(`li[data-version="${v}"]`)?.focus());
  }

  async function compare(a: number, b: number, row = false) {
    if (a === b) return;
    diffBusy = true;
    error = null;
    try {
      const got = await api.diff(doc.id, Math.min(a, b), Math.max(a, b));
      diff = { ...got, row };
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      diffBusy = false;
    }
  }

  // Opened at a version, or sent to another while open: once its row is
  // there, once per version asked for.
  let openedAt: number | undefined;
  $effect(() => {
    const v = show;
    if (!v || v < 2 || v === openedAt || loading || !revisions.some((r) => r.version === v)) return;
    openedAt = v;
    tab = 'versions';
    untrack(() => void openAt(v));
  });

  /** Opens at a version: its change shown under its row, the row in view. */
  async function openAt(version: number) {
    await compare(version - 1, version, true);
    await tick();
    panel?.querySelector(`[data-version="${version}"]`)?.scrollIntoView({ block: 'nearest' });
  }

  /** A version's change, under its row: shown, or hidden again. */
  function toggleDiff(rev: Revision) {
    if (diff?.row && diff.to === rev.version) diff = null;
    else void compare(rev.version - 1, rev.version, true);
  }

  async function view(rev: Revision) {
    if (viewing?.version === rev.version) {
      viewing = null;
      return;
    }
    viewBusy = rev.version;
    error = null;
    try {
      viewing = (await api.revision(doc.id, rev.version)).revision;
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      viewBusy = null;
    }
  }

  // A history row has no text, only what is said about the version: its
  // text is asked for before it is brought back. (A version being viewed
  // has it already.)
  async function revert(rev: Revision) {
    if (!onrevert) return;
    reverting = true;
    error = null;
    const before = doc.version;
    try {
      const full = rev.content === undefined ? (await api.revision(doc.id, rev.version)).revision : rev;
      await onrevert(full);
      viewing = null;
      diff = null;
      // Restored: the new version's row, once it is listed. (The page says
      // why when it was not, and the document is as it was.)
      if (doc.version !== before) {
        focusFor = doc.version;
        focusMade();
      }
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      reverting = false;
    }
    // Meanwhile, or when it failed, the panel itself, so the keyboard stays in it.
    await tick();
    if (!panel?.contains(document.activeElement)) panel?.focus();
  }

  const viewed = $derived(viewing ? renderMarkdown(viewing.content ?? '', doc.address, { title: viewing.title }) : null);
  let viewEl = $state<HTMLElement>();
  $effect(() => {
    const el = viewEl;
    if (!el || !viewed?.diagrams) return;
    void viewed.html;
    void drawDiagrams(el);
    return onSchemeChange(() => void drawDiagrams(el));
  });

  function onkeydown(e: KeyboardEvent) {
    // A menu or a select inside answers its own Escape.
    if (e.key !== 'Escape' || e.defaultPrevented) return;
    e.preventDefault();
    onclose();
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<aside class="activity" id="history-panel" bind:this={panel} tabindex="-1" aria-labelledby="activity-h" {onkeydown}>
  <header>
    <h2 id="activity-h">Activity</h2>
    <button class="icon-btn" aria-label="Close" onclick={onclose}><X /></button>
  </header>
  <div class="tabs" role="tablist" aria-label="Activity">
    {#each [['versions', 'Versions'], ['reads', 'Reads']] as const as [key, label] (key)}
      <button
        class="tab"
        role="tab"
        id="activity-tab-{key}"
        aria-selected={tab === key}
        aria-controls="activity-{key}"
        tabindex={tab === key ? 0 : -1}
        onclick={() => (tab = key)}
        onkeydown={tabKey}>{label}</button
      >
    {/each}
  </div>

  <div class="body">
    {#if error}
      <p class="notice notice-error" role="alert">{error}</p>
    {/if}

    <div role="tabpanel" id="activity-versions" aria-labelledby="activity-tab-versions" hidden={tab !== 'versions'}>
    {#if loading && revisions.length === 0}
      <Loading />
    {:else}
      <ol class="strand">
        {#each revisions as rev (rev.version)}
          {@const ai = isAiVersion(rev)}
          <li class="ver" class:ai class:current={rev.version === doc.version} data-version={rev.version} tabindex="-1">
            <p class="who">
              <span><b>{versionWho(rev, me)}</b> {versionVerb(rev)}</span>
              <time datetime={rev.created_at} title={dateTime(rev.created_at)}>{relativeTime(rev.created_at)}</time>
            </p>
            {#if rev.suggestion}
              <p class="ai-note">{rev.suggestion.reason}</p>
            {/if}
            <p class="what">
              {#if rev.suggestion}
                {acceptedBy(rev, me)}
              {:else if rev.change_summary}
                {rev.change_summary}
              {/if}
              <span class="vid">v{rev.version}</span>{#if rev.version === doc.version}<span class="now">current</span>{/if}
            </p>
            {#if rev.suggestion}
              <code class="call">{toolCall({ document: { address: rev.address }, ...rev.suggestion })}</code>
            {/if}
            <div class="acts">
              {#if rev.version > 1}
                <button
                  class="btn"
                  aria-expanded={Boolean(diff?.row && diff.to === rev.version)}
                  aria-label="Diff v{rev.version} against v{rev.version - 1}"
                  disabled={diffBusy}
                  onclick={() => toggleDiff(rev)}>Diff</button
                >
              {/if}
              <button
                class="btn"
                aria-expanded={viewing?.version === rev.version}
                aria-label="View v{rev.version}"
                disabled={viewBusy === rev.version}
                onclick={() => view(rev)}>View</button
              >
              {#if canRevert && rev.version !== doc.version}
                <button class="btn" aria-label="Restore v{rev.version}" disabled={reverting} onclick={() => revert(rev)}>Restore</button>
              {/if}
            </div>

            {#if diff?.row && diff.to === rev.version}
              <div class="change"><WordDiff unified={diff.unified} /></div>
            {/if}

            {#if viewing?.version === rev.version}
              <div class="revision" aria-label="Version {viewing.version}">
                {#if canRevert && viewing.version !== doc.version}
                  <p class="faint small">Restoring writes v{viewing.version}'s text as a new version. Nothing since is lost; it stays here.</p>
                  <button class="btn btn-outline" onclick={() => revert(viewing!)} disabled={reverting}>
                    {reverting ? 'Restoring…' : 'Restore this version'}
                  </button>
                {/if}
                <div class="prose old" bind:this={viewEl}>{@html viewed?.html ?? ''}</div>
              </div>
            {/if}
          </li>
        {/each}
      </ol>

      {#if revisions.length > 1}
        <h3 class="sec-label">Compare two versions</h3>
        <form class="compare" onsubmit={(e) => { e.preventDefault(); compare(from, to); }}>
          <label class="small muted">From
            <select class="input" bind:value={from} aria-label="Compare from">
              {#each revisions as rev (rev.version)}<option value={rev.version}>v{rev.version}</option>{/each}
            </select>
          </label>
          <label class="small muted">To
            <select class="input" bind:value={to} aria-label="Compare to">
              {#each revisions as rev (rev.version)}<option value={rev.version}>v{rev.version}</option>{/each}
            </select>
          </label>
          <button class="btn btn-outline" type="submit" disabled={diffBusy || from === to}>Compare</button>
        </form>
        {#if diff && !diff.row}
          <div class="change compared">
            <p class="faint small">v{diff.from} to v{diff.to}</p>
            <WordDiff unified={diff.unified} />
          </div>
        {/if}
      {/if}
    {/if}
    </div>

    <!-- Reads: a rung per row, from the page to what read it: a strand
         square for an AI tool or an agent, an ink ring for a person. -->
    <div role="tabpanel" id="activity-reads" aria-labelledby="activity-tab-reads" hidden={tab !== 'reads'}>
      {#if readsBusy && !readsOf}
        <Loading />
      {:else if readsOf}
        {#if !anyReads(readsOf) && !anySaid(readsOf.feedback)}
          <p class="empty muted">No AI tool has read it in the last 30 days.</p>
        {/if}
        {#if readsOf.week.length}
          <h3 class="sec-label">This week</h3>
          <ul class="rungs">
            {#each readsOf.week as r (r.via)}
              <li class="ai"><span class="rung" aria-hidden="true"></span><span class="said">{toolRead(r)}</span><time datetime={r.last_at} title={dateTime(r.last_at)}>{relativeTime(r.last_at)}</time></li>
            {/each}
          </ul>
        {/if}
        {#if monthMore}
          <h3 class="sec-label">Last 30 days</h3>
          <ul class="rungs">
            {#each readsOf.month as r (r.via)}
              <li class="ai"><span class="rung" aria-hidden="true"></span><span class="said">{toolRead(r)}</span><time datetime={r.last_at} title={dateTime(r.last_at)}>{relativeTime(r.last_at)}</time></li>
            {/each}
          </ul>
        {/if}
        {#if readsOf.agents.length}
          <h3 class="sec-label">Agent accounts</h3>
          <ul class="rungs">
            {#each readsOf.agents as a (a.id)}
              <li class="ai"><span class="rung" aria-hidden="true"></span><span class="said">{a.name} read it {times(a.reads)}</span><time datetime={a.last_at} title={dateTime(a.last_at)}>{relativeTime(a.last_at)}</time></li>
            {/each}
          </ul>
        {/if}
        {#if readsOf.names && readsOf.people?.length}
          <h3 class="sec-label">Who each tool read it for</h3>
          <ul class="rungs">
            {#each readsOf.people as p (p.via + p.person.id)}
              <li><span class="rung" aria-hidden="true"></span><span class="said">{toolName(p.tool)}, for {me && p.person.id === me ? 'you' : p.person.name}, {times(p.reads)}</span><time datetime={p.last_at} title={dateTime(p.last_at)}>{relativeTime(p.last_at)}</time></li>
            {/each}
          </ul>
        {/if}
        {#if readsOf.mine.length}
          <h3 class="sec-label">Your reads</h3>
          <ul class="rungs">
            {#each readsOf.mine as m (m.via + m.day)}
              <li class="ai"><span class="rung" aria-hidden="true"></span><span class="said">Your {m.tool === 'an AI tool' ? 'AI tool' : m.tool} read it {times(m.reads)} on {onDay(m.day)}</span></li>
            {/each}
          </ul>
        {/if}
        {#if anySaid(readsOf.feedback)}
          {@const f = readsOf.feedback!}
          <h3 class="sec-label">What AI tools said</h3>
          <ul class="rungs">
            {#each f.by_tool as t (t.via)}
              <li class="ai"><span class="rung" aria-hidden="true"></span><span class="said">{toolSaid(t)}</span><time datetime={t.last_at} title={dateTime(t.last_at)}>{relativeTime(t.last_at)}</time></li>
            {/each}
            {#each f.agents as a (a.id)}
              <li class="ai"><span class="rung" aria-hidden="true"></span><span class="said">{agentSaid(a)}</span><time datetime={a.last_at} title={dateTime(a.last_at)}>{relativeTime(a.last_at)}</time></li>
            {/each}
          </ul>
          {#if f.notes.length}
            <h3 class="sec-label">What fell short</h3>
            <ul class="rungs notes" aria-label="What fell short, newest first">
              {#each f.notes as n (n.at + n.via)}
                <li>
                  <span class="rung" aria-hidden="true"></span>
                  <span class="said"><span class="who faint">{toolName(n.tool)}{#if n.person}, for {me && n.person.id === me ? 'you' : n.person.name}{/if}, v{n.version}:</span> {n.note}</span>
                  <time datetime={n.at} title={dateTime(n.at)}>{relativeTime(n.at)}</time>
                </li>
              {/each}
            </ul>
          {/if}
        {/if}
        <p class="faint small note">
          Counted when an AI tool opens the page for someone, and kept 90 days. Reading it here isn't counted.
          {#if !readsOf.names}Colleagues aren't named.{/if}
        </p>
      {/if}
    </div>
  </div>
</aside>

<style>
  /* 360px at the window's right edge, under the top bar: a side panel over
     the page, the full width on a phone. */
  .activity {
    position: fixed;
    top: var(--topbar-h);
    right: 0;
    bottom: 0;
    z-index: 20;
    width: min(360px, 100vw);
    display: flex;
    flex-direction: column;
    border: 1px solid transparent;
    background: var(--bg-raised);
    box-shadow: var(--shadow-xl);
  }
  .activity:focus { outline: none; }
  @media (max-width: 599px) { .activity { width: 100%; } }
  header { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 8px 8px 0 16px; }
  /* Two quiet tabs; the current one is the active fill with the ink bar
     under it. */
  .tabs { display: flex; gap: 2px; padding: 4px 12px 0; border-bottom: 1px solid var(--border); }
  .tab {
    position: relative;
    height: 32px;
    padding: 0 8px;
    border: 0;
    border-radius: var(--radius) var(--radius) 0 0;
    background: none;
    color: var(--text-muted);
    font: inherit;
    font-size: var(--step-0);
    font-weight: 500;
    cursor: pointer;
  }
  .tab:hover { color: var(--text); background: var(--bg-hover); }
  .tab[aria-selected='true'] { color: var(--text); }
  .tab[aria-selected='true']::after { content: ''; position: absolute; left: 8px; right: 8px; bottom: -1px; height: 2px; border-radius: 1px; background: var(--text); }
  .tab:focus-visible { outline: 2px solid var(--focus); outline-offset: -2px; }
  h2 { margin: 0; font-size: var(--step-0); font-weight: 600; }
  .body { flex: 1; overflow-y: auto; overscroll-behavior: contain; padding: 4px 16px 24px; }
  .sec-label { margin: 12px 0 4px; font-size: var(--step--2); font-weight: 500; color: var(--text-faint); }
  p { margin: 0; }

  /* The strand: a rung-coloured line, one mark per version on it. A
     person's is a ring in ink; an AI's a square in the strand. The words
     beside each say whose it is; the marks repeat it for the eye. */
  .strand { position: relative; list-style: none; margin: 0; padding: 0 0 0 26px; }
  .strand::before {
    content: '';
    position: absolute;
    left: 9px;
    top: 14px;
    bottom: 14px;
    width: 2px;
    border-radius: 1px;
    background: var(--dna-rung);
  }
  .ver { position: relative; display: flex; flex-direction: column; gap: 2px; padding: 8px 0 12px; font-size: var(--step-0); }
  .ver::before {
    content: '';
    position: absolute;
    left: -21px;
    top: 13px;
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--bg-raised);
    box-shadow: inset 0 0 0 2px var(--text);
  }
  .ver.ai::before { border-radius: 2px; background: var(--strand); box-shadow: none; }
  .who { display: flex; align-items: baseline; gap: 8px; line-height: 20px; }
  .who > span { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .who b { font-weight: 500; }
  .who time { flex: none; color: var(--text-faint); font-size: var(--step--1); font-variant-numeric: tabular-nums; }
  .what { color: var(--text-muted); overflow-wrap: anywhere; }
  .ai-note { font-size: var(--step--1); }
  .vid {
    margin-left: 4px;
    font-family: var(--font-mono);
    font-weight: 450;
    font-synthesis: none;
    font-variant-ligatures: none;
    font-size: var(--step--2);
    color: var(--text-faint);
  }
  .what > .vid:first-child { margin-left: 0; }
  .now { margin-left: 6px; color: var(--text-faint); font-size: var(--step--2); }
  /* The call that suggested it, in a mono chip. */
  .call {
    display: block;
    margin-top: 2px;
    padding: 2px 6px;
    border-radius: var(--radius-sm);
    background: var(--code-inline-bg);
    color: var(--text-muted);
    font-size: var(--step--1);
    line-height: 1.25rem;
    overflow-wrap: anywhere;
  }
  /* Over the time, on hover and focus, so a row is as tall either way; on
     touch, a line of their own under the row. */
  .acts {
    position: absolute;
    top: 6px;
    right: 0;
    display: flex;
    gap: 2px;
    padding-left: 8px;
    background: var(--bg-raised);
    opacity: 0;
    transition: opacity 0.12s;
  }
  .ver:is(:hover, :focus-within) .acts { opacity: 1; }
  /* A row with its change or its text open is opened out: its actions sit
     on their own line, over what they opened, not over its words. */
  .acts:has([aria-expanded="true"]) { position: static; opacity: 1; margin: 2px 0 0 -8px; padding: 0; background: none; }
  @media (hover: none) {
    .acts { position: static; opacity: 1; margin: 2px 0 0 -8px; padding: 0; background: none; }
  }
  @media (prefers-reduced-motion: reduce) { .acts { transition: none; } }
  .acts .btn { height: 24px; color: var(--text-muted); font-size: var(--step--1); }

  .change { margin-top: 6px; }
  .change :global(.wdiff) { padding: 10px 12px; font-size: var(--step-0); }
  .compared { display: flex; flex-direction: column; gap: 4px; margin-top: 10px; }
  .revision { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; margin-top: 6px; }
  .old {
    align-self: stretch;
    max-width: none;
    max-height: 50vh;
    overflow: auto;
    padding: 10px 12px;
    border-radius: var(--radius-lg);
    background: var(--bg-code);
    font-size: var(--step-0);
  }

  /* A read: the page's dot, a hairline rung, then what read it -- a strand
     square for an AI tool or an agent, an ink ring for a person -- and the
     words beside it say which. */
  .rungs { list-style: none; margin: 0; padding: 0; }
  .rungs li { display: grid; grid-template-columns: 30px minmax(0, 1fr) auto; align-items: center; gap: 8px; min-height: 32px; font-size: var(--step-0); }
  .rung { position: relative; height: 10px; }
  .rung::before { content: ''; position: absolute; left: 0; top: 3px; width: 4px; height: 4px; border-radius: 50%; background: var(--text-faint); }
  .rung::after { content: ''; position: absolute; left: 6px; right: 10px; top: 4.5px; height: 1px; background: var(--dna-rung); }
  .rungs li .rung { background: radial-gradient(circle at calc(100% - 5px) 50%, var(--bg-raised) 2.5px, var(--text) 3px 4.5px, transparent 5px); }
  .rungs li.ai .rung { background: linear-gradient(var(--strand), var(--strand)) right 1px top 1px / 8px 8px no-repeat; }
  .said { overflow-wrap: anywhere; }
  .rungs time { color: var(--text-faint); font-size: var(--step--1); font-variant-numeric: tabular-nums; }
  .empty { margin: 12px 0 4px; font-size: var(--step-0); }
  .note { margin-top: 16px; }

  .compare { display: flex; align-items: end; gap: 8px; flex-wrap: wrap; }
  .compare label { display: flex; flex-direction: column; gap: 4px; }
  .compare .input { width: 5.5rem; }

  @media (forced-colors: active) {
    .rungs li .rung { background: none; border-right: 4px solid CanvasText; }
    .strand::before { background: CanvasText; }
    .ver::before { box-shadow: none; border: 2px solid CanvasText; }
    .ver.ai::before { background: CanvasText; }
  }
</style>
