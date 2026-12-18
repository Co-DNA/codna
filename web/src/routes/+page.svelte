<script lang="ts">
  import { untrack } from 'svelte';
  import { pageTitle } from '$lib/title';
  import BotMessageSquare from '@lucide/svelte/icons/bot-message-square';
  import Check from '@lucide/svelte/icons/check';
  import Columns2 from '@lucide/svelte/icons/columns-2';
  import InboxIcon from '@lucide/svelte/icons/inbox';
  import ListChecks from '@lucide/svelte/icons/list-checks';
  import PenLine from '@lucide/svelte/icons/pen-line';
  import Search from '@lucide/svelte/icons/search';
  import Video from '@lucide/svelte/icons/video';
  import X from '@lucide/svelte/icons/x';
  import ChatComposer from '$lib/ChatComposer.svelte';
  import DocList from '$lib/DocList.svelte';
  import Loading from '$lib/Loading.svelte';
  import Menu, { type MenuItem } from '$lib/Menu.svelte';
  import { docHref } from '$lib/address';
  import { api } from '$lib/api';
  import { chat } from '$lib/chat.svelte';
  import { inbox } from '$lib/inbox.svelte';
  import { instance } from '$lib/instance.svelte';
  import { listKeys } from '$lib/listKeys';
  import { live } from '$lib/live';
  import { recent } from '$lib/recent.svelte';
  import { session } from '$lib/session.svelte';
  import { crumbsOf } from '$lib/spaces';
  import { relativeTime } from '$lib/time';
  import type { Doc, RecentGrant, TeamsOnTheWay, TeamsProgress } from '$lib/types';
  import { viewAs } from '$lib/viewAs.svelte';

  // Home answers "what is new for me, and where was I?": what needs an answer,
  // what was shared with this person, what they were reading and writing,
  // and what changed. For someone new it starts with how to begin. Where
  // this person can use the chat (docs/adr/0050), it starts with the chat:
  // a greeting and the message box, above everything else.

  let updated = $state<Doc[]>([]);
  let shared = $state<RecentGrant[]>([]);
  let drafts = $state<Doc[]>([]);
  let ingested = $state<number | null>(null);
  /** When this person's agent last called a tool; undefined until asked. */
  let agentAt = $state<string | null | undefined>(undefined);
  let error = $state<string | null>(null);
  let loading = $state(true);

  const me = $derived(session.user?.id ?? '');

  /* --- Starting with the chat -------------------------------------------- */

  // Only where the chat is set up for this person and they could send now;
  // never while viewing as an agent, which is read only. Where it is not,
  // Home is as it was, and nothing here points at a chat they cannot use.
  const canChat = $derived(!viewAs.agent && chat.usable);
  // Whether they can is asked before Home is drawn, so the page does not
  // jump when the answer comes; not for long, in case it never does.
  let waited = $state(false);
  $effect(() => {
    if (!viewAs.agent) untrack(() => void chat.load());
    const t = setTimeout(() => (waited = true), 1500);
    return () => clearTimeout(t);
  });
  const settled = $derived(Boolean(viewAs.agent) || chat.loaded || waited);

  const firstName = $derived((session.user?.name ?? '').trim().split(/\s+/)[0]);
  let box = $state<ReturnType<typeof ChatComposer>>();
  // Each puts a beginning in the box and the cursor after it.
  const starters = [
    { label: 'Find a page', icon: Search, begin: 'Find the page about ' },
    { label: 'Summarise', icon: ListChecks, begin: 'Summarise what changed in the wiki this week' },
    { label: 'Draft', icon: PenLine, begin: 'Draft a page about ' },
    { label: 'Compare', icon: Columns2, begin: 'Compare ' },
  ];
  // The agents this person may ask through the chat (docs/adr/0051), as
  // the chat's state lists them: the last way to begin. Naming an agent is
  // how the chat is told to ask it, so the beginning names it. One agent is
  // a button of its own; several are a menu of their names.
  const agents = $derived(chat.agents);
  const askAgent = (name: string) => box?.begin(`Ask ${name}: `);
  const agentItems = $derived<MenuItem[]>([
    ...agents.map((a): MenuItem => ({ label: a.name, onselect: () => askAgent(a.name) })),
    ...(chat.state?.more_agents
      ? [{ kind: 'heading', label: `And ${chat.state.more_agents} more`, detail: 'Name one in your message to ask it.' } satisfies MenuItem]
      : []),
  ]);

  // Only the latest fetch is shown: a refresh and the first load can be out
  // at once, and whichever answers last must not be the older one.
  let asked = 0;
  async function lists(who: string) {
    const mine = ++asked;
    const [docs, grants, d] = await Promise.all([
      api.list({ limit: 50 }), api.recentAccess(), api.list({ status: 'draft', limit: 50 }),
    ]);
    if (mine !== asked) return;
    updated = docs.documents;
    shared = grants.granted;
    // Drafts others shared are theirs to finish; only this person's own are "yours".
    drafts = d.documents.filter((x) => x.created_by === who);
    error = null;
  }

  $effect(() => {
    const who = me;
    lists(who)
      .catch((err) => (error = err instanceof Error ? err.message : String(err)))
      .finally(() => (loading = false));
    // Only for Get started: whether this person has added anything yet, and
    // whether their agent has called -- asked afresh, since it may have been
    // connected in another tab, on another device, since the page loaded.
    api
      .ingestions()
      .then((r) => (ingested = r.ingestions.length))
      .catch(() => (ingested = null));
    api
      .me()
      .then((r) => (agentAt = r.user.agent_last_call_at ?? null))
      .catch(() => (agentAt = null));
    void instance.load();
  });

  // Something shared with this person, or taken away, while Home is open
  // (lib/live.ts): the lists are fetched again in place, with no loading
  // state, so nothing jumps; one that fails leaves them as they were.
  $effect(() => live.subscribe(() => void lists(me).catch(() => {})));

  /* --- Teams meetings --------------------------------------------------- */

  // Where Teams recordings are fetched (docs/adr/0041), a line says they come
  // by themselves and when CoDNA last asked Microsoft, so that the wait after
  // a meeting does not look like nothing happening. Someone who organised a
  // meeting also sees its recording on the way, and is told when Microsoft
  // has not been answering about their meetings. Asked again every minute
  // while Home is open; not for an agent's view, which organises nothing.
  let teams = $state<TeamsProgress | null>(null);
  $effect(() => {
    if (viewAs.agent) return;
    const ask = () => api.teamsProgress().then((p) => (teams = p)).catch(() => {});
    void ask();
    const t = setInterval(ask, 60_000);
    return () => clearInterval(t);
  });
  /** "every 5 minutes", "every hour", "every 2 hours". */
  function every(seconds: number): string {
    const m = Math.max(1, Math.round(seconds / 60));
    if (m < 60) return m === 1 ? 'every minute' : `every ${m} minutes`;
    const h = Math.round(m / 60);
    return h === 1 ? 'every hour' : `every ${h} hours`;
  }
  function onTheWay(r: TeamsOnTheWay): string {
    switch (r.state) {
      case 'failed':
        return 'Could not be fetched from Teams. Your CoDNA admin can try it again.';
      case 'waiting':
        return r.next_try_at
          ? `Microsoft has not given it yet: CoDNA tries again ${relativeTime(r.next_try_at)}.`
          : 'Microsoft has not given it yet: CoDNA tries again soon.';
      default:
        return 'On its way: CoDNA is fetching it from Teams.';
    }
  }

  /* --- Get started ------------------------------------------------------- */

  // A checklist for someone new. Each step is ticked when it can be seen to
  // be done -- an agent connected once it has called a tool for them -- and
  // the card goes by itself once every step is, or for good when they hide it.
  const hiddenKey = $derived(`codna:get-started:hidden:${me}`);
  let hidden = $state(false);
  $effect(() => {
    try {
      hidden = localStorage.getItem(hiddenKey) === '1';
    } catch {
      hidden = false;
    }
  });
  function hide() {
    hidden = true;
    try {
      localStorage.setItem(hiddenKey, '1');
    } catch {
      // Hidden for this visit only.
    }
  }

  // Written, not filed: what someone pasted or uploaded lands in Raw as theirs
  // too, and is the other step.
  const wrote = $derived(drafts.length > 0 || updated.some((d) => d.created_by === me && d.space !== 'raw'));
  const addedSource = $derived((ingested ?? 0) > 0);
  const canConnect = $derived(Boolean(instance.current?.mcp));
  const connected = $derived(Boolean(agentAt));
  // Not shown until every step is known, so a card that is done does not
  // flash up while the last answer is on its way.
  const known = $derived(ingested !== null && agentAt !== undefined && (instance.current !== null || instance.error !== null));
  const showGetStarted = $derived(
    !loading && !hidden && known && !(wrote && addedSource && (connected || !canConnect)),
  );

  /* --- What needs attention ---------------------------------------------- */

  const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
  const attention = $derived(
    [
      inbox.decisions + inbox.suggestions > 0
        ? plural(inbox.decisions + inbox.suggestions, 'link to decide on', 'links to decide on')
        : '',
      inbox.changes > 0 ? plural(inbox.changes, 'suggested change', 'suggested changes') : '',
      inbox.unread > 0 ? plural(inbox.unread, 'new notification', 'new notifications') : '',
    ]
      .filter(Boolean)
      .join(' · '),
  );

  const reading = $derived(recent.items.slice(0, 5));
</script>

<svelte:head><title>{pageTitle('Home')}</title></svelte:head>

{#if settled}
<!-- Home's lists of pages are walked by the same keys as every list. -->
<div class="page" {@attach listKeys}>
  {#if canChat}
    <section class="ask" aria-labelledby="ask-h">
      <h1 id="ask-h" class="hello">{firstName ? `What do you need, ${firstName}?` : 'What do you need?'}</h1>
      <ChatComposer variant="home" bind:this={box} />
      <div class="starters">
        {#each starters as s (s.label)}
          <button class="btn" type="button" onclick={() => box?.begin(s.begin)}><s.icon /> {s.label}</button>
        {/each}
        {#if agents.length === 1}
          <button class="btn" type="button" title={agents[0].about || undefined} onclick={() => askAgent(agents[0].name)}>
            <BotMessageSquare /> Ask {agents[0].name}
          </button>
        {:else if agents.length > 1}
          <Menu items={agentItems} label="Agents you can ask">
            {#snippet trigger()}<BotMessageSquare /> Ask an agent{/snippet}
          </Menu>
        {/if}
      </div>
    </section>
  {:else}
    <!-- Without the chat's greeting, the page still has its one heading, for
         whoever finds their way by headings. -->
    <h1 class="sr-only">Home</h1>
  {/if}

  {#if showGetStarted}
    <section class="card get-started" aria-labelledby="get-started-h">
      <header>
        <h2 id="get-started-h">Get started</h2>
        <button class="icon-btn" aria-label="Hide Get started" title="Hide" onclick={hide}><X /></button>
      </header>
      <ol class="steps">
        {#if canConnect}
          <li class:done={connected}>
            <span class="mark" aria-hidden="true">{#if connected}<Check />{/if}</span>
            <span class="step">
              <a href="/connect">Connect your AI agent</a>{#if connected}<span class="sr-only"> (done)</span>{/if}
              {#if agentAt}
                <span class="muted small">Connected: your agent last called {relativeTime(agentAt)}.</span>
              {:else}
                <span class="muted small">Ask Claude or ChatGPT what your organization knows: it reads and writes here as you.</span>
              {/if}
            </span>
          </li>
        {/if}
        <li class:done={addedSource}>
          <span class="mark" aria-hidden="true">{#if addedSource}<Check />{/if}</span>
          <span class="step">
            <a href="/upload">Add source material</a>{#if addedSource}<span class="sr-only"> (done)</span>{/if}
            <span class="muted small">Files and pasted text, kept exactly as they arrived, for pages to cite.</span>
          </span>
        </li>
        <li class:done={wrote}>
          <span class="mark" aria-hidden="true">{#if wrote}<Check />{/if}</span>
          <span class="step">
            <a href="/new">Write your first page</a>{#if wrote}<span class="sr-only"> (done)</span>{/if}
            <span class="muted small">Only you see it until you share it: with a person, a group, or Everyone.</span>
          </span>
        </li>
      </ol>
    </section>
  {/if}

  {#if attention}
    <a class="attention" href="/inbox">
      <InboxIcon />
      <span>{attention}</span>
      <span class="open">Open inbox</span>
    </a>
  {/if}

  {#if error}
    <p class="notice notice-error" role="alert">{error}</p>
  {/if}

  {#if teams?.fetched && !viewAs.agent}
    <section class="teams" aria-label="Teams meetings">
      <p class="teams-line muted small">
        <Video />
        <span>
          Recorded Teams meetings arrive here by themselves, usually within half an hour after they end.
          {#if teams.last_asked_at}CoDNA last asked Microsoft {relativeTime(teams.last_asked_at)}.{:else}CoDNA has not asked Microsoft yet.{/if}
        </span>
      </p>
      {#if teams.unanswered_at}
        <p class="notice notice-warn small">
          Microsoft did not answer when CoDNA last asked about meetings you organised, {relativeTime(teams.unanswered_at)}.
          It asks again {every(teams.every_seconds)}, and nothing is lost meanwhile.
        </p>
      {/if}
      {#if teams.on_the_way.length > 0}
        <ul class="plain on-the-way">
          {#each teams.on_the_way as r, i (i)}
            <li>
              <span>{r.title}</span>
              <span class="muted small">{onTheWay(r)}</span>
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  {/if}

  {#if shared.length > 0}
    <!-- Surfaced first, and only when non-empty: newly shared material is
         usually what someone is about to look for, and they may not know it
         arrived. -->
    <section aria-labelledby="shared-h">
      <h2 id="shared-h">Shared with you recently</h2>
      <ul class="plain">
        {#each shared as grant (grant.document.id)}
          <li>
            <a href={docHref(grant.document.address)}>{grant.document.title}</a>
            <span class="faint small">{relativeTime(grant.granted_at)} · {grant.permission === 'write' ? 'can edit' : 'can read'}</span>
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if reading.length > 0}
    <section aria-labelledby="reading-h">
      <h2 id="reading-h">Continue reading</h2>
      <ul class="plain">
        {#each reading as d (d.id)}
          <li>
            <a href={docHref(d.address)}>{d.title}</a>
            <span class="faint small">{crumbsOf(d.address)} · opened {relativeTime(d.at)}</span>
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if drafts.length > 0}
    <section aria-labelledby="drafts-h">
      <h2 id="drafts-h">Your drafts</h2>
      <p class="muted small">
        Left out of search until they are made active.
        {#if drafts.length > 5}<a href="/browse?status=draft">All {drafts.length} drafts</a>{/if}
      </p>
      <DocList documents={drafts.slice(0, 5)} />
    </section>
  {/if}

  <section aria-labelledby="updated-h">
    <h2 id="updated-h">Recently updated</h2>
    {#if loading}
      <Loading />
    {:else}
      <DocList documents={updated.slice(0, 10)} empty="No documents yet" hint="Write one, or ask your agent to.">
        {#snippet action()}<a class="btn" href="/new">New document</a>{/snippet}
      </DocList>
    {/if}
  </section>
</div>
{/if}

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-6); }
  /* The chat, first: a greeting, the message box, and ways to begin. */
  .ask { display: flex; flex-direction: column; gap: var(--space-4); padding: clamp(0px, 5vh, 56px) 0 var(--space-4); }
  .hello {
    margin: 0 0 var(--space-2); font-size: var(--step-4); font-weight: 600; line-height: 1.2; letter-spacing: -0.02em;
    text-align: center; text-wrap: balance;
  }
  .hello:lang(ka) { letter-spacing: 0; line-height: 1.3; }
  .starters { display: flex; flex-wrap: wrap; justify-content: center; gap: var(--space-2); }
  h2 { font-size: var(--step-1); margin-bottom: var(--space-3); }
  section > p { margin: calc(-1 * var(--space-2)) 0 var(--space-3); }
  .plain { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-2); }
  .plain li { display: flex; align-items: baseline; gap: var(--space-3); flex-wrap: wrap; }

  /* Teams meetings: one quiet line, then whatever is on its way. */
  .teams { display: flex; flex-direction: column; gap: var(--space-3); }
  .teams-line { display: flex; align-items: baseline; gap: var(--space-2); margin: 0; }
  .teams-line :global(svg.lucide) { flex: none; width: 1rem; height: 1rem; align-self: flex-start; margin-top: 0.2em; }
  .teams .notice { margin: 0; }
  /* The title, and under it how it is going: the same shape for every row. */
  .on-the-way li { flex-direction: column; align-items: flex-start; gap: 0; }

  .get-started { padding: var(--space-5); }
  .get-started header { display: flex; align-items: center; justify-content: space-between; margin-bottom: var(--space-3); }
  .get-started h2 { margin: 0; }
  .steps { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-4); }
  .steps li { display: flex; gap: var(--space-3); align-items: flex-start; }
  .mark {
    display: grid; place-items: center; flex: none;
    width: 1.25rem; height: 1.25rem; margin-top: 0.15rem;
    border: 1.5px solid var(--border-strong); border-radius: 999px;
  }
  .done .mark { background: var(--accent); border-color: var(--accent); color: var(--on-accent); }
  .mark :global(svg.lucide) { width: 0.8rem; height: 0.8rem; stroke-width: 3; }
  .step { display: flex; flex-direction: column; gap: 0.1rem; }
  .step a { font-weight: 500; }
  .done .step a { color: var(--text-muted); text-decoration-color: var(--border-strong); }

  .attention {
    display: flex; align-items: center; gap: var(--space-2);
    padding: var(--space-3) var(--space-4);
    border: 1px solid color-mix(in srgb, var(--accent) 35%, transparent);
    border-radius: var(--radius-lg);
    background: var(--accent-bg);
    color: var(--text);
    text-decoration: none;
  }
  .attention:hover { border-color: var(--accent); color: var(--text); }
  .attention :global(svg.lucide) { color: var(--accent); }
  .attention .open { margin-left: auto; color: var(--accent); font-size: var(--step--1); font-weight: 500; }
</style>
