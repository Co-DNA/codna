<script lang="ts">
  import CircleSlash from '@lucide/svelte/icons/circle-slash';
  import Maximize2 from '@lucide/svelte/icons/maximize-2';
  import MessagesSquare from '@lucide/svelte/icons/messages-square';
  import SquarePen from '@lucide/svelte/icons/square-pen';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import X from '@lucide/svelte/icons/x';
  import { goto } from '$app/navigation';
  import { chat, doWaitingFromChat, standing, suggestions } from '$lib/chat.svelte';
  import MenuButton, { type MenuItem } from '$lib/Menu.svelte';
  import ChatComposer from '$lib/ChatComposer.svelte';
  import ChatSubs from '$lib/ChatSubs.svelte';
  import ChatThread from '$lib/ChatThread.svelte';
  import { keyLabel, shortcuts } from '$lib/shortcuts.svelte';

  // The chat beside the page (docs/adr/0050): the same conversation as the
  // Chat page, knowing which page the person is on, so "summarise this"
  // means it. ⌘J opens and closes it. It sits on the sunken colour, as the
  // sidebar does: the page between them is what is being read.

  let { onclose }: { onclose?: () => void } = $props();

  let scroller = $state<HTMLElement | null>(null);
  // Files dragged over the panel go to Raw, as from the + menu.
  let dropping = $state(false);
  const items = $derived(chat.items);
  const refusal = $derived(chat.state?.refusal ?? '');
  // Not the question just asked.
  const asked = $derived(new Set(items.filter((i) => i.role === 'user').map((i) => i.text)));
  const ideas = $derived(suggestions(chat.context).filter((s) => !asked.has(s.replace(/…$/, ''))));
  const here = $derived(chat.context);
  // The person's open conversations (docs/adr/0070), to move between.
  const others = $derived<MenuItem[]>(
    chat.conversations.map((c) => ({
      label: (c.id === (chat.family?.id ?? chat.current) ? '✓ ' : '') + (c.title || 'Untitled'),
      hint: [standing(c)?.word, c.subs?.length ? `${c.subs.length} sub-session${c.subs.length > 1 ? 's' : ''}` : ''].filter(Boolean).join(' · ') || undefined,
      onselect: () => chat.choose(c.id),
    })),
  );
  // A sub-session that waits on the person counts too, wherever it is.
  const answering = $derived(
    chat.conversations.filter((c) => c.id !== (chat.family?.id ?? chat.current) && (c.state === 'working' || c.state === 'waiting' || c.state === 'waiting_sessions' || c.unseen)).length +
      chat.conversations.flatMap((c) => c.subs ?? []).filter((s) => s.id !== chat.current && s.state === 'waiting').length,
  );

  $effect(() => {
    if (!chat.loaded) void chat.load();
  });

  // ⌘↵ does the change that waits, from anywhere in the panel; listed in the
  // shortcuts sheet under Chat while the panel is open.
  $effect(() => shortcuts.register('mod+Enter', 'Do the change that waits', doWaitingFromChat, 'Chat'));

  // Follow the answer as it is written, and show the end when it opens.
  $effect(() => {
    void items.length;
    void items[items.length - 1]?.text;
    void items[items.length - 1]?.tools?.length;
    void chat.waiting.length;
    void chat.streaming;
    if (scroller) requestAnimationFrame(() => scroller && (scroller.scrollTop = scroller.scrollHeight));
  });

  function close() {
    chat.hide();
    onclose?.();
  }

  // A suggestion is sent as it reads, and the message box takes the focus
  // its button had.
  function suggest(idea: string) {
    chat.send(idea.replace(/…$/, ''));
    chat.focusTick++;
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions (Escape closes it from anywhere inside) -->
<section class="panel" class:dropping aria-label="Chat" data-chat onkeydown={(e) => { if (e.key === 'Escape') close(); }}
  ondragover={(e) => { if (e.dataTransfer?.types.includes('Files') && !refusal) { e.preventDefault(); dropping = true; } }}
  ondragleave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) dropping = false; }}
  ondrop={(e) => { e.preventDefault(); dropping = false; const f = e.dataTransfer?.files; if (f?.length) void chat.attachFiles(Array.from(f)); }}>
  {#if dropping}<div class="dropzone">Drop to add to Raw, as source material for your next message</div>{/if}
  <header>
    <!-- Which conversation, once there are several (docs/adr/0070). -->
    <span class="title"><Sparkles /> <span class="name">{chat.conversations.length > 1 || chat.fresh ? (chat.fresh ? 'New conversation' : chat.shown?.title || 'Chat') : 'Chat'}</span></span>
    <span class="tools">
      {#if others.length > 1 || (others.length > 0 && chat.fresh)}
        <MenuButton items={others} label="Open conversations" placement="bottom-end">
          {#snippet trigger()}<MessagesSquare />{#if answering > 0}<span class="badge" aria-label="{answering} need a look or are answering">{answering}</span>{/if}{/snippet}
        </MenuButton>
      {/if}
      {#if items.length > 0 || !chat.fresh}
        <button class="icon-btn" type="button" title="New conversation" aria-label="New conversation" onclick={() => chat.newConversation()}><SquarePen /></button>
      {/if}
      <button class="icon-btn" type="button" title="Open the full chat" aria-label="Open the full chat" onclick={() => { chat.hide(); void goto('/chat'); }}><Maximize2 /></button>
      <button class="icon-btn" type="button" title="Close ({keyLabel('mod')}J)" aria-label="Close the chat" onclick={close}><X /></button>
    </span>
  </header>

  <div class="body" bind:this={scroller}>
    {#if chat.error}
      <p class="notice notice-error small" role="alert">{chat.error}</p>
    {:else if !chat.loaded}
      <p class="faint small">Loading…</p>
    {:else if items.length === 0 && refusal}
      <!-- The chat is not set up for this person, or their month is spent:
           the panel says so in its own place, and offers nothing to press. -->
      <div class="unset">
        <CircleSlash />
        <p class="why">{refusal}</p>
        <p class="faint small">Once it can be used, you ask here about anything you can read, and every change waits for your yes.</p>
      </div>
    {:else if items.length === 0}
      <div class="empty">
        <p class="hello">
          {#if here.selection}Ask about the text you selected, or anything else you can read.
          {:else if here.document}Ask about <strong>{here.document.title || here.document.address}</strong>, or anything else you can read.
          {:else if here.folder}Ask about <strong>{here.folder}</strong>, or anything else you can read.
          {:else}Ask about anything you can read in CoDNA.{/if}
        </p>
        <div class="ideas">
          {#each ideas as idea (idea)}
            <button class="idea" type="button" disabled={!chat.canSend} onclick={() => suggest(idea)}>{idea}</button>
          {/each}
        </div>
      </div>
    {:else}
      {#if chat.shown?.long}
        <p class="notice notice-warn small">This conversation is long, so the chat sees only its latest part. Start a new conversation for a fresh one.</p>
      {/if}
      <ChatSubs compact />
      <ChatThread {items} streaming={chat.streaming} compact ondecide={(t, yes) => chat.decide(t, yes)} />
      {#if chat.notice}
        <p class="notice {chat.notice.kind === 'failed' ? 'notice-error' : 'notice-warn'} small" role="alert">{chat.notice.text}</p>
      {/if}
      {#if !chat.streaming && chat.waiting.length === 0 && !refusal && chat.context.document}
        <div class="ideas after">
          {#each ideas.slice(0, 2) as idea (idea)}
            <button class="idea" type="button" disabled={!chat.canSend} onclick={() => suggest(idea)}>{idea}</button>
          {/each}
        </div>
      {/if}
    {/if}
  </div>

  {#if !(chat.loaded && items.length === 0 && refusal)}
    <div class="foot"><ChatComposer variant="panel" /></div>
  {/if}
</section>

<style>
  .panel { position: relative; display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--bg-sunken); }
  .dropzone {
    position: absolute; inset: var(--space-2); z-index: 5; display: grid; place-items: center; padding: var(--space-4);
    border: 2px dashed var(--border-strong); border-radius: var(--radius-xl); background: color-mix(in srgb, var(--bg-sunken) 88%, transparent);
    color: var(--text-muted); text-align: center; pointer-events: none;
  }
  header {
    display: flex; align-items: center; justify-content: space-between; gap: var(--space-2);
    height: var(--topbar-h); padding: 0 var(--space-2) 0 var(--space-4); flex: none;
  }
  .title { display: inline-flex; align-items: center; gap: 8px; font-weight: 600; font-size: var(--step-0); }
  .title { min-width: 0; }
  .title :global(svg) { flex: none; width: 16px; height: 16px; color: var(--strand); }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .tools { display: inline-flex; align-items: center; gap: 2px; }
  .badge {
    margin-left: 4px; min-width: 16px; padding: 0 4px; border-radius: var(--radius-full); background: var(--strand); color: var(--bg);
    font-size: 11px; line-height: 16px; text-align: center;
  }
  .body { flex: 1; min-height: 0; overflow-y: auto; padding: var(--space-2) var(--space-4) var(--space-4); display: flex; flex-direction: column; gap: var(--space-4); }
  /* Empty: one sentence and the suggestions, at the foot, beside the box
     they lead to. */
  .empty { margin-top: auto; display: flex; flex-direction: column; align-items: flex-start; gap: var(--space-3); }
  .hello { margin: 0; color: var(--text-muted); }
  .hello strong { color: var(--text); font-weight: 600; }
  .ideas { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; }
  .ideas.after { flex-direction: row; flex-wrap: wrap; }
  .idea {
    min-height: 30px; padding: 5px 12px; border: 1px solid var(--border); border-radius: var(--radius-full); background: var(--bg-raised);
    box-shadow: var(--shadow-xs); color: var(--text); font: inherit; font-size: var(--step--1); cursor: pointer; text-align: left;
    transition: background var(--dur-1), border-color var(--dur-1);
  }
  .idea:hover:not(:disabled) { background: color-mix(in srgb, var(--text) 5%, var(--bg-raised)); }
  .idea:focus-visible { border-radius: var(--radius-full); }
  .idea:disabled { opacity: 0.5; cursor: default; }
  /* Not set up: said in the middle of the panel, on purpose. */
  .unset { margin: auto 0; display: flex; flex-direction: column; align-items: center; gap: var(--space-2); padding: var(--space-5) var(--space-3); text-align: center; }
  .unset > :global(svg) { width: 24px; height: 24px; margin-bottom: var(--space-2); color: var(--text-faint); }
  .unset p { margin: 0; max-width: 28ch; }
  .why { font-weight: 600; }
  .foot { flex: none; padding: 0 var(--space-3) 10px; }
  .notice { margin: 0; }
</style>
