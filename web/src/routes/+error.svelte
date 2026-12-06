<script lang="ts">
  import { page } from '$app/state';
  import FileQuestion from '@lucide/svelte/icons/file-question-mark';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { pageTitle } from '$lib/title';

  const missing = $derived(page.status === 404);
</script>

<svelte:head><title>{pageTitle(missing ? 'Not found' : 'Error')}</title></svelte:head>

<div class="wrap">
  {#if missing}
    <FileQuestion />
    <h1 class="page-title">There is nothing at this address</h1>
    <p class="muted small mono">{page.url.pathname}</p>
  {:else}
    <TriangleAlert />
    <h1 class="page-title">Something went wrong</h1>
    {#if page.error?.message}<p class="muted small">{page.error.message}</p>{/if}
  {/if}
  <a class="btn" href="/">Back to the start</a>
</div>

<style>
  .wrap {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: var(--space-3);
    max-width: var(--measure);
  }
  .wrap :global(svg.lucide) { width: 1.75rem; height: 1.75rem; color: var(--text-faint); }
  p { margin: 0; }
</style>
