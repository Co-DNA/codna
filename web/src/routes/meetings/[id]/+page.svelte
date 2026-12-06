<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { pageTitle } from '$lib/title';
  import { ApiError } from '$lib/types';

  // A meeting's page by the meeting's id: the link the meetings service shows
  // workspace members in the call, which lasts however the page is moved.
  // ?invite carries through, so the page opens its invite picker.

  let error = $state<string | null>(null);

  $effect(() => {
    const id = page.params.id;
    const invite = page.url.searchParams.has('invite');
    if (!id) return;
    api
      .meetingPage(id)
      .then((p) => goto(docHref(p.address) + (invite ? '?invite' : ''), { replaceState: true }))
      .catch((err) => {
        error = err instanceof ApiError && err.status === 404
          ? "This meeting's page is not shared with you. Ask whoever started it to invite you."
          : 'Could not find the meeting.';
      });
  });
</script>

<svelte:head><title>{pageTitle('Meeting')}</title></svelte:head>

<div class="page">
  {#if error}
    <p class="notice notice-error" role="alert">{error}</p>
  {:else}
    <p class="faint small">Opening the meeting…</p>
  {/if}
</div>

<style>
  .page { max-width: 40rem; }
  p { margin: 0; }
</style>
