<script lang="ts">
  import { innerWidth } from 'svelte/reactivity/window';
  import { DEFAULT_WIDTH, MIN_WIDTH, fit, saveWidth, savedWidth, showWidth, widest } from '$lib/sidebarWidth';

  // The sidebar's right edge, dragged to make it wider or narrower. It is a
  // window splitter (WAI-ARIA APG), so it is a Tab stop too, moved with the
  // arrow keys, Home and End. A double click puts the usual width back.
  let chosen = $state(savedWidth());
  let dragging = $state(false);
  const most = $derived(widest(innerWidth.current ?? window.innerWidth));
  // What is shown: a small window narrows the choice without forgetting it.
  const shown = $derived(Math.min(chosen, most));

  function choose(width: number, keep = true) {
    chosen = fit(width, window.innerWidth);
    showWidth(chosen);
    if (keep) saveWidth(chosen);
  }

  function onpointerdown(e: PointerEvent) {
    if (e.button !== 0) return;
    // No text is selected on the way, and the pointer stays this edge's
    // however far it goes, until it is let go.
    e.preventDefault();
    const el = e.currentTarget as HTMLElement;
    el.setPointerCapture(e.pointerId);
    const from = e.clientX;
    const start = shown;
    const move = (m: PointerEvent) => choose(start + m.clientX - from, false);
    dragging = true;
    document.documentElement.toggleAttribute('data-resizing', true);
    el.addEventListener('pointermove', move);
    el.addEventListener('lostpointercapture', () => {
      el.removeEventListener('pointermove', move);
      dragging = false;
      document.documentElement.toggleAttribute('data-resizing', false);
      saveWidth(chosen);
    }, { once: true });
  }

  function onkeydown(e: KeyboardEvent) {
    const step = e.shiftKey ? 64 : 16;
    const to = ({ ArrowLeft: shown - step, ArrowRight: shown + step, Home: MIN_WIDTH, End: most } as Record<string, number>)[e.key];
    if (to === undefined) return;
    e.preventDefault();
    choose(to);
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions
     (a focusable separator is a widget: ARIA 1.2's window splitter) -->
<div
  class="edge"
  class:dragging
  role="separator"
  tabindex="0"
  aria-orientation="vertical"
  aria-label="Sidebar width"
  aria-controls="sidebar"
  aria-valuenow={shown}
  aria-valuemin={MIN_WIDTH}
  aria-valuemax={most}
  aria-valuetext="{shown} pixels"
  title="Drag to resize the sidebar. Double-click to reset."
  {onpointerdown}
  {onkeydown}
  ondblclick={() => choose(DEFAULT_WIDTH)}
></div>

<style>
  /* 8px to catch, astride the sidebar's edge and above the top bar. A 2px
     line shows when the pointer rests on it (after a moment, so crossing
     the edge on the way to the page shows nothing), while dragging, and
     when it is focused from the keyboard. */
  .edge {
    position: fixed;
    top: 0;
    bottom: 0;
    left: calc(var(--sidebar-w) - 4px);
    z-index: 6;
    width: 8px;
    cursor: col-resize;
    touch-action: none;
  }
  .edge::after {
    content: '';
    position: absolute;
    inset-block: 0;
    left: 3px;
    width: 2px;
    background: transparent;
    transition: background-color 0.15s;
  }
  .edge:hover::after { background: var(--border-strong); transition-delay: 0.15s; }
  .edge.dragging::after { background: var(--border-strong); transition-delay: 0s; }
  .edge:focus-visible { outline: none; }
  .edge:focus-visible::after { background: var(--focus); }
  /* While dragging, the whole page shows the edge's cursor and selects
     nothing, wherever the pointer is. */
  :global(:root[data-resizing]) { cursor: col-resize; user-select: none; }
</style>
