<script lang="ts">
  import Bold from '@lucide/svelte/icons/bold';
  import Code from '@lucide/svelte/icons/code';
  import Italic from '@lucide/svelte/icons/italic';
  import Link from '@lucide/svelte/icons/link';
  import MessageSquarePlus from '@lucide/svelte/icons/message-square-plus';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import Strikethrough from '@lucide/svelte/icons/strikethrough';
  import { keyLabel } from '$lib/shortcuts.svelte';
  import type { ToolbarAction, ToolbarState } from './toolbar.svelte';

  /** The formatting toolbar over a selection: a row of buttons, one tab stop,
   *  arrows between them (the ARIA toolbar pattern). Pressing one keeps the
   *  selection: the editor never loses focus to it on a click. Escape goes
   *  back to the text, the selection as it was. */
  let { ui, run, canComment = false, canAsk = false }: {
    ui: ToolbarState; run: (action: ToolbarAction) => void; canComment?: boolean; canAsk?: boolean;
  } = $props();

  const mod = keyLabel('mod');
  const formatButtons: { action: ToolbarAction; label: string; keys: string; aria: string; icon?: typeof Bold; text?: string }[] = [
    { action: 'bold', label: 'Bold', keys: `${mod}B`, aria: 'Meta+B Control+B', icon: Bold },
    { action: 'italic', label: 'Italic', keys: `${mod}I`, aria: 'Meta+I Control+I', icon: Italic },
    { action: 'strike', label: 'Strikethrough', keys: `${mod}⇧X`, aria: 'Meta+Shift+X Control+Shift+X', icon: Strikethrough },
    { action: 'code', label: 'Code', keys: `${mod}E`, aria: 'Meta+E Control+E', icon: Code },
    { action: 'link', label: 'Link to a page', keys: `${mod}K`, aria: 'Meta+K Control+K', icon: Link },
    { action: 'h1', label: 'Heading 1', keys: `${mod}⌥1`, aria: 'Meta+Alt+1 Control+Alt+1', text: 'H1' },
    { action: 'h2', label: 'Heading 2', keys: `${mod}⌥2`, aria: 'Meta+Alt+2 Control+Alt+2', text: 'H2' },
    { action: 'h3', label: 'Heading 3', keys: `${mod}⌥3`, aria: 'Meta+Alt+3 Control+Alt+3', text: 'H3' },
  ];
  // Comment on the selection (adr/0048) and ask the chat about it (adr/0050),
  // after a separator of their own.
  const buttons = $derived([
    ...formatButtons,
    ...(canComment ? [{ action: 'comment' as ToolbarAction, label: 'Comment', keys: '', aria: '', icon: MessageSquarePlus }] : []),
    ...(canAsk ? [{ action: 'ask' as ToolbarAction, label: 'Ask the chat about this', keys: '', aria: '', icon: Sparkles }] : []),
  ]);
  const pressed = (action: ToolbarAction): boolean | undefined => {
    switch (action) {
      case 'bold': return ui.bold;
      case 'italic': return ui.italic;
      case 'strike': return ui.strike;
      case 'code': return ui.code;
      case 'h1': return ui.heading === 1;
      case 'h2': return ui.heading === 2;
      case 'h3': return ui.heading === 3;
      default: return undefined;
    }
  };

  let focused = $state(0);
  let row = $state<HTMLDivElement>();

  function onkeydown(e: KeyboardEvent) {
    const all = row ? Array.from(row.querySelectorAll<HTMLButtonElement>('button')) : [];
    const move = (i: number) => {
      focused = (i + all.length) % all.length;
      all[focused]?.focus();
    };
    if (e.key === 'ArrowRight') move(focused + 1);
    else if (e.key === 'ArrowLeft') move(focused - 1);
    else if (e.key === 'Home') move(0);
    else if (e.key === 'End') move(all.length - 1);
    else if (e.key === 'Escape') run('escape');
    else return;
    e.preventDefault();
    e.stopPropagation();
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div
  class="row"
  role="toolbar"
  aria-label="Format"
  tabindex="-1"
  bind:this={row}
  {onkeydown}
  onmousedown={(e) => e.preventDefault()}
>
  {#each buttons as b, i (b.action)}
    {#if i === 5 || i === formatButtons.length}<span class="sep" aria-hidden="true"></span>{/if}
    <button
      type="button"
      class:on={pressed(b.action)}
      tabindex={i === focused ? 0 : -1}
      aria-label={b.label}
      aria-pressed={pressed(b.action)}
      aria-keyshortcuts={b.aria || undefined}
      title={b.keys ? `${b.label} (${b.keys})` : b.label}
      onfocus={() => (focused = i)}
      onclick={() => run(b.action)}
    >
      {#if b.icon}<b.icon />{:else}{b.text}{/if}
    </button>
  {/each}
</div>

<style>
  .row { display: flex; align-items: center; gap: 2px; padding: 3px; }
  button {
    display: grid; place-items: center;
    min-width: 28px; height: 28px; padding: 0 6px;
    border: 0; border-radius: calc(var(--radius) - 2px);
    background: transparent; color: var(--text);
    font: inherit; font-size: var(--step--1); font-weight: 600;
    cursor: pointer;
  }
  button:hover { background: var(--bg-hover); }
  button.on { background: var(--bg-active); color: var(--text); }
  button :global(svg.lucide) { width: 1rem; height: 1rem; }
  .sep { width: 1px; align-self: stretch; margin: 4px 3px; background: var(--border); }
</style>
