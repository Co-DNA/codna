<script lang="ts" module>
  import type { Component } from 'svelte';

  /** One entry in a menu: a link, an action, or a line between groups. */
  export type MenuItem =
    | {
        kind?: 'item';
        label: string;
        icon?: Component;
        /** A link: the menu closes and the browser follows it. */
        href?: string;
        /** An action: run after the menu has closed and focus is back on its
         *  button, so a dialog it opens returns focus there when it closes. */
        onselect?: () => void;
        danger?: boolean;
        /** Shown dimmed beside the label, e.g. a keyboard shortcut. */
        hint?: string;
        /** A heading of the page: in line with the labels beside icons, and
         *  a step further in for each level under the top one. */
        indent?: number;
      }
    | { kind: 'separator' }
    /** Items under a label of their own ("On this page"), announced as a
     *  group. */
    | { kind: 'group'; label: string; items: MenuItem[] }
    /** Words at the top of a menu that are not a choice: who is signed in. */
    | { kind: 'heading'; label: string; detail?: string };
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';

  /** A menu button (the WAI-ARIA pattern): a button that opens a list of
   *  actions, operated by pointer or keyboard alike.
   *
   *  The list is a popover in the top layer, so no scrolling sidebar, table
   *  wrapper or open <dialog> can clip it, and the browser supplies light
   *  dismiss, Escape, and one menu open at a time. Its position comes from
   *  the button's own rectangle, worked out before it is shown so it never
   *  flashes somewhere else first. */
  let {
    items,
    label,
    trigger,
    placement = 'bottom-start',
    triggerClass = 'btn',
    ariaLabel,
    button = $bindable(),
  }: {
    items: MenuItem[];
    /** What the list is, for screen readers: "Document actions". */
    label: string;
    /** The button's visible content. */
    trigger: Snippet;
    placement?: 'bottom-start' | 'bottom-end' | 'top-start' | 'top-end';
    triggerClass?: string;
    /** The button's accessible name, when its content does not say it. */
    ariaLabel?: string;
    /** The button itself, for a page that returns focus to it later (after
     *  closing a panel an item opened, say). */
    button?: HTMLButtonElement;
  } = $props();

  const id = $props.id();
  const menuId = `menu-${id}`;
  let menu = $state<HTMLElement>();
  let open = $state(false);
  /** Where focus lands when the list opens: ArrowUp on the button opens it at
   *  the end, everything else at the start. */
  let landOn: 'first' | 'last' = 'first';

  const entries = () => (menu ? Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitem"]')) : []);

  function focusAt(index: number) {
    const all = entries();
    if (!all.length) return;
    all[(index + all.length) % all.length].focus();
  }

  // Placed before it is shown, from the button alone: below it unless there is
  // clearly more room above (a menu near the bottom of the window, or one in a
  // sidebar's foot), and as tall as the space allows.
  function place() {
    if (!button || !menu) return;
    const r = button.getBoundingClientRect();
    const below = window.innerHeight - r.bottom;
    const above = r.top;
    const wantsTop = placement.startsWith('top');
    const up = wantsTop ? above > 160 || above > below : below < 200 && above > below;
    const alignEnd = placement.endsWith('end');
    const s = menu.style;
    s.top = up ? 'auto' : `${r.bottom + 4}px`;
    s.bottom = up ? `${window.innerHeight - r.top + 4}px` : 'auto';
    s.left = alignEnd ? 'auto' : `${Math.max(8, r.left)}px`;
    s.right = alignEnd ? `${Math.max(8, window.innerWidth - r.right)}px` : 'auto';
    s.maxHeight = `${Math.max(120, (up ? above : below) - 12)}px`;
  }

  function onbeforetoggle(e: ToggleEvent) {
    if (e.newState !== 'open' || !menu) return;
    place();
    // Hidden until it has been measured once shown (below), so a menu wider
    // than the room beside its button never flashes off the edge first.
    menu.style.visibility = 'hidden';
  }

  // Its width is known only once it is shown: pulled back inside the window
  // if it runs off either edge -- the right for a menu that opens from the
  // third button of a row on a phone, the left for one aligned to the end of
  // a button near the left.
  function clamp() {
    if (!menu) return;
    const m = menu.getBoundingClientRect();
    const over = m.right - (window.innerWidth - 8);
    if (over > 0) {
      menu.style.left = `${Math.max(8, m.left - over)}px`;
      menu.style.right = 'auto';
    } else if (m.left < 8) {
      menu.style.left = '8px';
      menu.style.right = 'auto';
    }
    menu.style.visibility = '';
  }

  function ontoggle(e: ToggleEvent) {
    open = e.newState === 'open';
    if (open) {
      clamp();
      focusAt(landOn === 'first' ? 0 : -1);
      landOn = 'first';
    }
  }

  function close(refocus = true) {
    if (menu?.matches(':popover-open')) menu.hidePopover();
    if (refocus) button?.focus();
  }

  function onButtonKeydown(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      landOn = e.key === 'ArrowUp' ? 'last' : 'first';
      if (open) focusAt(landOn === 'first' ? 0 : -1);
      else menu?.showPopover();
    }
  }

  function onMenuKeydown(e: KeyboardEvent) {
    const all = entries();
    const at = all.indexOf(document.activeElement as HTMLElement);
    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault();
        focusAt(at + 1);
        return;
      case 'ArrowUp':
        e.preventDefault();
        focusAt(at - 1);
        return;
      case 'Home':
        e.preventDefault();
        focusAt(0);
        return;
      case 'End':
        e.preventDefault();
        focusAt(-1);
        return;
      case 'Escape':
        e.preventDefault();
        close();
        return;
      case 'Tab':
        // Leaves the menu the way it would leave the button.
        close(false);
        return;
      case ' ':
        // Space activates a link item too, as it does a button.
        if (document.activeElement instanceof HTMLAnchorElement) {
          e.preventDefault();
          document.activeElement.click();
        }
        return;
    }
    // A letter jumps to the next item starting with it. Taken either way, so a
    // page's single-key shortcut (e for Edit) never fires behind an open menu.
    if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey) {
      e.preventDefault();
      const ch = e.key.toLowerCase();
      for (let i = 1; i <= all.length; i++) {
        const next = all[(at + i) % all.length];
        if (next.textContent?.trim().toLowerCase().startsWith(ch)) {
          next.focus();
          break;
        }
      }
    }
  }

  function choose(item: Extract<MenuItem, { onselect?: () => void }>) {
    close();
    item.onselect?.();
  }
</script>

<button
  bind:this={button}
  type="button"
  class={triggerClass}
  aria-haspopup="menu"
  aria-expanded={open}
  aria-controls={menuId}
  aria-label={ariaLabel}
  popovertarget={menuId}
  onkeydown={onButtonKeydown}
>
  {@render trigger()}
</button>

<div
  bind:this={menu}
  id={menuId}
  class="menu"
  popover="auto"
  role="menu"
  aria-label={label}
  tabindex="-1"
  onbeforetoggle={onbeforetoggle}
  ontoggle={ontoggle}
  onkeydown={onMenuKeydown}
>
  {#each items as item, i (i)}
    {@render entry(item, `${i}`)}
  {/each}
</div>

{#snippet entry(item: MenuItem, key: string)}
  {#if item.kind === 'separator'}
    <div class="separator" role="separator"></div>
  {:else if item.kind === 'heading'}
    <div class="heading" role="none">
      <span class="heading-label">{item.label}</span>
      {#if item.detail}<span class="heading-detail">{item.detail}</span>{/if}
    </div>
  {:else if item.kind === 'group'}
    <div role="group" aria-labelledby="{menuId}-g{key}">
      <div class="group-label" id="{menuId}-g{key}" role="none">{item.label}</div>
      {#each item.items as sub, j (j)}
        {@render entry(sub, `${key}-${j}`)}
      {/each}
    </div>
  {:else if item.href}
    <a class="item" class:danger={item.danger} role="menuitem" tabindex="-1" href={item.href} style:padding-left={item.indent !== undefined ? `${32 + item.indent * 14}px` : undefined} onclick={() => close(false)}>
      {#if item.icon}<item.icon />{/if}
      <span class="label">{item.label}</span>
      {#if item.hint}<span class="hint">{item.hint}</span>{/if}
    </a>
  {:else}
    <button class="item" class:danger={item.danger} role="menuitem" tabindex="-1" type="button" style:padding-left={item.indent !== undefined ? `${32 + item.indent * 14}px` : undefined} onclick={() => choose(item)}>
      {#if item.icon}<item.icon />{/if}
      <span class="label">{item.label}</span>
      {#if item.hint}<span class="hint">{item.hint}</span>{/if}
    </button>
  {/if}
{/snippet}

<style>
  .menu {
    position: fixed;
    inset: auto;
    margin: 0;
    min-width: 220px;
    max-width: min(24rem, calc(100vw - 16px));
    overflow-y: auto;
    padding: 4px;
    border: 1px solid transparent;
    border-radius: var(--radius-lg);
    background: var(--bg-raised);
    color: var(--text);
    box-shadow: var(--shadow-lg);
  }
  .menu:focus { outline: none; }
  /* Opening, a menu fades in and rises 4px; closing, it goes the way it
     came. Leaving needs display and the top layer held for as long as the
     fade (allow-discrete). */
  .menu {
    opacity: 0; translate: 0 4px;
    transition: opacity var(--dur-2) var(--ease-out), translate var(--dur-2) var(--ease-out),
      overlay var(--dur-2) allow-discrete, display var(--dur-2) allow-discrete;
  }
  .menu:popover-open { opacity: 1; translate: 0 0; }
  @starting-style { .menu:popover-open { opacity: 0; translate: 0 4px; } }
  @media (prefers-reduced-motion: reduce) { .menu { transition: none; } }
  .heading { display: flex; flex-direction: column; padding: var(--space-1) var(--space-3) var(--space-2); min-width: 0; }
  .heading-label { font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .heading-detail { color: var(--text-faint); font-size: var(--step--1); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .item {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    min-height: 28px;
    padding: 0 8px;
    border: 0;
    border-radius: var(--radius);
    background: transparent;
    color: inherit;
    font: inherit;
    font-size: var(--step-0);
    text-align: left;
    text-decoration: none;
    cursor: pointer;
    white-space: nowrap;
  }
  .item:hover, .item:focus { background: var(--bg-hover); outline: none; }
  /* The chosen row from the keyboard: the fill and a 2px ink bar. The
     transparent outline is what forced colours draw. */
  .item:focus-visible { background: var(--ink-bar), var(--bg-hover); outline: 2px solid transparent; outline-offset: -2px; }
  .item > :global(svg.lucide) { width: 16px; height: 16px; flex: none; color: var(--text-muted); }
  .item.danger, .item.danger > :global(svg.lucide) { color: var(--danger); }
  /* A long label (a page's heading) is cut, not the menu widened past the
     window. */
  .label { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
  .group-label { padding: 6px 8px 2px; color: var(--text-faint); font-size: var(--step--2); font-weight: 500; }
  .hint { color: var(--text-faint); font-size: var(--step--1); }
  .separator { height: 1px; margin: 4px 6px; background: var(--border); }
</style>
