<script lang="ts">
  import { tick } from 'svelte';
  import Check from '@lucide/svelte/icons/check';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import CircleSlash from '@lucide/svelte/icons/circle-slash';
  import FileText from '@lucide/svelte/icons/file-text';
  import FilePenLine from '@lucide/svelte/icons/file-pen-line';
  import AtSign from '@lucide/svelte/icons/at-sign';
  import Folder from '@lucide/svelte/icons/folder';
  import Upload from '@lucide/svelte/icons/upload';
  import PenLine from '@lucide/svelte/icons/pen-line';
  import Quote from '@lucide/svelte/icons/quote';
  import ClipboardCheck from '@lucide/svelte/icons/clipboard-check';
  import Copy from '@lucide/svelte/icons/copy';
  import FilePlus from '@lucide/svelte/icons/file-plus';
  import TextCursorInput from '@lucide/svelte/icons/text-cursor-input';
  import ThumbsDown from '@lucide/svelte/icons/thumbs-down';
  import Volume2 from '@lucide/svelte/icons/volume-2';
  import Pause from '@lucide/svelte/icons/pause';
  import { instance } from '$lib/instance.svelte';
  import { listen } from '$lib/listen.svelte';
  import { docHref } from '$lib/address';
  import { answerTitle, answering, exchanges, isChange, stepsOf, tookFor, turnEndingAt, waitingTools, type Turn } from '$lib/chat';
  import { answerKey, chat } from '$lib/chat.svelte';
  import ChatSaveDialog from '$lib/ChatSaveDialog.svelte';
  import { renderMarkdown } from '$lib/markdown';
  import { keyLabel } from '$lib/shortcuts.svelte';
  import { toast } from '$lib/toast.svelte';
  import type { ChatItem, ChatPreview, ChatTool } from '$lib/types';
  import WordDiff from '$lib/WordDiff.svelte';

  // A conversation with the chat (docs/adr/0050), as the panel and the Chat
  // page both show it. What the person wrote is a bubble, with what they
  // were looking at above it. What the chat wrote is plain text on the
  // surface. What it looked up on the way is its work trace, drawn as a
  // strand above the answer and folded away once the answer starts. A change
  // it asks about is a card with Do it and Don't, and afterwards one line.

  let {
    items,
    streaming = false,
    readonly = false,
    compact = false,
    ondecide,
  }: {
    items: ChatItem[];
    streaming?: boolean;
    readonly?: boolean;
    compact?: boolean;
    ondecide?: (tool: ChatTool, yes: boolean) => void;
  } = $props();

  // An answer is drawn as it arrives, before its person has read a word of
  // it, so nothing in it may be fetched from another site: an image there is
  // a link. The same holds for a page the chat offers to make.
  const html = (text: string) => renderMarkdown(text, 'output:chat', { noRemoteLoads: true }).html;
  const stateLabel: Record<ChatTool['state'], string> = {
    running: 'Running', done: 'Done', refused: 'Could not', waiting: 'Waits for you', declined: 'Not done',
    local: 'Waits for the desktop app',
  };
  const cut = (s: string, n: number) => (s.length > n ? s.slice(0, n).trimEnd() + '…' : s);

  // The conversation, cut where the person wrote: each of their messages
  // with everything the chat did about it.
  const turns = $derived(exchanges(items));
  // A closed conversation is another one: what the open one measured and
  // was asked is not its.
  const asked = $derived(readonly ? {} : chat.asked);
  const worked = $derived(readonly ? {} : chat.worked);
  const since = $derived(readonly ? null : chat.since);

  // The seconds on "Working": a clock that runs only while the chat works.
  let now = $state(Date.now());
  $effect(() => {
    if (since === null) return;
    now = Date.now();
    const t = setInterval(() => (now = Date.now()), 500);
    return () => clearInterval(t);
  });
  const seconds = (asks: number) => Math.floor(((worked[asks] ?? 0) + (since === null ? 0 : Math.max(0, now - since))) / 1000);

  // What the chat wrote before calling something it looked up is on the way
  // to the answer, and reads above the trace; anything else it wrote, the
  // answer or what it says of a change it asks about, reads below.
  const saidOnTheWay = (item: ChatItem) => Boolean(item.tools?.some((t) => !isChange(t, asked)));

  // A trace folds away when the answer starts; the person opens it again.
  let opened = $state<Record<number, boolean>>({});
  const stepsLabel = (n: number) => (n === 1 ? '1 step' : `${n} steps`);

  // ⌘↵ says yes to the first change that waits (lib/chat.svelte.ts), so that
  // card carries the hint; and focus goes to it when it starts to wait, if it
  // was in the chat or nowhere, since the message box is closed meanwhile.
  // A change already waiting when the thread opens takes no focus.
  const first = $derived(readonly ? undefined : waitingTools(items)[0]?.id);
  const mod = keyLabel('mod');
  let list = $state<HTMLOListElement | null>(null);
  let attended: string | undefined | null = null;
  $effect(() => {
    const id = first;
    if (attended === null || id === attended || !id) {
      attended = id;
      return;
    }
    attended = id;
    void tick().then(() => {
      const zone = list?.closest('[data-chat]');
      const at = document.activeElement;
      if (!zone || !(at === null || at === document.body || zone.contains(at))) return;
      list?.querySelector<HTMLElement>(`[data-change="${CSS.escape(id)}"]`)?.focus({ preventScroll: true });
    });
  });

  /** A message written just now rises into place; one that was there when
   *  the thread opened does not. */
  function rise(node: HTMLElement, at: string | undefined) {
    if (!at || Date.now() - Date.parse(at) < 2000) node.classList.add('rise');
  }

  // Under each answer: the pages it read and changed, and what can be done
  // with it -- copied, kept as a page, put into the page being edited.
  let saving = $state<{ turn: Turn; key: string } | null>(null);
  let copied = $state<string | null>(null);
  async function copy(turn: Turn, key: string) {
    try {
      await navigator.clipboard.writeText(turn.answer);
      copied = key;
      setTimeout(() => { if (copied === key) copied = null; }, 2000);
    } catch {
      toast.error('Could not copy: the browser did not allow it.');
    }
  }
  function insert(turn: Turn) {
    const into = chat.inserter;
    if (!into) return;
    into.insert(turn.answer);
    toast.success(`Put into ${into.title}`);
  }
  // The Wrong mark (docs/adr/0052): one click, and what was wrong if the
  // person wants to say. The nightly run learns most from it.
  let wrongFor = $state<string | null>(null);
  let wrongNote = $state('');
  async function markWrong(item: ChatItem, wrong: boolean) {
    try {
      await chat.markWrong(item, wrong, wrong ? wrongNote : '');
      wrongFor = null;
      wrongNote = '';
      if (wrong) toast.success('Marked wrong. Your chat learns from it tonight.');
    } catch {
      toast.error('Could not mark it.');
    }
  }

  // A new page's text is read as if from where it will be.
  const newPageBase = (pv: ChatPreview) => (pv.address?.includes(':') ? `${pv.address}/new-page` : `${pv.address || 'output'}:new-page`);
</script>

<ol class="turns" class:compact aria-live="polite" bind:this={list}>
  {#each turns as e, n (e.from)}
    {@const mine = e.asked >= 0 ? items[e.asked] : null}
    {@const live = streaming && n === turns.length - 1}
    {#if mine}
      <li class="turn user" use:rise={mine.at}>
        {#if mine.context}
          {@const c = mine.context}
          <div class="about small">
            {#if c.document_id && c.address}
              <a href={docHref(c.address)} title={c.address}><FileText />{c.title || c.address}</a>
            {:else if c.folder}
              <span><Folder />{c.folder}</span>
            {/if}
            {#if c.selection}<span class="sel" title={c.selection}><Quote />{cut(c.selection, 60)}</span>{/if}
            {#each c.pages ?? [] as p (p.document_id)}
              {#if p.address}
                <a href={docHref(p.address)} title={p.added ? `Added to Raw: ${p.address}` : p.address}>{#if p.added}<Upload />{:else}<AtSign />{/if}{p.title || p.address}</a>
              {:else}
                <span>{#if p.added}<Upload />{:else}<AtSign />{/if}{p.title}</span>
              {/if}
            {/each}
          </div>
        {/if}
        <div class="said">{mine.text}</div>
      </li>
    {/if}
    {#if e.to > e.from || live}
      {@const steps = stepsOf(items, e, asked)}
      {@const waits = items.slice(e.from, e.to).some((i) => i.tools?.some((t) => t.state === 'waiting'))}
      {@const working = live && !waits && !answering(items)}
      {@const open = working || Boolean(opened[e.from])}
      {@const last = e.to - 1}
      <li class="turn assistant" use:rise={items[e.from]?.at}>
        <!-- What it said on the way to a call comes first, as it was
             written; then the trace of the calls; then its answer. -->
        {#each items.slice(e.from, e.to) as item, k (e.from + k)}
          {#if item.text && saidOnTheWay(item)}
            <div class="answer prose">{@html html(item.text)}</div>
          {/if}
        {/each}
        {#if working || steps.length}
          <div class="trace">
            {#if working}
              {@const s = seconds(e.asked)}
              <p class="working">Working{#if s >= 1}<span aria-hidden="true">, {s}s</span>{/if}</p>
            {:else}
              <button class="worked" type="button" aria-expanded={open} aria-controls="chat-steps-{e.from}"
                onclick={() => (opened[e.from] = !open)}>
                {#if worked[e.asked] !== undefined}Worked for {tookFor(worked[e.asked])}{:else}Worked in {stepsLabel(steps.length)}{/if}
                <ChevronDown />
              </button>
            {/if}
            {#if steps.length}
              <div class="fold" class:open id="chat-steps-{e.from}">
                <ol class="steps">
                  {#each steps as tool (tool.id)}
                    <li class="step {tool.state}">
                      {#if tool.page?.address && tool.state === 'done'}
                        <a class="sentence" href={docHref(tool.page.address)} title={tool.page.title || tool.page.address}>{tool.sentence}</a>
                      {:else}
                        <span class="sentence">{tool.sentence}</span>
                      {/if}
                      {#if tool.state === 'refused' || tool.state === 'local'}
                        {' '}<span class="state">{stateLabel[tool.state]}</span>
                      {:else}
                        <span class="sr-only">{stateLabel[tool.state]}</span>
                      {/if}
                    </li>
                  {/each}
                </ol>
              </div>
            {/if}
          </div>
        {/if}
        {#each items.slice(e.from, e.to) as item, k (e.from + k)}
          {#if item.text && !saidOnTheWay(item)}
            <div class="answer prose">{@html html(item.text)}</div>
          {/if}
          {#each (item.tools ?? []).filter((t) => isChange(t, asked)) as tool (tool.id)}
            {#if tool.state === 'waiting'}
              <div class="change" role="group" aria-label="A change waits for your yes" tabindex="-1" data-change={tool.id}>
                <p class="what"><PenLine /><span>{tool.sentence}<span class="sr-only">. {stateLabel.waiting}</span></span></p>
                {#if tool.preview}
                  {@const pv = tool.preview}
                  <div class="preview">
                    {#if pv.problem}<p class="notice notice-warn small">{pv.problem}</p>{/if}
                    {#each pv.notes ?? [] as note (note)}<p class="notice small">{note}</p>{/each}
                    {#if pv.retitled}<p class="small">Renames “{pv.title}” to “{pv.retitled}”.</p>{/if}
                    {#if pv.diff}
                      <div class="scroll" role="region" aria-label="What it would change in {pv.title || pv.address}" tabindex="-1"><WordDiff unified={pv.diff} small /></div>
                    {:else if pv.sends}
                      <pre class="scroll sends" role="region" aria-label="What it sends to {pv.address}" tabindex="-1">{pv.sends}</pre>
                    {:else if pv.content}
                      <div class="scroll newpage prose" role="region" aria-label="The new page" tabindex="-1">{@html renderMarkdown(pv.content, newPageBase(pv), { noRemoteLoads: true }).html}</div>
                    {/if}
                    {#if pv.cut}<p class="faint small">It is long: this shows its start.</p>{/if}
                    {#if pv.given?.length}
                      <!-- Everything else the call was given: the yes is to all of it. -->
                      <dl class="given" aria-label="What else it was given">
                        {#each pv.given as g (g.name)}
                          <div class:long={g.long}>
                            <dt>{g.name}</dt>
                            <dd>
                              {#if g.long}<pre class="scroll sends" role="region" aria-label={g.name} tabindex="-1">{g.value}</pre>{:else}{g.value}{/if}
                              {#if g.cut}<span class="faint small">It is long: this shows its start.</span>{/if}
                            </dd>
                          </div>
                        {/each}
                      </dl>
                    {/if}
                  </div>
                {/if}
                {#if !readonly}
                  <div class="decide">
                    <button class="btn btn-primary" type="button" disabled={streaming} onclick={() => ondecide?.(tool, true)}
                      aria-keyshortcuts={tool.id === first ? 'Meta+Enter Control+Enter' : undefined}>
                      Do it{#if tool.id === first}{' '}<kbd aria-hidden="true">{mod}{mod.length > 1 ? ' ' : ''}↵</kbd>{/if}
                    </button>
                    <button class="btn" type="button" disabled={streaming} onclick={() => ondecide?.(tool, false)}>Don't</button>
                  </div>
                {/if}
              </div>
            {:else}
              <p class="outcome {tool.state}">
                <span class="mark" aria-hidden="true">
                  {#if tool.state === 'done'}<Check />{:else if tool.state === 'running'}<span class="rung"></span>{:else}<CircleSlash />{/if}
                </span>
                <span>
                  {#if tool.page?.address && tool.state === 'done'}
                    <a class="sentence" href={docHref(tool.page.address)} title={tool.page.title || tool.page.address}>{tool.sentence}</a>
                  {:else}
                    <span class="sentence">{tool.sentence}</span>
                  {/if}
                  {#if tool.state === 'declined' || tool.state === 'refused' || tool.state === 'local'}
                    {' '}<span class="state">{stateLabel[tool.state]}</span>
                  {:else}
                    <span class="sr-only">{stateLabel[tool.state]}</span>
                  {/if}
                </span>
              </p>
            {/if}
          {/each}
        {/each}
        {#if e.to > e.from}
          {@const item = items[last]}
          {@const turn = live ? null : turnEndingAt(items, last)}
          {#if turn}
            {@const key = answerKey(item, last)}
            {#if turn.read.length || turn.changed.length}
              <div class="sources small">
                {#if turn.read.length}
                  <span class="faint">Read</span>
                  {#each turn.read as p (p.document_id)}
                    <a class="src" href={p.address ? docHref(p.address) : undefined} title={p.address}><FileText /><span>{p.title || p.address}</span></a>
                  {/each}
                {/if}
                {#if turn.changed.length}
                  <span class="faint">Changed</span>
                  {#each turn.changed as p (p.document_id)}
                    <a class="src" href={p.address ? docHref(p.address) : undefined} title={p.address}><FilePenLine /><span>{p.title || p.address}</span></a>
                  {/each}
                {/if}
              </div>
            {/if}
            {#if turn.answer && !waits}
              <div class="acts" class:latest={last === items.length - 1} class:kept={!!chat.saved[key] || !!item.wrong || wrongFor === key}>
                <button class="act" type="button" onclick={() => copy(turn, key)}>
                  {#if copied === key}<ClipboardCheck /> Copied{:else}<Copy /> Copy{/if}
                </button>
                {#if chat.saved[key]}
                  <a class="act" href={docHref(chat.saved[key].address)}><Check /> Saved as {chat.saved[key].title}</a>
                {:else}
                  <button class="act" type="button" onclick={() => (saving = { turn, key })}><FilePlus /> Save as page</button>
                {/if}
                {#if chat.inserter && !readonly}
                  <button class="act" type="button" title="Put this answer where the cursor is in {chat.inserter.title}, in place of any text selected there"
                    onclick={() => insert(turn)}><TextCursorInput /> Insert</button>
                {/if}
                {#if item.id && instance.current?.speech}
                  {@const answerId = item.id}
                  {@const listening = listen.isPlaying('answer', answerId)}
                  <button class="act" type="button" aria-pressed={listen.is('answer', answerId)}
                    title={listening ? 'Pause reading aloud' : 'Read this answer aloud'}
                    onclick={() => listen.toggle({ kind: 'answer', id: answerId, title: answerTitle(turn) })}>
                    {#if listening}<Pause /> Pause{:else}<Volume2 /> Read aloud{/if}
                  </button>
                {/if}
                {#if item.id}
                  {#if item.wrong}
                    <button class="act wrong" type="button" title={item.wrong.note ? `You said: ${item.wrong.note}. Click to take the mark away.` : 'Click to take the mark away.'}
                      onclick={() => markWrong(item, false)}><ThumbsDown /> Marked wrong</button>
                  {:else if wrongFor !== key}
                    <button class="act" type="button" title="This answer was wrong: your chat learns from it tonight"
                      onclick={() => { wrongFor = key; wrongNote = ''; }}><ThumbsDown /> Wrong</button>
                  {/if}
                {/if}
              </div>
              {#if wrongFor === key && !item.wrong}
                <form class="wrong-form" onsubmit={(ev) => { ev.preventDefault(); void markWrong(item, true); }}>
                  <!-- svelte-ignore a11y_autofocus -->
                  <input class="input small" bind:value={wrongNote} placeholder="What was wrong? (you may leave it empty)" maxlength="1000"
                    aria-label="What was wrong with this answer" autofocus />
                  <button class="btn small btn-primary" type="submit">Mark wrong</button>
                  <button class="btn small" type="button" onclick={() => (wrongFor = null)}>Cancel</button>
                </form>
              {/if}
            {/if}
          {/if}
        {/if}
      </li>
    {/if}
  {/each}
</ol>

<ChatSaveDialog turn={saving?.turn ?? null} onclose={() => (saving = null)}
  onsaved={(page) => { if (saving) chat.saved[saving.key] = page; }} />

<style>
  .turns { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-4); }
  .turns.compact { gap: var(--space-3); }
  /* A new message rises 8px and fades in; nothing else here moves but a
     running step's rung. */
  .turn:global(.rise) { animation: rise var(--dur-3) var(--ease-out) both; }
  @keyframes rise { from { opacity: 0; transform: translateY(8px); } }

  /* What the person wrote: a bubble on the raised colour, at the right. */
  .turn.user { align-self: flex-end; max-width: 86%; display: flex; flex-direction: column; align-items: flex-end; gap: 4px; }
  .about { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: var(--space-2); color: var(--text-faint); }
  .about a, .about span { display: inline-flex; align-items: center; gap: 4px; max-width: 100%; color: inherit; text-decoration: none; }
  .about a:hover { color: var(--text-muted); text-decoration: underline; }
  .about :global(svg) { width: 12px; height: 12px; flex: none; }
  .about .sel { font-style: italic; overflow-wrap: anywhere; }
  .said {
    padding: var(--space-2) var(--space-3); border-radius: var(--radius-xl) var(--radius-xl) 4px var(--radius-xl);
    background: var(--bg-raised); box-shadow: var(--shadow-sm);
    white-space: pre-wrap; overflow-wrap: anywhere; line-height: var(--leading-page);
  }

  /* What the chat wrote: plain text on the surface. The strand is in its
     trace, where it marks what the AI did. */
  .turn.assistant { display: flex; flex-direction: column; gap: var(--space-2); min-width: 0; }
  .answer { overflow-wrap: anywhere; line-height: var(--leading-page); }
  .answer :global(> :first-child) { margin-top: 0; }
  .answer :global(> :last-child) { margin-bottom: 0; }
  .compact .answer { font-size: var(--step-0); }

  /* The work trace. Its line says Working, then becomes the button that
     folds the steps away and opens them again. */
  .trace { display: flex; flex-direction: column; }
  .working, .worked {
    align-self: flex-start; min-height: var(--control-h-sm); margin: 0;
    font-size: var(--step--1); line-height: var(--control-h-sm); color: var(--text-muted); font-variant-numeric: tabular-nums;
  }
  .worked {
    display: inline-flex; align-items: center; gap: 4px;
    margin-left: -6px; padding: 0 6px; border: 0; border-radius: var(--radius-sm);
    background: none; font-family: inherit; cursor: pointer; transition: background var(--dur-1), color var(--dur-1);
  }
  .worked:hover { background: var(--bg-hover); color: var(--text); }
  .worked:focus-visible { border-radius: var(--radius-sm); }
  .worked :global(svg) { width: 14px; height: 14px; transition: rotate var(--dur-2) var(--ease-out); }
  .worked[aria-expanded="false"] :global(svg) { rotate: -90deg; }
  /* Folded, the steps have no height and are out of reach of Tab and of a
     screen reader; visibility waits for the fold to finish. */
  .fold {
    display: grid; grid-template-rows: 0fr; visibility: hidden;
    transition: grid-template-rows var(--dur-3) var(--ease-out), visibility 0s var(--dur-3);
  }
  .fold.open { grid-template-rows: 1fr; visibility: visible; transition: grid-template-rows var(--dur-3) var(--ease-out), visibility 0s; }
  /* Drawn as a strand: two rails down the side, and a rung for each step.
     A rung is grey and pulses while its step runs, and is drawn in from the
     left in the strand's colour once it is done. */
  .steps {
    list-style: none; margin: 2px 0 0; padding: 0 0 0 26px; min-height: 0; overflow: hidden;
    font-size: var(--step--1); color: var(--text-muted);
    background:
      linear-gradient(var(--dna-rung), var(--dna-rung)) 3px 0 / 1px 100% no-repeat,
      linear-gradient(var(--dna-rung), var(--dna-rung)) 13px 0 / 1px 100% no-repeat;
  }
  .step { position: relative; padding: 3px 0; overflow-wrap: anywhere; }
  .step::before {
    content: ""; position: absolute; left: -23px; top: 11px; width: 11px; height: 2px; border-radius: 1px;
    background: var(--dna-rung); transform-origin: left;
  }
  .step.running::before { animation: pend 0.8s ease-in-out infinite alternate; }
  .step.done::before { background: var(--strand); animation: rung var(--dur-3) var(--ease-out) both; }
  @keyframes pend { to { opacity: 0.3; } }
  @keyframes rung { from { transform: scaleX(0); } }
  .step.refused { color: var(--text-faint); }
  a.sentence { color: inherit; text-decoration: none; }
  a.sentence:hover { color: var(--text); text-decoration: underline; }

  /* A change that waits: a card saying what it would do, showing it, and
     asking. */
  .change {
    display: flex; flex-direction: column; gap: var(--space-3); min-width: 0; padding: var(--space-3);
    border-radius: var(--radius-lg); background: var(--bg-raised); box-shadow: var(--shadow-sm);
  }
  /* Focus is put on the card as it starts to wait: a ring as quiet as the
     message box's, since nothing was pressed to get here. */
  .change:focus-visible { outline: 2px solid var(--border-strong); outline-offset: 0; border-radius: var(--radius-lg); }
  .what { display: flex; gap: var(--space-2); margin: 0; font-weight: 500; overflow-wrap: anywhere; }
  .what :global(svg) { width: 16px; height: 16px; margin-top: 2px; flex: none; color: var(--warn); }
  .what > span { min-width: 0; }
  .decide { display: flex; flex-wrap: wrap; gap: var(--space-2); }
  .decide .btn { min-height: 28px; }
  /* The key that does it, on the ink of the button. */
  .decide kbd {
    padding: 1px 5px; border: 0; border-radius: 4px; background: color-mix(in srgb, var(--on-accent) 18%, transparent);
    color: inherit; font-size: var(--step--2); font-weight: 500; line-height: 1.3;
  }
  .preview { display: flex; flex-direction: column; gap: var(--space-2); min-width: 0; }
  .preview p { margin: 0; }
  .preview .scroll { max-height: 18rem; overflow: auto; border-radius: var(--radius); }
  .preview .sends {
    margin: 0; padding: var(--space-2) var(--space-3); background: var(--bg-code); font-size: var(--step--1);
    white-space: pre-wrap; overflow-wrap: anywhere;
  }
  .preview .newpage { padding: var(--space-2) var(--space-3); background: var(--bg-code); font-size: var(--step--1); }
  /* What else the call was given: a name and its value a line, a long one under its name. */
  .given { display: flex; flex-direction: column; gap: var(--space-1); margin: 0; font-size: var(--step--1); min-width: 0; }
  .given > div { display: grid; grid-template-columns: minmax(5rem, max-content) minmax(0, 1fr); gap: var(--space-2); min-width: 0; }
  .given > div.long { grid-template-columns: minmax(0, 1fr); gap: 2px; }
  .given dt { color: var(--text-muted); }
  .given dd { margin: 0; min-width: 0; overflow-wrap: anywhere; }
  /* After the decision: one quiet line saying what happened. */
  .outcome {
    display: grid; grid-template-columns: 14px minmax(0, 1fr); gap: 6px; margin: 0;
    font-size: var(--step--1); color: var(--text-muted); overflow-wrap: anywhere;
  }
  .outcome .mark { display: grid; place-items: center; width: 14px; height: 14px; margin-top: 2px; color: var(--strand); }
  .outcome .mark :global(svg) { width: 14px; height: 14px; }
  .outcome.declined, .outcome.refused, .outcome.declined .mark, .outcome.refused .mark { color: var(--text-faint); }
  /* How it went, where it did not go through: after the sentence. */
  .state { white-space: nowrap; }
  .state::before { content: "· "; }
  .outcome .rung { width: 11px; height: 2px; border-radius: 1px; background: var(--dna-rung); animation: pend 0.8s ease-in-out infinite alternate; }

  /* The pages an answer read and changed: pills. */
  .sources { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
  .src {
    display: inline-flex; align-items: center; gap: 4px; max-width: 100%; height: var(--control-h-sm); padding: 0 9px 0 7px;
    border: 1px solid var(--border); border-radius: var(--radius-full); background: var(--bg-raised);
    color: var(--text-muted); text-decoration: none; transition: color var(--dur-1), border-color var(--dur-1);
  }
  .src > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .src:hover { color: var(--text); border-color: var(--border-strong); }
  .src:focus-visible { border-radius: var(--radius-full); }
  .src :global(svg) { width: 12px; height: 12px; flex: none; }

  .acts { display: flex; flex-wrap: wrap; gap: 2px; margin-left: calc(-1 * var(--space-2)); opacity: 0; transition: opacity var(--dur-2); }
  .turn:hover .acts, .acts:focus-within, .acts.latest, .acts.kept { opacity: 1; }
  @media (hover: none) { .acts { opacity: 1; } }
  .act {
    display: inline-flex; align-items: center; gap: 4px; min-height: var(--control-h-sm); padding: 0 var(--space-2); border: 0; border-radius: var(--radius-sm);
    background: none; color: var(--text-faint); font: inherit; font-size: var(--step--1); cursor: pointer; text-decoration: none;
  }
  .act:hover { color: var(--text); background: var(--bg-hover); }
  .act :global(svg) { width: 13px; height: 13px; }
  .act.wrong { color: var(--warn); }
  .wrong-form { display: flex; gap: var(--space-2); align-items: center; flex-wrap: wrap; }
  .wrong-form .input { flex: 1 1 12rem; min-width: 0; }
</style>
