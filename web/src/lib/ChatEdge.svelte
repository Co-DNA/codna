<script lang="ts">
  import { MIN_WIDTH, fit, saveWidth, showWidth, widest } from '$lib/chatWidth';

  // The docked chat's left edge, dragged to make it wider or narrower: the
  // sidebar's edge (SidebarEdge.svelte) on the other side. A window splitter
  // (WAI-ARIA APG), so a Tab stop too, moved with the arrow keys, Home and
  // End. A double click gives the width back to the window.
  let { column }: { column: HTMLElement | undefined } = $props();
  let dragging = $state(false);
  // What is shown now, read from the column itself: with no choice made the
  // window decides it, and a small window narrows a choice without
  // forgetting it.
  let shown = $state(0);
  let most = $state(MIN_WIDTH);

  const sidebar = () => document.getElementById('sidebar')?.getBoundingClientRect().width ?? 0;
  function measure() {
    shown = Math.round(column?.getBoundingClientRect().width ?? 0);
    most = widest(window.innerWidth, sidebar());
  }
  $effect(() => {
    if (!column) return;
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(column);
    return () => observer.disconnect();
  });

  function choose(width: number, keep = true) {
    const chosen = fit(width, window.innerWidth, sidebar());
    showWidth(chosen);
    if (keep) saveWidth(chosen);
  }

  function onpointerdown(e: PointerEvent) {
    if (e.button !== 0) return;
    // No text is selected on the way, and the pointer stays this edge's
    // however far it goes, until it is let go. Leftward is wider.
    e.preventDefault();
    const el = e.currentTarget as HTMLElement;
    el.setPointerCapture(e.pointerId);
    const from = e.clientX;
    const start = shown;
    let last = start;
    const move = (m: PointerEvent) => {
      last = start - (m.clientX - from);
      choose(last, false);
    };
    dragging = true;
    document.documentElement.toggleAttribute('data-resizing', true);
    el.addEventListener('pointermove', move);
    el.addEventListener('lostpointercapture', () => {
      el.removeEventListener('pointermove', move);
      dragging = false;
      document.documentElement.toggleAttribute('data-resizing', false);
      if (last !== start) choose(last);
    }, { once: true });
  }

  function onkeydown(e: KeyboardEvent) {
    const step = e.shiftKey ? 64 : 16;
    const to = ({ ArrowLeft: shown + step, ArrowRight: shown - step, Home: MIN_WIDTH, End: most } as Record<string, number>)[e.key];
    if (to === undefined) return;
    e.preventDefault();
    choose(to);
  }

  function reset() {
    showWidth(null);
    saveWidth(null);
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
  aria-label="Chat width"
  aria-controls="chat-column"
  aria-valuenow={shown}
  aria-valuemin={MIN_WIDTH}
  aria-valuemax={most}
  aria-valuetext="{shown} pixels"
  title="Drag to resize the chat. Double-click to reset."
  {onpointerdown}
  {onkeydown}
  ondblclick={reset}
></div>

<style>
  /* 8px to catch, astride the chat's edge and above the top bar, as the
     sidebar's is: a 2px line shows when the pointer rests on it, while
     dragging, and when it is focused from the keyboard. */
  .edge {
    position: fixed;
    top: 0;
    bottom: 0;
    right: calc(var(--chat-w) - 4px);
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
</style>
