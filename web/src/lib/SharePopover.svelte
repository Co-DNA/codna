<script lang="ts">
  import type { Snippet } from 'svelte';
  import X from '@lucide/svelte/icons/x';

  /** The frame sharing opens in. From 600px wide, a popover hung 6px under
   *  the button that opened it, its right edge on the button's: not modal, so
   *  Tab past either end, Escape or a click outside closes it and puts focus
   *  back on the button. Under 600px, a bottom sheet over a scrim: modal, so
   *  the app behind is inert and Tab stays inside, which showModal() gives.
   *
   *  One <dialog> either way, opened with show() or showModal(), so a window
   *  crossing 600px while it is open swaps it without losing what was typed. */
  let {
    open = $bindable(false),
    anchor,
    labelledby,
    onopen,
    children,
  }: {
    open?: boolean;
    /** The button it hangs from and gives focus back to. */
    anchor?: HTMLElement | null;
    /** The id of its heading, which names it ("Share “Onboarding”"). */
    labelledby: string;
    /** As it opens: clear what was left, load the list, focus the field. */
    onopen?: () => void;
    children: Snippet;
  } = $props();

  let el = $state<HTMLDialogElement>();
  let sheet = $state(false);
  /** Closes made by a swap between popover and sheet, not by the person:
   *  the close event comes a task later, so they are counted. */
  let swaps = 0;
  const phone = () => window.matchMedia('(max-width: 599px)').matches;

  // Under the button, at least 12px from the window's edges, and as tall as
  // the room below allows: a short window scrolls it inside.
  function place() {
    if (!el || sheet) return;
    const s = el.style;
    const r = anchor?.isConnected ? anchor.getBoundingClientRect() : null;
    const top = r ? r.bottom + 6 : 56;
    // Its right edge on the button's, unless that would put its left edge
    // closer than 12px to the window's (a button at the left of a page).
    const room = window.innerWidth - el.offsetWidth - 12;
    s.top = `${top}px`;
    s.right = `${Math.max(12, Math.min(room, r ? window.innerWidth - r.right : 12))}px`;
    s.maxHeight = `${Math.max(160, window.innerHeight - top - 12)}px`;
  }

  function show() {
    if (!el) return;
    sheet = phone();
    if (sheet) {
      el.style.cssText = '';
      el.showModal();
    } else {
      el.show();
      place();
    }
  }

  function hide() {
    if (!el?.open) return;
    // Back to the button, unless focus has gone to something that takes it
    // (a click outside on a link keeps it there). Main takes focus on any
    // click (it is the skip link's target), but is no place to leave it.
    const active = document.activeElement as HTMLElement | null;
    const nowhere = !active || active === document.body || active.tabIndex < 0 || el.contains(active);
    el.close();
    if (nowhere) anchor?.focus({ preventScroll: true });
  }

  $effect(() => {
    if (!el) return;
    if (open && !el.open) {
      show();
      onopen?.();
    } else if (!open && el.open) {
      hide();
    }
  });

  // A swap keeps focus where it was: closing and reopening a dialog moves it.
  function swap() {
    if (!el?.open || phone() === sheet) return;
    const active = document.activeElement as HTMLElement | null;
    swaps++;
    el.close();
    show();
    if (active && el.contains(active)) active.focus({ preventScroll: true });
  }

  $effect(() => {
    if (!open) return;
    const onresize = () => (phone() === sheet ? place() : swap());
    // A click outside, once it has landed: on something that takes focus, it
    // keeps it; anywhere else, focus goes back to the button. A dialog or a
    // menu in front (Remove access?, a permission menu) is not outside.
    const onclick = (e: MouseEvent) => {
      if (!el?.open || sheet) return;
      const t = e.target;
      if (!(t instanceof Node) || el.contains(t) || anchor?.contains(t)) return;
      if (t instanceof Element && t.closest('dialog[open], :popover-open')) return;
      open = false;
    };
    window.addEventListener('resize', onresize);
    window.addEventListener('scroll', place, { capture: true, passive: true });
    document.addEventListener('click', onclick, true);
    document.addEventListener('keydown', onkeydown);
    return () => {
      window.removeEventListener('resize', onresize);
      window.removeEventListener('scroll', place, { capture: true });
      document.removeEventListener('click', onclick, true);
      document.removeEventListener('keydown', onkeydown);
    };
  });

  const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex]:not([tabindex="-1"])';

  // Keys while it is open, from anywhere: a button that was disabled as it
  // was pressed (Sharing…) drops focus to the page, and Escape should still
  // close it then.
  function onkeydown(e: KeyboardEvent) {
    if (e.defaultPrevented || !el?.open) return;
    const t = e.target instanceof Element ? e.target : null;
    // A menu or the list of people inside, or a dialog in front of it
    // (Remove access?), answers its own keys.
    if (t?.closest(':popover-open') || (t?.closest('dialog[open]') && !el.contains(t))) return;
    if (t && t !== document.body && !el.contains(t)) return;
    if (e.key === 'Escape') {
      // The sheet is modal: the browser closes it on Escape.
      if (sheet) return;
      e.preventDefault();
      open = false;
    } else if (e.key === 'Tab') {
      // Past either end: the popover closes, back to its button; the sheet
      // goes round to its other end, as the browser alone would not always.
      // From nowhere (focus dropped to the page), Tab goes back in.
      const all = Array.from(el.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((f) => f.getClientRects().length > 0);
      const at = all.indexOf(document.activeElement as HTMLElement);
      if (at === -1) {
        e.preventDefault();
        all[e.shiftKey ? all.length - 1 : 0]?.focus();
      } else if (e.shiftKey ? at === 0 : at === all.length - 1) {
        e.preventDefault();
        if (sheet) all[e.shiftKey ? all.length - 1 : 0]?.focus();
        else open = false;
      }
    }
  }

  function onclose() {
    if (swaps > 0) {
      swaps--;
      return;
    }
    open = false;
  }
</script>

<dialog
  bind:this={el}
  class="share-pop"
  class:sheet
  aria-labelledby={labelledby}
  aria-modal={sheet ? 'true' : undefined}
  {onclose}
  onclick={(e) => {
    // The sheet's scrim is the dialog's own backdrop: a tap there lands on
    // the dialog itself, outside its box.
    if (!sheet || e.target !== el) return;
    const r = el.getBoundingClientRect();
    if (e.clientY < r.top || e.clientY > r.bottom || e.clientX < r.left || e.clientX > r.right) open = false;
  }}
>
  {#if sheet}
    <!-- A phone has no Escape key: the scrim, or this. -->
    <button class="icon-btn close" aria-label="Close" onclick={() => (open = false)}><X /></button>
  {/if}
  {@render children()}
</dialog>

<style>
  /* bg-raised, shadow-lg, radius-lg, a transparent 1px border (an edge in
     forced colours): a floating surface, like the menus. Inside, avatars'
     strand badges are ringed in its own colour. */
  .share-pop {
    --ava-ring: var(--bg-raised);
    position: fixed;
    inset: auto;
    z-index: 30;
    margin: 0;
    width: min(30rem, calc(100vw - 24px));
    max-width: none;
    padding: 14px;
    overflow-y: auto;
    overscroll-behavior: contain;
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-lg);
  }
  /* It fades in and rises 4px, as a menu does. */
  .share-pop[open] { opacity: 1; translate: 0 0; transition: opacity 0.16s cubic-bezier(0.2, 0, 0, 1), translate 0.16s cubic-bezier(0.2, 0, 0, 1); }
  @starting-style { .share-pop[open] { opacity: 0; translate: 0 -4px; } }

  /* On a phone: the full width, up to 86% of the height, its top corners
     rounded, with a grab bar; it rises from the bottom. */
  .share-pop.sheet {
    inset: auto 0 0 0;
    width: 100%;
    max-height: 86dvh;
    padding: 14px 14px calc(20px + env(safe-area-inset-bottom, 0px));
    border-radius: var(--radius-xl) var(--radius-xl) 0 0;
    box-shadow: var(--shadow-xl);
  }
  .share-pop.sheet::before {
    content: '';
    display: block;
    width: 36px;
    height: 4px;
    margin: -4px auto 10px;
    border-radius: 2px;
    background: var(--border);
  }
  .share-pop.sheet[open] { transition: translate 0.24s cubic-bezier(0.2, 0, 0, 1); }
  @starting-style { .share-pop.sheet[open] { translate: 0 100%; } }
  .close { position: absolute; top: 8px; right: 8px; }
  @media (prefers-reduced-motion: reduce) { .share-pop[open], .share-pop.sheet[open] { transition: none; } }

  /* What both share panels are made of: the invite line, section labels,
     40px rows with an avatar, a name and a faint detail, and the
     permission at the right. */
  .share-pop :global(h2) { margin: 0 0 10px; padding-right: 32px; font-size: var(--step-0); font-weight: 600; line-height: 20px; overflow-wrap: anywhere; }
  .share-pop :global(.hint) { margin: 6px 0 0; color: var(--text-muted); font-size: var(--step--1); }
  .share-pop :global(.notice) { margin-top: 10px; }
  /* The field, a 112px permission select and Share, on one line; on a
     phone the field takes the first and the other two share the second. */
  .share-pop :global(.invite) { display: flex; gap: 6px; align-items: flex-start; }
  .share-pop :global(.invite .combo) { flex: 1 1 auto; }
  .share-pop :global(.invite .select) { flex: none; width: 112px; }
  .share-pop :global(.invite .btn-primary) { flex: none; height: 32px; }
  .share-pop :global(.sec-label) { margin: 16px 0 4px; font-size: var(--step--2); font-weight: 500; color: var(--text-faint); }
  .share-pop :global(.rows) { list-style: none; margin: 0; padding: 0; }
  .share-pop :global(.prow) { display: flex; align-items: center; gap: 10px; min-height: 40px; padding: 4px 0; }
  .share-pop :global(.who) { flex: 1; min-width: 0; display: flex; flex-direction: column; line-height: 18px; }
  .share-pop :global(.who .name) { font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .share-pop :global(.who .wrap) { white-space: normal; }
  .share-pop :global(.who .detail) { color: var(--text-faint); font-size: var(--step--1); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  /* Round for people and groups, square for an AI. Decorative: the name
     beside it is the text. */
  .share-pop :global(.ava) {
    flex: none;
    display: inline-grid;
    place-items: center;
    width: 28px;
    height: 28px;
    border-radius: 50%;
    background: var(--c-gray-bg);
    color: var(--text-muted);
    font-size: 12px;
    font-weight: 600;
  }
  .share-pop :global(.ava svg) { width: 16px; height: 16px; }
  .share-pop :global(.ava.ai) { position: relative; border-radius: var(--radius-sm); }
  .share-pop :global(.perm.plain) { flex: none; padding: 0 28px 0 8px; color: var(--text-muted); font-size: var(--step--1); }
  .share-pop :global(.btn.perm) {
    flex: none; gap: 2px; padding: 0 7px; border-color: transparent; background: transparent; box-shadow: none;
    color: var(--text-muted); font-weight: 400; font-size: var(--step--1);
  }
  .share-pop :global(.btn.perm:hover:not(:disabled)) { background: var(--bg-hover); }
  .share-pop :global(.btn.perm svg) { width: 14px; height: 14px; color: var(--text-faint); }
  @media (max-width: 599px) {
    .share-pop :global(.invite) { flex-wrap: wrap; }
    .share-pop :global(.invite .combo) { flex-basis: 100%; }
    .share-pop :global(.invite .select) { flex: 1; width: auto; }
  }
  @media (pointer: coarse) {
    .share-pop :global(.invite .btn-primary), .share-pop :global(.invite .select) { height: 40px; }
  }
</style>
