<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { pageTitle } from '$lib/title';
  import Workflow from '@lucide/svelte/icons/workflow';
  import Plus from '@lucide/svelte/icons/plus';
  import { api } from '$lib/api';
  import AutomationRow from '$lib/AutomationRow.svelte';
  import EmptyState from '$lib/EmptyState.svelte';
  import { listKeys } from '$lib/listKeys';
  import Loading from '$lib/Loading.svelte';
  import PageHeader from '$lib/PageHeader.svelte';
  import { ApiError, type Automation } from '$lib/types';

  // An automation is code running inside the company's knowledge base. This
  // page exists so a person can see what their agent wrote and turn it off;
  // each one's own page is where it is read, tried, and its runs looked at
  // -- the three things that make it reasonable to let an agent write one.

  let automations = $state<Automation[]>([]);
  let agents = $state(0);
  let error = $state<string | null>(null);
  let loading = $state(true);

  // ?open=<id> is where the inbox sent someone whose automation was switched
  // off, before each had a page of its own. That page is where it goes now.
  const opened = page.url.searchParams.get('open');
  if (opened) void goto(`/automations/${opened}`, { replaceState: true });
  else load();

  async function load() {
    try {
      const result = await api.automations();
      // Those that ask a model are agents, on their own page (adr/0026).
      automations = result.automations.filter((a) => !a.asks_model);
      agents = result.automations.length - automations.length;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not load automations.';
    } finally {
      loading = false;
    }
  }

  function changed(a: Automation) {
    error = null;
    automations = automations.map((x) => (x.id === a.id ? a : x));
  }
</script>

<svelte:head><title>{pageTitle('Automations')}</title></svelte:head>

<div class="page wide-page" {@attach listKeys}>
  <PageHeader title="Automations" description="Scripts that keep running after you close the chat.">
    {#snippet actions()}
      <a class="btn" href="/connections">Connections</a>
      <a class="btn btn-primary" href="/automations/new"><Plus /> New automation</a>
    {/snippet}
  </PageHeader>

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
  {#if agents > 0}
    <p class="small" data-testid="agents-elsewhere">
      {agents === 1 ? 'One more asks a model, so it is an agent' : `${agents} more ask a model, so they are agents`}:
      <a href="/agents">see Agents</a>.
    </p>
  {/if}

  {#if loading}
    <Loading />
  {:else if automations.length === 0}
    <EmptyState icon={Workflow} title="Nothing is running yet">
      <div class="empty-hint muted small">
        <p>
          Ask your agent for one: <em>“whenever a document is tagged runbook, share it with the ops
          team”</em>, or <em>“every Monday, flag runbooks nobody has reviewed in six months”</em>. It
          will write the script, register it switched off, and explain what it does before you enable it.
        </p>
        <!-- What can start one, in the words of what happens to a page; the
             event names are for the agent writing it, which gets them over MCP. -->
        <p class="faint">
          One can start when a page is created, changed, moved, deleted or restored, when someone is given or
          loses access to a page, or when a page a link points to moves or is deleted. It can also run on a schedule.
        </p>
      </div>
    </EmptyState>
  {:else}
    <ul class="list-rows">
      {#each automations as a (a.id)}
        <AutomationRow automation={a} onchange={changed} onerror={(m) => (error = m)} />
      {/each}
    </ul>
  {/if}

  <p class="page-note">
    Each acts as the person who owns it and can never do more than they could by hand — it proposes
    actions, and CoDNA checks every one against their permissions before applying it.
  </p>
</div>

<style>
  /* One root, like every other page: the layout centres a single child of
     main, and several roots become side-by-side columns. */
  .page { display: flex; flex-direction: column; gap: var(--space-4); }
  .page > p { margin: 0; }

  .empty-hint { max-width: 48ch; text-align: left; }
  .empty-hint p { margin: 0.4rem 0; }
</style>
