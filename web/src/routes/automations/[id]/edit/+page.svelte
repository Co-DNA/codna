<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { api } from '$lib/api';
  import AutomationForm from '$lib/AutomationForm.svelte';
  import Loading from '$lib/Loading.svelte';
  import { ApiError, type Automation } from '$lib/types';

  let automation = $state<Automation | null>(null);
  let triggers = $state<string[] | null>(null);
  let error = $state<string | null>(null);
  let missing = $state(false);

  $effect(() => {
    const id = page.params.id ?? '';
    Promise.all([api.automation(id), api.automations()])
      .then(([a, list]) => {
        automation = a.automation;
        triggers = list.available_triggers;
      })
      .catch((err) => {
        if (err instanceof ApiError && err.isMissing) missing = true;
        else error = err instanceof Error ? err.message : String(err);
      });
  });
</script>

<svelte:head><title>{pageTitle(automation ? `Edit ${automation.name}` : 'Edit automation')}</title></svelte:head>

<div class="page">
  {#if missing}
    <h1 class="page-title-sm">Not found</h1>
    <p class="muted">There is no automation here that you can see.</p>
    <a class="btn" href="/automations">Automations</a>
  {:else if error}
    <p class="notice notice-error" role="alert">{error}</p>
  {:else if !automation || !triggers}
    <Loading />
  {:else}
    <h1 class="page-title-sm">Edit “{automation.name}”</h1>
    <AutomationForm initial={automation} {triggers} onsaved={(a) => goto(`/automations/${a.id}`)} />
  {/if}
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-4); }
  .page > p { margin: 0; }
  .btn { align-self: flex-start; }
</style>
