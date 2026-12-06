<!-- What stands in for content on its way: a few lines the shape of text, so
     the page does not jump when it arrives, and no spinner to watch. The
     words are for a screen reader, and shown when they say more than
     "Loading" (a search under way). -->
<script lang="ts">
  let { label = 'Loading…' }: { label?: string } = $props();
  const plain = $derived(label === 'Loading…');
</script>

<div class="loading" role="status">
  <span class={plain ? 'sr-only' : 'faint small'}>{label}</span>
  <span class="line" style:width="62%" aria-hidden="true"></span>
  <span class="line" style:width="84%" aria-hidden="true"></span>
  <span class="line" style:width="48%" aria-hidden="true"></span>
</div>

<style>
  .loading { display: flex; flex-direction: column; gap: 10px; width: 100%; max-width: 28rem; padding: var(--space-1) 0; }
  .line {
    height: 10px; border-radius: var(--radius-sm); background: var(--bg-active);
    animation: wait 1.1s ease-in-out infinite alternate;
  }
  .line:nth-of-type(3) { animation-delay: 0.15s; }
  .line:nth-of-type(4) { animation-delay: 0.3s; }
  @keyframes wait { to { opacity: 0.45; } }
</style>
