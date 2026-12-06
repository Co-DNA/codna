<script lang="ts">
  import { viewAs } from '$lib/viewAs.svelte';

  /** Says, on every page, that what is shown is what an agent sees, and that
   *  nothing can be changed from here: the strand's tint and its dot, since
   *  this is an AI's view. */
</script>

{#if viewAs.agent}
  <div class="ai-banner viewing" role="status">
    <span class="ai-dot" aria-hidden="true"></span>
    <p>
      Viewing as <strong>{viewAs.agent.name}</strong>: what it can read, and nothing else. Read only.
    </p>
    <button class="btn btn-outline" onclick={() => viewAs.stop()}>Back to my view</button>
  </div>
{/if}

<style>
  .viewing {
    width: 100%;
    max-width: var(--content-max);
    align-self: center;
  }
</style>
