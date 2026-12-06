<script lang="ts">
  import X from '@lucide/svelte/icons/x';
  import EditSuggestionCard from '$lib/EditSuggestionCard.svelte';
  import type { EditSuggestion } from '$lib/types';

  /** The changes waiting on this page, for whoever can edit it: the inbox's
   *  cards, opened from the note at the top of the page (adr/0024). */
  let {
    suggestions,
    onclose,
    ondecided,
  }: {
    suggestions: EditSuggestion[];
    onclose: () => void;
    ondecided: (decided: EditSuggestion, version?: number) => void;
  } = $props();

  let panel = $state<HTMLElement>();
  $effect(() => {
    panel?.focus();
  });
</script>

<section class="card" id="suggestions-panel" bind:this={panel} tabindex="-1" aria-labelledby="suggestions-h">
  <header>
    <h2 id="suggestions-h">Suggested changes</h2>
    <button class="icon-btn" aria-label="Close" onclick={onclose}><X /></button>
  </header>
  <p class="muted small">
    Suggested to this page and waiting for one of its editors. Nothing changes until one of you accepts.
  </p>
  <ul class="rows">
    {#each suggestions as s (s.id)}
      <EditSuggestionCard suggestion={s} showPage={false} {ondecided} />
    {/each}
  </ul>
</section>

<style>
  section { padding: var(--space-5); margin-bottom: var(--space-5); display: flex; flex-direction: column; gap: var(--space-4); }
  section:focus { outline: none; }
  header { display: flex; align-items: center; justify-content: space-between; }
  h2 { font-size: var(--step-1); }
  p { margin: 0; }
  /* The rows' avatars are ringed in the card's colour. */
  .rows { --ava-ring: var(--bg-raised); }
</style>
