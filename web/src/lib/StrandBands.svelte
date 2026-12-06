<script lang="ts">
  /** Where the AI's text stands, tinted behind it while the header's card
   *  (StrandCard) is open: one faint band per run, placed in px from the top
   *  of the page's text. Nothing to click; the text reads as before. */
  let { runs }: { runs: { key: string; top: number; height: number }[] } = $props();
</script>

{#each runs as r (r.key)}
  <div class="band" style:top="{r.top}px" style:height="{r.height}px"></div>
{/each}

<style>
  .band {
    position: absolute; left: -10px; right: -10px;
    border-radius: var(--radius-sm);
    background: var(--strand-bg);
    pointer-events: none;
    z-index: -1;
  }
  @media (forced-colors: active) { .band { background: Highlight; opacity: 0.2; } }
</style>
