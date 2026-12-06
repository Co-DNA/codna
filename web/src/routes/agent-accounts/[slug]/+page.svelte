<script lang="ts">
  import { page } from '$app/state';
  import { pageTitle } from '$lib/title';
  import Eye from '@lucide/svelte/icons/eye';
  import X from '@lucide/svelte/icons/x';
  import AgentAnswersPanel from '$lib/AgentAnswersPanel.svelte';
  import AgentAskingPanel from '$lib/AgentAskingPanel.svelte';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { ask } from '$lib/confirm.svelte';
  import Loading from '$lib/Loading.svelte';
  import { relativeTime } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import { viewAs } from '$lib/viewAs.svelte';
  import { ApiError, type AgentPage } from '$lib/types';

  // One agent account, for the people who answer for it (docs/adr/0021),
  // called an agent before agents became automations that ask a model
  // (docs/adr/0026): what it
  // knows and who gave it each page, what it wrote, what it read lately, and
  // who else looked through its eyes; and asking it (docs/adr/0051): what
  // CoDNA runs it with, who may ask it, and what it was asked through CoDNA;
  // and the questions it puts to people (docs/adr/0045), and where their
  // answers are posted.
  // What an agent built elsewhere was asked stays with whoever built it.

  const slug = $derived(page.params.slug ?? '');
  let data = $state<AgentPage | null>(null);
  let error = $state<string | null>(null);
  let loading = $state(true);

  $effect(() => {
    void load(slug);
  });

  async function load(s: string) {
    error = null;
    try {
      data = await api.agentPage(s);
    } catch (err) {
      data = null;
      error = err instanceof ApiError && err.status === 404
        ? 'There is no such agent account, or you do not answer for it.'
        : err instanceof ApiError ? err.message : 'Could not load the agent account.';
    } finally {
      loading = false;
    }
  }

  async function remove(documentId: string, title: string) {
    if (!data) return;
    if (!(await ask({
      title: `Take “${title}” out of what ${data.agent.name} knows?`,
      body: 'Whoever shared it is not asked. They can share it again.',
      confirmLabel: 'Take it out', danger: true,
    }))) return;
    try {
      await api.removeFromAgent(slug, documentId);
      toast.success(`${data.agent.name} no longer knows “${title}”`);
      await load(slug);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not take it out.');
    }
  }

  const reasonWords: Record<string, string> = {
    bulk_tag: 'by tag',
    folder: 'with its folder',
    script: 'by an automation',
    link_suggestion: 'along with a page that links to it',
  };

  /** Tool calls over the last two weeks, most used first. */
  const tools = $derived.by(() => {
    const sums = new Map<string, number>();
    for (const t of data?.tools ?? []) sums.set(t.tool, (sums.get(t.tool) ?? 0) + t.count);
    return [...sums.entries()].sort((a, b) => b[1] - a[1]);
  });
</script>

<svelte:head><title>{pageTitle(data?.agent.name ?? 'Agent account')}</title></svelte:head>

<div class="page">
  {#if loading}
    <Loading />
  {:else if error || !data}
    <p class="notice notice-error" role="alert">{error}</p>
    <p><a href="/agent-accounts">Agent accounts you answer for</a></p>
  {:else}
    <header>
      <h1 class="page-title">{data.agent.name}</h1>
      {#if data.agent.description}<p class="muted">{data.agent.description}</p>{/if}
      <p class="faint small">
        agent:{data.agent.slug}
        {#if !data.agent.active}· turned off{/if}
        · {data.agent.last_used_at ? `last used ${relativeTime(data.agent.last_used_at)}` : 'not used yet'}
        · answered for by {(data.agent.responsible ?? []).map((p) => p.name || p.email).join(', ') || 'nobody'}
      </p>
      <div>
        <button class="btn btn-primary" onclick={() => viewAs.start({ slug: data!.agent.slug, name: data!.agent.name })}>
          <Eye /> View as {data.agent.name}
        </button>
      </div>
      <p class="faint small">
        Whoever talks to {data.agent.name} can get any page it knows from it. Share with it what you would show them.
      </p>
    </header>

    <AgentAskingPanel {slug} name={data.agent.name} />

    <AgentAnswersPanel {slug} name={data.agent.name} />

    <section aria-labelledby="knows-h">
      <h2 id="knows-h">What it knows <span class="faint">· {data.knowledge.length}</span></h2>
      {#if data.knowledge.length === 0}
        <p class="faint small">Nothing yet. Share a page with {data.agent.name} from the page's Share button.</p>
      {:else}
        <ul class="rows">
          {#each data.knowledge as k (k.document.id)}
            <li>
              <span class="what">
                <a href={docHref(k.document.address)}>{k.document.title}</a>
                <span class="faint small">
                  shared by {k.granted_by ? k.granted_by.name || k.granted_by.email : 'someone who has left'}
                  {#if reasonWords[k.reason]}{reasonWords[k.reason]}{/if}
                  · {relativeTime(k.granted_at)}
                </span>
              </span>
              <button class="icon-btn" aria-label="Take {k.document.title} out" title="Take it out of what it knows"
                onclick={() => remove(k.document.id, k.document.title)}><X /></button>
            </li>
          {/each}
        </ul>
      {/if}
    </section>

    <section aria-labelledby="wrote-h">
      <h2 id="wrote-h">What it wrote <span class="faint">· {data.pages.length}</span></h2>
      {#if data.pages.length === 0}
        <p class="faint small">Nothing yet. Its notes and drafts go in output, private to it and to you.</p>
      {:else}
        <ul class="rows">
          {#each data.pages as p (p.id)}
            <li><span class="what"><a href={docHref(p.address)}>{p.title}</a>
              {#if p.updated_at}<span class="faint small">{relativeTime(p.updated_at)}</span>{/if}</span></li>
          {/each}
        </ul>
      {/if}
    </section>

    <section aria-labelledby="read-h">
      <h2 id="read-h">What it read lately</h2>
      {#if data.reads.length === 0}
        <p class="faint small">It has opened no page in the last 30 days.</p>
      {:else}
        <ul class="rows">
          {#each data.reads as r (r.document.id)}
            <li><span class="what"><a href={docHref(r.document.address)}>{r.document.title}</a>
              <span class="faint small">{r.count} {r.count === 1 ? 'time' : 'times'} · last {relativeTime(r.last_at)}</span></span></li>
          {/each}
        </ul>
      {/if}
      {#if tools.length > 0}
        <p class="faint small">
          In the last two weeks: {tools.map(([tool, n]) => `${tool} ${n}`).join(' · ')}
        </p>
      {/if}
    </section>

    <section aria-labelledby="viewed-h">
      <h2 id="viewed-h">Who viewed as it</h2>
      {#if data.views.length === 0}
        <p class="faint small">Nobody in the last 30 days.</p>
      {:else}
        <ul class="rows">
          {#each data.views as v (v.person.id)}
            <li><span class="what">{v.person.name || v.person.email}
              <span class="faint small">last {relativeTime(v.last_at)}</span></span></li>
          {/each}
        </ul>
      {/if}
    </section>
  {/if}
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-6); }
  header { display: flex; flex-direction: column; gap: var(--space-2); }
  header h1 { margin: 0; }
  header p { margin: 0; }
  section { display: flex; flex-direction: column; gap: var(--space-3); }
  h2 { font-size: var(--step-1); margin: 0; }
  section > p { margin: 0; }
  .rows { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; }
  .rows li { display: flex; align-items: center; gap: var(--space-3); padding: var(--space-2) 0; border-top: 1px solid var(--border); }
  .rows li:first-child { border-top: 0; }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; overflow-wrap: anywhere; }
</style>
