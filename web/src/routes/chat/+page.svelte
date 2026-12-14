<script lang="ts">
  import { page } from '$app/state';
  import { goto } from '$app/navigation';
  import History from '@lucide/svelte/icons/history';
  import SquarePen from '@lucide/svelte/icons/square-pen';
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import { chat, doWaitingFromChat, standing, suggestions } from '$lib/chat.svelte';
  import ChatComposer from '$lib/ChatComposer.svelte';
  import ChatMemoryBar from '$lib/ChatMemoryBar.svelte';
  import KeeperBar from '$lib/KeeperBar.svelte';
  import ChatSubs from '$lib/ChatSubs.svelte';
  import ChatThread from '$lib/ChatThread.svelte';
  import EmptyState from '$lib/EmptyState.svelte';
  import Loading from '$lib/Loading.svelte';
  import MenuButton, { type MenuItem } from '$lib/Menu.svelte';
  import { session } from '$lib/session.svelte';
  import { shortcuts } from '$lib/shortcuts.svelte';
  import { dateTime } from '$lib/time';
  import { pageTitle } from '$lib/title';
  import { ApiError, type ChatConversation } from '$lib/types';

  // A person's chat (docs/adr/0050), full size: the same conversation as the
  // panel beside every page, on the page's own colour. A closed conversation
  // is read here too, at ?c=<id>.

  let closed = $state<ChatConversation | null>(null);
  let closedError = $state<string | null>(null);
  const viewing = $derived(page.url.searchParams.get('c'));
  const firstName = $derived((session.user?.name || '').split(' ')[0]);
  const ideas = $derived(suggestions({}));

  $effect(() => {
    // Here, the chat is the page: it is about nothing in particular.
    chat.setHere({});
    void chat.load();
  });

  // ⌘↵ does the change that waits, from anywhere in the open conversation;
  // not while a closed one is read, where no change of it can wait.
  $effect(() => {
    if (viewing) return;
    return shortcuts.register('mod+Enter', 'Do the change that waits', doWaitingFromChat, 'Chat');
  });

  $effect(() => {
    const id = viewing;
    closed = null;
    closedError = null;
    if (!id) return;
    api.chatConversation(id)
      .then(({ conversation }) => (closed = conversation))
      .catch((err) => (closedError = err instanceof ApiError && err.status === 404 ? 'That conversation is gone.' : String(err)));
  });

  let end = $state<HTMLElement | null>(null);
  $effect(() => {
    void chat.items.length;
    void chat.items[chat.items.length - 1]?.text;
    void chat.items[chat.items.length - 1]?.tools?.length;
    if (chat.streaming) end?.scrollIntoView({ block: 'end' });
  });

  // A suggestion is sent as it reads, and the message box takes the focus
  // its button had.
  // Earlier conversations, from the head of the page, so nothing stands
  // under the message box.
  const earlier = $derived<MenuItem[]>(
    (chat.state?.closed ?? []).map((c) => ({ label: c.title || 'Untitled', href: `/chat?c=${c.id}`, hint: dateTime(c.closed_at) })),
  );

  function suggest(idea: string) {
    chat.send(idea.replace(/…$/, ''));
    chat.focusTick++;
  }
</script>

<svelte:head><title>{pageTitle(closed ? closed.title || 'Conversation' : 'Chat')}</title></svelte:head>

<div class="chat-page" data-chat={viewing ? undefined : ''}>
  {#if viewing}
    <header class="head">
      <h1 class="page-title">{closed?.title || 'Conversation'}</h1>
      <button class="btn" type="button" onclick={() => goto('/chat')}>Back to the chat</button>
    </header>
    {#if closedError}
      <p class="notice notice-error" role="alert">{closedError}</p>
    {:else if closed}
      <p class="faint small">Closed {dateTime(closed.closed_at ?? closed.created_at)}. Only you can read it; it is deleted 90 days after it closed.</p>
      <ChatThread items={closed.items} readonly />
    {:else}
      <Loading />
    {/if}
  {:else if !chat.loaded}
    <Loading />
  {:else if chat.error}
    <p class="notice notice-error" role="alert">{chat.error}</p>
  {:else if chat.state}
    <header class="head">
      <h1 class="page-title">Chat</h1>
      <div class="head-acts">
        {#if earlier.length > 0}
          <MenuButton items={earlier} label="Earlier conversations" placement="bottom-end">
            {#snippet trigger()}<History /> Earlier ({earlier.length}){/snippet}
          </MenuButton>
        {/if}
        {#if chat.items.length > 0 || !chat.fresh}
          <button class="btn" type="button" onclick={() => chat.newConversation()}><SquarePen /> New conversation</button>
        {/if}
      </div>
    </header>

    {#if chat.conversations.length > 1 || (chat.conversations.length > 0 && chat.fresh)}
      <!-- The person's open conversations (docs/adr/0070): each answers on
           its own, and moving to another does not stop one. -->
      <nav class="convs" aria-label="Open conversations">
        {#if chat.fresh}
          <span class="conv current"><span class="conv-pick"><span class="conv-title">New conversation</span></span></span>
        {/if}
        {#each chat.conversations as c (c.id)}
          {@const st = standing(c)}
          {@const here = c.id === (chat.family?.id ?? chat.current)}
          <span class="conv" class:current={here}>
            <button class="conv-pick" type="button" aria-current={here ? 'true' : undefined} onclick={() => chat.choose(c.id)}
              title={st ? `${c.title || 'Untitled'}: ${st.word}` : c.title || 'Untitled'}>
              {#if st}<span class="dot {st.tone}" aria-hidden="true"></span>{/if}
              <span class="conv-title">{c.title || 'Untitled'}</span>
              {#if st}<span class="sr-only">, {st.word}</span>{/if}
            </button>
            {#if c.state !== 'working' && c.state !== 'waiting_sessions' && !c.subs?.some((s) => s.state === 'working' || s.state === 'waiting')}
              <button class="conv-close" type="button" aria-label="Close {c.title || 'Untitled'}" title="Close; it stays under Earlier"
                onclick={() => chat.close(c.id)}><X /></button>
            {/if}
          </span>
        {/each}
      </nav>
    {/if}

    {#if chat.state.memory}
      <ChatMemoryBar memory={chat.state.memory} part="status" />
      <ChatMemoryBar memory={chat.state.memory} part="note" />
    {/if}
    <KeeperBar />

    {#if chat.items.length === 0 && chat.state.refusal}
      <!-- Not set up for this person, or their month is spent: said as the
           page's own state, with nothing to type into. -->
      <EmptyState title={chat.state.refusal}
        hint="Once it can be used, you ask here about anything you can read in CoDNA, and every change waits for your yes." />
    {:else}
      {#if chat.items.length === 0}
        <div class="empty">
          <p class="hello">{firstName ? `Hi ${firstName}.` : 'Hi.'} Ask about anything in CoDNA.</p>
          <p class="faint">
            The chat looks things up in the pages you can read, and says where each answer came from. Before it changes
            anything, such as writing or sharing a page, it asks you first. On any page, Ask at the top right opens it beside
            the page, and it knows which page you mean.
          </p>
          <div class="ideas">
            {#each ideas as idea (idea)}
              <button class="idea" type="button" disabled={!chat.canSend} onclick={() => suggest(idea)}>{idea}</button>
            {/each}
          </div>
        </div>
      {:else}
        {#if chat.shown?.long}
          <p class="notice notice-warn small">This conversation is long, so the chat now sees only its latest part. Start a new conversation for a fresh one.</p>
        {/if}
        <ChatSubs />
        <ChatThread items={chat.items} streaming={chat.streaming} ondecide={(t, yes) => chat.decide(t, yes)} />
      {/if}

      {#if chat.notice}
        <p class="notice {chat.notice.kind === 'failed' ? 'notice-error' : 'notice-warn'} small" role="alert">{chat.notice.text}</p>
      {/if}

      <div class="composer-wrap"><ChatComposer variant="page" /></div>
    {/if}
  {/if}
  <div bind:this={end} aria-hidden="true"></div>
</div>

<style>
  .chat-page { display: flex; flex-direction: column; gap: var(--space-4); max-width: var(--measure); }
  .head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
  .head h1 { margin: 0; }
  .head-acts { display: flex; gap: var(--space-2); }
  .empty { padding: var(--space-5) 0 0; }
  .hello { margin: 0 0 var(--space-2); font-size: var(--step-2); font-weight: 600; }
  .empty .faint { margin: 0; max-width: 34rem; }
  .ideas { display: flex; flex-wrap: wrap; gap: 6px; margin-top: var(--space-4); }
  .idea {
    min-height: 30px; padding: 5px 12px; border: 1px solid var(--border); border-radius: var(--radius-full); background: var(--bg-raised);
    box-shadow: var(--shadow-xs); color: var(--text); font: inherit; font-size: var(--step--1); cursor: pointer;
    transition: background var(--dur-1), border-color var(--dur-1);
  }
  .idea:hover:not(:disabled) { background: color-mix(in srgb, var(--text) 5%, var(--bg-raised)); }
  .idea:focus-visible { border-radius: var(--radius-full); }
  .idea:disabled { opacity: 0.5; cursor: default; }
  /* The box stays in reach while the conversation scrolls under it; the
     page's colour behind it keeps what scrolls from showing through the line
     under the box. */
  /* The box is the last thing on the page, at the window's foot when the
     conversation is read to its end: no gap under it. */
  :global(main:has(> .chat-page)) { padding-bottom: 0; }
  .composer-wrap { position: sticky; bottom: 0; z-index: 1; padding: var(--space-2) 2px var(--space-3); margin: 0 -2px; background: var(--bg); }
  .notice { margin: 0; }
  .convs { display: flex; flex-wrap: wrap; gap: 6px; }
  .conv {
    display: inline-flex; align-items: center; max-width: 16rem; border: 1px solid var(--border); border-radius: var(--radius-full);
    background: var(--bg-raised); box-shadow: var(--shadow-xs);
  }
  .conv.current { border-color: var(--border-strong); background: color-mix(in srgb, var(--text) 6%, var(--bg-raised)); }
  .conv-pick {
    display: inline-flex; align-items: center; gap: 6px; min-width: 0; min-height: 30px; padding: 4px 6px 4px 12px; border: 0;
    background: none; color: var(--text); font: inherit; font-size: var(--step--1); cursor: pointer; border-radius: var(--radius-full);
  }
  .conv:not(:has(.conv-close)) .conv-pick { padding-right: 12px; }
  .conv-title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .conv-close {
    display: inline-grid; place-items: center; width: 24px; height: 24px; margin-right: 3px; border: 0; border-radius: var(--radius-full);
    background: none; color: var(--text-faint); cursor: pointer;
  }
  .conv-close:hover { background: color-mix(in srgb, var(--text) 8%, transparent); color: var(--text); }
  .conv-close :global(svg) { width: 13px; height: 13px; }
  .dot { flex: none; width: 7px; height: 7px; border-radius: 50%; background: var(--text-faint); }
  .dot.working { background: var(--strand); }
  .dot.waiting { background: var(--warn); }
  .dot.failed { background: var(--danger); }
  .dot.done { background: var(--text-muted); }
</style>
