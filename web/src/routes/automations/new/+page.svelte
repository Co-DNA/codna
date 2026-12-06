<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { goto } from '$app/navigation';
  import { api } from '$lib/api';
  import AutomationForm from '$lib/AutomationForm.svelte';
  import Loading from '$lib/Loading.svelte';
  import { page } from '$app/state';

  // From the Agents page: an agent is an automation whose script asks a
  // model (adr/0026), so it starts from one that does.
  const agent = page.url.searchParams.has('agent');

  let triggers = $state<string[] | null>(null);
  let error = $state<string | null>(null);

  $effect(() => {
    api
      .automations()
      .then((r) => (triggers = r.available_triggers))
      .catch((err) => (error = err instanceof Error ? err.message : String(err)));
  });
</script>

<svelte:head><title>{pageTitle(agent ? 'New agent' : 'New automation')}</title></svelte:head>

<div class="page">
  <h1 class="page-title-sm">{agent ? 'New agent' : 'New automation'}</h1>
  <p class="muted">
    {#if agent}
      A script that runs as you on a timetable or an event, reads what it needs, and asks a model to write
      a page from it. Register it switched off, then try it on its page before you switch it on.
    {:else}
      A script that runs as you, on an event, a timetable or a request from another app. It proposes actions; CoDNA applies only
      what you could do by hand. Register it switched off, then try it on its page before you switch it on.
    {/if}
  </p>
  {#if error}
    <p class="notice notice-error" role="alert">{error}</p>
  {:else if !triggers}
    <Loading />
  {:else}
    <AutomationForm {triggers} {agent} onsaved={(a) => goto(`/automations/${a.id}`)} />
  {/if}
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-4); }
  .page > p { margin: 0; }
</style>
