<script lang="ts">
  import { tick, untrack } from 'svelte';
  import ArrowUp from '@lucide/svelte/icons/arrow-up';
  import AtSign from '@lucide/svelte/icons/at-sign';
  import CircleSlash from '@lucide/svelte/icons/circle-slash';
  import ClipboardPaste from '@lucide/svelte/icons/clipboard-paste';
  import FileText from '@lucide/svelte/icons/file-text';
  import FileUp from '@lucide/svelte/icons/file-up';
  import Folder from '@lucide/svelte/icons/folder';
  import Plus from '@lucide/svelte/icons/plus';
  import Quote from '@lucide/svelte/icons/quote';
  import Square from '@lucide/svelte/icons/square';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import Upload from '@lucide/svelte/icons/upload';
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import { budgetLeft, budgetShare, modelName } from '$lib/chat';
  import { chat, MAX_ATTACHMENTS } from '$lib/chat.svelte';
  import { commandQuery, commandsFor, type ChatCommand } from '$lib/chatCommands';
  import { dollars, spent } from '$lib/money';
  import { recent } from '$lib/recent.svelte';

  // Where the person writes to the chat: in the panel, on the Chat page, and
  // at the top of Home. One raised box: what the message will be about,
  // which the person can take off, and what it points to -- files filed into
  // Raw from here, pasted text, pages picked with @; the message; then a row
  // with what can be added, the model, and Send. Under it, that every change
  // waits for a yes, and what is left of the month.

  let {
    variant = 'page',
  }: {
    /** Beside the page, on the Chat page, or on Home: Home's box only starts
     *  a message, which the panel then carries. */
    variant?: 'panel' | 'page' | 'home';
  } = $props();

  let draft = $state('');
  let box = $state<HTMLTextAreaElement | null>(null);
  let fileInput = $state<HTMLInputElement | null>(null);
  let menuOpen = $state(false);
  let addEl = $state<HTMLElement | null>(null);
  let dragging = $state(false);

  const home = $derived(variant === 'home');
  const ctx = $derived(chat.context);
  const st = $derived(chat.state);
  const share = $derived(st ? budgetShare(st.budget) : 0);
  const full = $derived(chat.attachments.length >= MAX_ATTACHMENTS);
  // A change that waits closes the chat's own box until it is decided. Home's
  // stays open: what is written there goes to the panel, where the change is.
  const held = $derived(!home && chat.waiting.length > 0);
  // One line in the panel, where the box is a line tall until written in:
  // that @ adds a page is said where there is room, and by the + menu.
  const hint = $derived(variant === 'panel' ? '' : '. @ adds a page');
  const placeholder = $derived(
    held ? 'Decide on the change above first'
      : ctx.selection ? 'Ask about the selected text'
      : chat.attachments.length ? 'Ask about what you added'
      : ctx.document ? `Ask about this page, or anything${hint}`
      : home ? `Ask about your pages, or say what to write${hint}`
      : `Write a message${hint}`,
  );

  $effect(() => {
    // The chat asks for the focus as it opens. Home's box is not the chat's.
    if (!home && chat.focusTick && box) requestAnimationFrame(() => box?.focus());
  });

  // Words asked from elsewhere that could not go at once wait here to be sent.
  $effect(() => {
    const words = chat.offered;
    if (home || words === null) return;
    const had = untrack(() => draft);
    draft = had.trim() ? `${had.trimEnd()} ${words}` : words;
    chat.offered = null;
  });

  // Once the change that waited is decided the box opens again, and takes
  // the focus back if it was in the chat or nowhere.
  let wasHeld = false;
  $effect(() => {
    const now = held;
    if (wasHeld && !now) {
      void tick().then(() => {
        const zone = box?.closest('[data-chat]');
        const at = document.activeElement;
        if (zone && (at === null || at === document.body || zone.contains(at))) box?.focus({ preventScroll: true });
      });
    }
    wasHeld = now;
  });

  // The box grows with what is written, up to a height it then scrolls in.
  $effect(() => {
    void draft;
    if (!box) return;
    box.style.height = 'auto';
    box.style.height = `${box.scrollHeight}px`;
  });

  function send() {
    const text = draft.trim();
    if (!text) return;
    if (home) {
      // From Home: the panel opens beside it and carries the message.
      draft = '';
      mention = null;
      chat.show();
      chat.ask(text);
      return;
    }
    // A command (/spawn, /stop …) works even while an answer is written.
    if (chat.command(text)) {
      draft = '';
      mention = null;
      return;
    }
    if (!chat.canSend) return;
    draft = '';
    mention = null;
    chat.send(text);
  }

  /* --- / for a command (adr/0070) ------------------------------------ */

  const commands = $derived.by(() => {
    if (home) return [];
    const q = commandQuery(draft);
    if (q === null) return [];
    const top = chat.family;
    return commandsFor(q, {
      inConversation: !!top,
      hasSubs: !!top?.subs?.length,
      working: chat.streaming || top?.state === 'working' || !!top?.subs?.some((x) => x.state === 'working'),
    });
  });
  let cmdActive = $state(0);
  $effect(() => {
    void commands.length;
    cmdActive = 0;
  });

  function pickCommand(c: ChatCommand) {
    draft = `/${c.name}${c.args ? ' ' : ''}`;
    if (!c.args) {
      send();
      return;
    }
    requestAnimationFrame(() => {
      box?.focus();
      box?.setSelectionRange(draft.length, draft.length);
    });
  }

  /** Puts a beginning in the box and the cursor after it: Home's starters. */
  export function begin(text: string) {
    draft = text;
    mention = null;
    void tick().then(() => {
      box?.focus();
      box?.setSelectionRange(text.length, text.length);
    });
  }

  /* --- adding files ------------------------------------------------- */

  function pickFiles(list: FileList | null) {
    if (!list || list.length === 0) return;
    void chat.attachFiles(Array.from(list));
    if (fileInput) fileInput.value = '';
    box?.focus();
  }

  function onDrop(e: DragEvent) {
    e.preventDefault();
    e.stopPropagation();
    dragging = false;
    pickFiles(e.dataTransfer?.files ?? null);
  }

  /* --- pasting text as source -------------------------------------- */

  let pasteDialog = $state<HTMLDialogElement | null>(null);
  let paste = $state({ title: '', source: '', text: '', busy: false, error: '' });

  function openPaste() {
    menuOpen = false;
    paste = { title: '', source: '', text: '', busy: false, error: '' };
    pasteDialog?.showModal();
  }

  async function submitPaste(e: SubmitEvent) {
    e.preventDefault();
    if (!paste.title.trim() || !paste.text.trim()) {
      paste.error = 'Give it a title and the text.';
      return;
    }
    paste.busy = true;
    paste.error = '';
    try {
      await chat.attachText(paste.title.trim(), paste.text, paste.source.trim());
      pasteDialog?.close();
      box?.focus();
    } catch (err) {
      paste.error = err instanceof Error ? err.message : String(err);
    } finally {
      paste.busy = false;
    }
  }

  /* --- @ for a page --------------------------------------------------- */

  type Pick = { id: string; title: string; address: string };
  let mention = $state<{ start: number; query: string } | null>(null);
  let picks = $state<Pick[]>([]);
  let active = $state(0);
  let asked = 0;

  /** "@leave" just before the caret, typed at the start or after a space. */
  function readMention() {
    if (!box) return;
    const caret = box.selectionStart ?? draft.length;
    const m = /(^|\s)@([^\s@]{0,40})$/.exec(draft.slice(0, caret));
    if (!m) {
      mention = null;
      return;
    }
    mention = { start: caret - m[2].length - 1, query: m[2] };
  }

  $effect(() => {
    const m = mention;
    if (!m) {
      picks = [];
      return;
    }
    const mine = ++asked;
    if (!m.query) {
      picks = recent.items.slice(0, 6).map((d) => ({ id: d.id, title: d.title, address: d.address }));
      active = 0;
      return;
    }
    const t = setTimeout(async () => {
      try {
        const res = await api.search({ q: m.query, per_page: 6 });
        if (mine !== asked) return;
        picks = res.hits.map((h) => ({ id: h.id, title: h.title, address: h.address }));
        active = 0;
      } catch {
        if (mine === asked) picks = [];
      }
    }, 150);
    return () => clearTimeout(t);
  });

  function choose(p: Pick) {
    const m = mention;
    if (!m || !box) return;
    // The page's title takes the place of what was typed, so the sentence
    // still reads; the page itself goes with the message.
    const caret = box.selectionStart ?? draft.length;
    const after = draft.slice(caret);
    const insert = p.title + (after.startsWith(' ') ? '' : ' ');
    draft = draft.slice(0, m.start) + insert + after;
    mention = null;
    chat.attachPage(p);
    const at = m.start + insert.length;
    requestAnimationFrame(() => {
      box?.focus();
      box?.setSelectionRange(at, at);
    });
  }

  function addPage() {
    menuOpen = false;
    if (!box) return;
    const caret = box.selectionStart ?? draft.length;
    const before = draft.slice(0, caret);
    const lead = before === '' || /\s$/.test(before) ? '' : ' ';
    draft = before + lead + '@' + draft.slice(caret);
    const at = caret + lead.length + 1;
    requestAnimationFrame(() => {
      box?.focus();
      box?.setSelectionRange(at, at);
      readMention();
    });
  }

  function onKey(e: KeyboardEvent) {
    if (commands.length) {
      if (e.key === 'ArrowDown') { cmdActive = (cmdActive + 1) % commands.length; e.preventDefault(); return; }
      if (e.key === 'ArrowUp') { cmdActive = (cmdActive - 1 + commands.length) % commands.length; e.preventDefault(); return; }
      if ((e.key === 'Enter' && !e.shiftKey) || e.key === 'Tab') { pickCommand(commands[cmdActive]); e.preventDefault(); return; }
      if (e.key === 'Escape') { draft = ''; e.stopPropagation(); return; }
    }
    if (mention && picks.length) {
      if (e.key === 'ArrowDown') { active = (active + 1) % picks.length; e.preventDefault(); return; }
      if (e.key === 'ArrowUp') { active = (active - 1 + picks.length) % picks.length; e.preventDefault(); return; }
      if (e.key === 'Enter' || e.key === 'Tab') { choose(picks[active]); e.preventDefault(); return; }
    }
    if (mention && e.key === 'Escape') { mention = null; e.stopPropagation(); return; }
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      send();
    }
  }

  const cut = (s: string, n: number) => (s.length > n ? s.slice(0, n).trimEnd() + '…' : s);
</script>

<svelte:window onclick={(e) => { if (menuOpen && addEl && !addEl.contains(e.target as Node)) menuOpen = false; }} />

{#if st?.refusal && !home}
  <!-- The chat cannot be used now: said as it is, in place of a box that
       would take a message and refuse it. -->
  <p class="off"><CircleSlash /> <span>{st.refusal}</span></p>
{:else}
  <!-- svelte-ignore a11y_no_static_element_interactions (dropping files is also offered by the + menu) -->
  <div class="composer {variant}" class:dragging
    ondragover={(e) => { if (e.dataTransfer?.types.includes('Files')) { e.preventDefault(); dragging = true; } }}
    ondragleave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) dragging = false; }}
    ondrop={onDrop}>
    {#if dragging}<div class="drop small">Drop to add to Raw, as source material</div>{/if}
    {#if ctx.document || ctx.folder || ctx.selection || chat.attachments.length}
      <div class="chips">
        {#if ctx.document}
          <span class="chip" title={ctx.document.address}>
            <FileText /><span class="name">{ctx.document.title || ctx.document.address}</span>
            <button type="button" class="x" aria-label="Don't send this page with the message" onclick={() => (chat.detached = true)}><X /></button>
          </span>
        {:else if ctx.folder}
          <span class="chip">
            <Folder /><span class="name">{ctx.folder}</span>
            <button type="button" class="x" aria-label="Don't send this folder with the message" onclick={() => (chat.detached = true)}><X /></button>
          </span>
        {/if}
        {#if ctx.selection}
          <span class="chip sel" title={ctx.selection}>
            <Quote /><span class="name">{cut(ctx.selection, 48)}</span>
            <button type="button" class="x" aria-label="Don't send the selected text" onclick={() => chat.clearSelection()}><X /></button>
          </span>
        {/if}
        {#each chat.attachments as a (a.key)}
          <span class="chip {a.status}" class:warned={!!a.warning} title={a.status === 'failed' ? a.error : a.warning ?? a.address ?? a.title}>
            {#if a.status === 'failed' || a.warning}<TriangleAlert />
            {:else if a.added}<Upload />
            {:else}<AtSign />{/if}
            <span class="name">{a.title}</span>
            {#if a.status === 'uploading'}<span class="state">{Math.round((a.progress ?? 0) * 100)}%</span>
            {:else if a.status === 'transcribing'}<span class="state">transcribing</span>
            {:else if a.status === 'failed'}<span class="state">not filed</span>
            {:else if a.warning}<span class="state">cut short</span>{/if}
            <button type="button" class="x" aria-label="Take {a.title} off the message" onclick={() => chat.removeAttachment(a.key)}><X /></button>
          </span>
        {/each}
      </div>
    {/if}
    <div class="write">
      {#if commands.length}
        <ul class="picks" role="listbox" aria-label="Commands">
          {#each commands as c, i (c.name)}
            <li role="option" aria-selected={i === cmdActive} class:on={i === cmdActive}
              onmousedown={(e) => { e.preventDefault(); pickCommand(c); }}>
              <span class="pt">/{c.name}{#if c.args}<span class="faint args">{c.args}</span>{/if}</span><span class="pa faint">{c.what}</span>
            </li>
          {/each}
        </ul>
      {/if}
      {#if mention && picks.length}
        <ul class="picks" role="listbox" aria-label="Pages">
          {#each picks as p, i (p.id)}
            <li role="option" aria-selected={i === active} class:on={i === active}
              onmousedown={(e) => { e.preventDefault(); choose(p); }}>
              <span class="pt">{p.title}</span><span class="pa faint">{p.address}</span>
            </li>
          {/each}
        </ul>
      {/if}
      <textarea
        bind:this={box}
        rows={variant === 'panel' ? 1 : 2}
        maxlength="20000"
        {placeholder}
        aria-label="Message"
        bind:value={draft}
        oninput={readMention}
        onclick={readMention}
        onkeyup={(e) => { if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') readMention(); }}
        onkeydown={onKey}
        onblur={() => setTimeout(() => (mention = null), 150)}
        disabled={held}
      ></textarea>
    </div>
    <div class="row">
      <!-- svelte-ignore a11y_no_static_element_interactions (Escape closes the menu, not the panel) -->
      <span class="add" bind:this={addEl} onkeydown={(e) => { if (e.key === 'Escape' && menuOpen) { menuOpen = false; e.stopPropagation(); } }}>
        <button class="icon-btn" type="button" aria-label="Add to the message" aria-expanded={menuOpen} title="Add files, text or a page"
          disabled={full} onclick={() => (menuOpen = !menuOpen)}><Plus /></button>
        {#if menuOpen}
          <div class="menu" role="menu" tabindex="-1">
            <button type="button" role="menuitem" onclick={() => { menuOpen = false; fileInput?.click(); }}><FileUp /> Upload to Raw</button>
            <button type="button" role="menuitem" onclick={openPaste}><ClipboardPaste /> Paste as source</button>
            <button type="button" role="menuitem" onclick={addPage}><AtSign /> Add a page</button>
          </div>
        {/if}
        <input bind:this={fileInput} type="file" multiple hidden onchange={(e) => pickFiles(e.currentTarget.files)} />
      </span>
      {#if st && st.models.length > 1}
        <label class="model">
          <span class="sr-only">Model</span>
          <select class="pick" bind:value={chat.model} disabled={chat.streaming}
            onchange={() => api.chatChooseModel(chat.model).catch(() => {})}>
            {#each st.models as m (m)}<option value={m}>{modelName(m)}</option>{/each}
          </select>
        </label>
      {:else if st?.models.length === 1}
        <span class="pick only" title="The model that answers">{modelName(st.models[0])}</span>
      {/if}
      <span class="grow"></span>
      {#if chat.streaming && !home}
        <button class="send" type="button" onclick={() => chat.stop()} aria-label="Stop" title="Stop"><Square /></button>
      {:else}
        <button class="send" type="button" onclick={send} disabled={!draft.trim() || (!home && !chat.canSend)} aria-label="Send"><ArrowUp /></button>
      {/if}
    </div>
  </div>
  {#if !home}
    <p class="under">
      <span>Every change waits for your yes</span>
      {#if st && st.budget.cents > 0}
        <span class="budget" class:warn={share >= 0.8}
          title={`Your chat budget this month, ${st.budget.own ? 'your own' : st.budget.group ? `the ${st.budget.group} group's` : "everyone's"}: ${spent(st.budget.spent_micros)} of ${dollars(st.budget.cents)} spent`}>
          {dollars(budgetLeft(st.budget))} left this month{share >= 0.8 ? ', nearly spent' : ''}
        </span>
      {/if}
    </p>
  {/if}
{/if}

<!-- Home has two boxes while the panel is open beside it: each dialog's ids are its own. -->
<dialog class="paste" bind:this={pasteDialog} aria-labelledby="paste-title-{variant}" onclick={(e) => { if (e.target === pasteDialog) pasteDialog?.close(); }}>
  <form method="dialog" onsubmit={submitPaste}>
    <h2 id="paste-title-{variant}">Paste as source</h2>
    <p class="faint small">It is filed into Raw as it is, private to you until you share it, and goes with your next message.</p>
    <label class="label" for="paste-t-{variant}">Title</label>
    <input id="paste-t-{variant}" class="input" bind:value={paste.title} placeholder="Email from the auditors" autocomplete="off" />
    <label class="label" for="paste-s-{variant}">Where it came from <span class="faint">(optional)</span></label>
    <input id="paste-s-{variant}" class="input" bind:value={paste.source} placeholder="A link, or who sent it" autocomplete="off" />
    <label class="label" for="paste-x-{variant}">Text</label>
    <textarea id="paste-x-{variant}" class="input" rows="8" bind:value={paste.text}></textarea>
    {#if paste.error}<p class="notice notice-error small" role="alert">{paste.error}</p>{/if}
    <div class="actions">
      <button class="btn" type="button" onclick={() => pasteDialog?.close()}>Cancel</button>
      <button class="btn btn-primary" type="submit" disabled={paste.busy}>Add to Raw</button>
    </div>
  </form>
</dialog>

<style>
  /* The message box: raised, with a shadow in place of an edge, and a
     stronger ring while the person is in it. */
  .composer {
    position: relative; display: flex; flex-direction: column; gap: 6px;
    padding: 10px 10px 8px; border-radius: var(--radius-xl); background: var(--bg-raised); box-shadow: var(--shadow-sm);
    transition: box-shadow var(--dur-2);
  }
  .composer:focus-within { box-shadow: 0 0 0 1px var(--border-strong), var(--shadow-sm); }
  .composer.dragging { box-shadow: 0 0 0 1px var(--border-strong), var(--shadow-sm); outline: 2px dashed var(--border-strong); outline-offset: 2px; }
  /* Larger where the box is what the page is for. */
  .composer.page, .composer.home { padding: 14px 14px 10px; border-radius: var(--radius-2xl); box-shadow: var(--shadow-md); }
  .composer.page:focus-within, .composer.home:focus-within { box-shadow: 0 0 0 1px var(--border-strong), var(--shadow-md); }
  .drop { color: var(--text-muted); padding: 2px 4px; }
  .composer textarea {
    display: block; width: 100%; min-height: 24px; max-height: 160px; padding: 2px 4px; border: 0; resize: none;
    background: transparent; line-height: var(--leading-page); overflow-y: auto;
  }
  .composer.page textarea, .composer.home textarea { min-height: 56px; max-height: 240px; font-size: var(--step-1); }
  .composer textarea::placeholder { color: var(--text-faint); }
  .composer textarea:focus { outline: none; }
  .composer textarea:disabled { cursor: not-allowed; }
  .write { position: relative; }
  .chips { display: flex; flex-wrap: wrap; gap: 4px; }
  .chip {
    display: inline-flex; align-items: center; gap: 4px; max-width: 100%; min-height: var(--control-h-sm);
    padding: 0 2px 0 8px; border-radius: var(--radius-sm); background: var(--bg-code); font-size: var(--step--1); color: var(--text-muted);
  }
  .chip .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; max-width: 16rem; }
  .chip.sel .name { font-style: italic; }
  .chip .state { color: var(--text-faint); font-variant-numeric: tabular-nums; }
  .chip.failed, .chip.warned { color: var(--warn); }
  .chip :global(svg) { width: 12px; height: 12px; flex: none; }
  .chip .x { display: inline-grid; place-items: center; width: 20px; height: 20px; padding: 0; border: 0; background: none; color: var(--text-faint); cursor: pointer; border-radius: 4px; }
  .chip .x:hover { color: var(--text); background: var(--bg-hover); }
  .row { display: flex; align-items: center; gap: 6px; min-width: 0; }
  .grow { flex: 1; }
  .add { position: relative; display: inline-flex; flex: none; }
  .add .icon-btn { width: 28px; height: 28px; }
  .menu {
    position: absolute; bottom: calc(100% + 6px); left: 0; z-index: 10; min-width: 12rem;
    display: flex; flex-direction: column; padding: 4px;
    background: var(--bg-raised); border-radius: var(--radius-lg); box-shadow: var(--shadow-md);
  }
  .menu button {
    display: flex; align-items: center; gap: 8px; min-height: var(--control-h); padding: 4px 10px; border: 0; border-radius: var(--radius);
    background: none; color: var(--text); font: inherit; font-size: var(--step-0); text-align: left; cursor: pointer;
  }
  .menu button:hover, .menu button:focus-visible { background: var(--bg-hover); }
  .menu :global(svg) { width: 16px; height: 16px; color: var(--text-muted); }
  .picks {
    position: absolute; bottom: calc(100% + 4px); left: 0; right: 0; z-index: 10; margin: 0; padding: 4px; list-style: none;
    background: var(--bg-raised); border-radius: var(--radius-lg); box-shadow: var(--shadow-md);
    max-height: 16rem; overflow-y: auto;
  }
  .picks li { display: flex; flex-direction: column; padding: 4px 8px; border-radius: var(--radius); cursor: pointer; }
  .picks li.on, .picks li:hover { background: var(--bg-hover); }
  .pt { font-size: var(--step-0); }
  .pa { font-size: var(--step--1); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  /* The model: a pill. A select where there is a choice, its name where
     there is one model. */
  .model { min-width: 0; display: inline-flex; }
  .pick {
    appearance: none; min-width: 0; max-width: 100%; height: 28px; padding: 0 26px 0 10px;
    border: 1px solid var(--border); border-radius: var(--radius-full);
    background: var(--bg-raised) url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='%23848378' stroke-width='2.5' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='m6 9 6 6 6-6'/%3E%3C/svg%3E") right 9px center / 12px no-repeat;
    color: var(--text-muted); font: inherit; font-size: var(--step--2); font-weight: 500; cursor: pointer; text-overflow: ellipsis;
  }
  .pick:hover:not(:disabled) { color: var(--text); border-color: var(--border-strong); }
  .pick:focus-visible { border-radius: var(--radius-full); }
  .pick:disabled { opacity: 0.6; cursor: default; }
  .pick.only { display: inline-flex; align-items: center; padding: 0 10px; background-image: none; cursor: default; overflow: hidden; white-space: nowrap; }
  @media (forced-colors: active) { select.pick { appearance: auto; background-image: none; padding-right: 10px; } }
  /* Send: round, in ink, dimmed while there is nothing to send. */
  .send {
    display: grid; place-items: center; flex: none; width: 32px; height: 32px; padding: 0; border: 0; border-radius: 50%;
    background: var(--accent); color: var(--on-accent); cursor: pointer; transition: opacity var(--dur-1), background var(--dur-1), scale var(--dur-1);
  }
  .send:hover:not(:disabled) { background: var(--accent-hover); }
  .send:active:not(:disabled) { scale: 0.94; }
  .send:disabled { opacity: 0.35; cursor: default; }
  .send:focus-visible { border-radius: 50%; }
  .send :global(svg) { width: 16px; height: 16px; }
  .send[aria-label="Stop"] :global(svg) { width: 12px; height: 12px; fill: currentColor; }
  /* Under the box: what holds for every message, and what is left. */
  .under {
    display: flex; flex-wrap: wrap; justify-content: space-between; gap: 2px var(--space-3); margin: 0; padding: 8px 6px 0;
    font-size: var(--step--2); color: var(--text-faint);
  }
  .budget { font-variant-numeric: tabular-nums; }
  .budget.warn { color: var(--warn); }
  /* No chat for now: one calm line where the box would be. */
  .off {
    display: flex; align-items: flex-start; gap: var(--space-2); margin: 0; padding: var(--space-3);
    border-radius: var(--radius-xl); background: var(--bg-active); color: var(--text-muted); font-size: var(--step-0);
  }
  .off :global(svg) { width: 16px; height: 16px; margin-top: 2px; flex: none; color: var(--text-faint); }
  .paste { width: min(32rem, calc(100vw - 32px)); }
  .paste form { display: flex; flex-direction: column; gap: var(--space-2); padding: var(--space-5); }
  .paste h2 { margin: 0; font-size: var(--step-1); }
  .paste p { margin: 0; }
  .paste .label { font-size: var(--step--1); color: var(--text-muted); }
  .paste textarea { resize: vertical; line-height: var(--leading-page); }
  .paste .actions { display: flex; justify-content: flex-end; gap: var(--space-2); margin-top: var(--space-2); }
  .args { margin-left: 0.5ch; }
</style>
