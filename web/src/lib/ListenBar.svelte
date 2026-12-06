<script lang="ts">
  import Headphones from '@lucide/svelte/icons/headphones';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Pause from '@lucide/svelte/icons/pause';
  import Play from '@lucide/svelte/icons/play';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import SkipBack from '@lucide/svelte/icons/skip-back';
  import SkipForward from '@lucide/svelte/icons/skip-forward';
  import X from '@lucide/svelte/icons/x';
  import { listen } from '$lib/listen.svelte';
  import { speedLabel } from '$lib/listen';

  // The player shows while something is in it, along the bottom, over the
  // page; toasts move up above it (--listen-offset).
  $effect(() => {
    const open = !!listen.source;
    document.documentElement.style.setProperty('--listen-offset', open ? '60px' : '0px');
    return () => document.documentElement.style.removeProperty('--listen-offset');
  });

  const busy = $derived(listen.waiting && !listen.error);
  const where = $derived(listen.pieces > 1 ? `${listen.index + 1} / ${listen.pieces}` : '');
  const status = $derived(
    listen.error ?? (listen.finished ? 'Done' : busy ? 'Getting the voice…' : listen.playing ? 'Playing' : 'Paused'),
  );

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.stopPropagation();
      listen.stop();
    }
  }
</script>

{#if listen.source}
  {@const src = listen.source}
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
  <section class="listen" aria-label="Reading aloud" {onkeydown}>
    <Headphones class="mark" />
    <div class="what">
      <span class="title" title={src.title}>{src.title}</span>
      <span class="status" class:err={!!listen.error} role="status" aria-live="polite">
        {status}{#if where && !listen.error}<span class="where">{` · ${where}`}</span>{/if}
      </span>
    </div>
    <div class="controls">
      <button class="icon-btn" type="button" aria-label="Previous piece" title="Previous piece"
        disabled={listen.index === 0 && !listen.playing} onclick={() => listen.previous()}><SkipBack /></button>
      {#if listen.finished}
        <button class="icon-btn main" type="button" aria-label="Play again" title="Play again"
          onclick={() => listen.toggle(src)}><RotateCcw /></button>
      {:else if busy}
        <button class="icon-btn main" type="button" aria-label="Pause" title="Pause"
          onclick={() => listen.pause()}><LoaderCircle class="spin" /></button>
      {:else if listen.playing}
        <button class="icon-btn main" type="button" aria-label="Pause" title="Pause"
          onclick={() => listen.pause()}><Pause /></button>
      {:else}
        <button class="icon-btn main" type="button" aria-label={listen.error ? 'Try again' : 'Play'} title={listen.error ? 'Try again' : 'Play'}
          onclick={() => listen.resume()}>{#if listen.error}<RotateCcw />{:else}<Play />{/if}</button>
      {/if}
      <button class="icon-btn" type="button" aria-label="Next piece" title="Next piece"
        disabled={listen.index + 1 >= listen.pieces} onclick={() => listen.next()}><SkipForward /></button>
      <button class="speed" type="button" aria-label="Speed {speedLabel(listen.speed)}, change it" title="Speed"
        onclick={() => listen.cycleSpeed()}>{speedLabel(listen.speed)}</button>
      <button class="icon-btn" type="button" aria-label="Stop reading aloud" title="Stop"
        onclick={() => listen.stop()}><X /></button>
    </div>
  </section>
{/if}

<style>
  .listen {
    position: fixed;
    bottom: var(--space-4);
    left: calc(50% + var(--sidebar-w) / 2);
    transform: translateX(-50%);
    z-index: 45;
    display: flex;
    align-items: center;
    gap: var(--space-2);
    width: min(34rem, calc(100vw - 2 * var(--space-4)));
    min-height: 48px;
    padding: 4px 4px 4px var(--space-3);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--bg-raised);
    box-shadow: var(--shadow-lg);
    font-size: var(--step-0);
    animation: listen-in var(--dur-3) var(--ease-out);
  }
  .listen > :global(svg.mark) { width: 18px; height: 18px; color: var(--text-muted); }
  .what { display: flex; flex-direction: column; min-width: 0; flex: 1; line-height: 1.25; }
  .title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 500; color: var(--text); }
  .status { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--step--1); color: var(--text-faint); }
  .status.err { color: var(--c-red); white-space: normal; }
  .where { font-variant-numeric: tabular-nums; }
  .controls { display: flex; align-items: center; gap: 2px; flex: none; }
  .icon-btn:disabled { opacity: 0.4; cursor: default; background: transparent; }
  .main { color: var(--text); }
  .speed {
    min-width: 44px;
    height: var(--control-h);
    padding: 0 6px;
    border: 1px solid transparent;
    border-radius: var(--radius);
    background: transparent;
    color: var(--text-muted);
    font: inherit;
    font-size: var(--step--1);
    font-weight: 500;
    font-variant-numeric: tabular-nums;
    cursor: pointer;
  }
  .speed:hover { background: var(--bg-hover); color: var(--text); }
  .listen :global(.spin) { animation: listen-spin 1s linear infinite; }
  @keyframes listen-in { from { opacity: 0; transform: translate(-50%, 8px); } }
  @keyframes listen-spin { to { rotate: 360deg; } }
  @media (prefers-reduced-motion: reduce) {
    .listen { animation: none; }
    .listen :global(.spin) { animation: none; }
  }
  @media (max-width: 799.98px) {
    .listen { left: 50%; }
  }
</style>
