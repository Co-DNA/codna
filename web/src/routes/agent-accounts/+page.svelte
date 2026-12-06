<script lang="ts">
  import { pageTitle } from '$lib/title';
  import BotMessageSquare from '@lucide/svelte/icons/bot-message-square';
  import { api } from '$lib/api';
  import EmptyState from '$lib/EmptyState.svelte';
  import { listKeys } from '$lib/listKeys';
  import Loading from '$lib/Loading.svelte';
  import PageHeader from '$lib/PageHeader.svelte';
  import { ApiError, type Agent } from '$lib/types';

  // The agent accounts this person answers for (docs/adr/0021): an outside
  // agent that signs in as itself. Whoever runs the instance names who answers
  // for each; this page only lists them. Agents, in the UI, are automations
  // that ask a model (docs/adr/0026), on their own page.

  let agents = $state<Agent[]>([]);
  let error = $state<string | null>(null);
  let loading = $state(true);

  load();

  async function load() {
    try {
      agents = (await api.myAgents()).agents;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not load your agent accounts.';
    } finally {
      loading = false;
    }
  }
</script>

<svelte:head><title>{pageTitle('Agent accounts')}</title></svelte:head>

<div class="page wide-page" {@attach listKeys}>
  <PageHeader
    title="Agent accounts you answer for"
    description="Outside agents that sign in as themselves, and what each of them knows."
  />

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  {#if loading}
    <Loading />
  {:else if agents.length === 0}
    <EmptyState icon={BotMessageSquare} title="You answer for no agent accounts."
      hint="Whoever runs your CoDNA names who answers for each one." />
  {:else}
    <ul class="list-rows">
      {#each agents as a (a.id)}
        <li class="list-row" class:dim={!a.active}>
          <a class="list-row-main" href="/agent-accounts/{encodeURIComponent(a.slug)}">
            <span class="list-row-icon ai" aria-hidden="true"><BotMessageSquare /></span>
            <span class="list-row-text">
              <span class="list-row-title">{a.name}</span>
              {#if a.description}<span class="list-row-sub">{a.description}</span>{/if}
            </span>
          </a>
          {#if !a.active}<span class="tag">turned off</span>{/if}
        </li>
      {/each}
    </ul>
  {/if}

  <p class="page-note">
    An agent account is an outside agent, a support bot or an assistant in a channel, that signs in
    as itself and answers whoever talks to it from the pages it was given. You decide what it knows
    by sharing pages with it, and you can see everything it can.
  </p>
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-4); }
  .page > p { margin: 0; }
</style>
