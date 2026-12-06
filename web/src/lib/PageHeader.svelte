<script lang="ts">
  import type { Snippet } from 'svelte';

  /** The top of a screen that lists things: its name, one line saying what
   *  the screen is for, and at the right the one thing it is for making
   *  ("New automation"), with any second action beside it as a second
   *  button. One component, so every list screen starts the same way. */
  let {
    title,
    description,
    children,
    actions,
  }: {
    title: string;
    /** The line under the title, as plain words. */
    description?: string;
    /** The same line when it needs a link in it. */
    children?: Snippet;
    /** Second and quiet buttons first, the primary one last. */
    actions?: Snippet;
  } = $props();
</script>

<!-- Read in this order, title, line, actions; drawn with the actions on the
     title's row, so the line has the row under it to itself and stays one
     line however many buttons a screen has. -->
<header class="page-head">
  <h1 class="page-title-sm">{title}</h1>
  {#if children}
    <p><span>{@render children()}</span></p>
  {:else if description}
    <p><span>{description}</span></p>
  {/if}
  {#if actions}<div class="actions">{@render actions()}</div>{/if}
</header>

<style>
  .page-head { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-1) var(--space-4); }
  /* 24px at 600: the list screens' title, lighter than a form's. */
  h1 { flex: 1 1 12rem; min-width: 0; font-weight: 600; overflow-wrap: anywhere; }
  .actions { order: 1; display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: var(--space-2); }
  /* The line is a row of its own, as wide as the header, so it never sits
     beside a title that has no buttons; its words keep the measure. */
  p { order: 2; flex: 0 0 100%; margin: 0; color: var(--text-muted); }
  p > span { display: block; max-width: var(--measure); }
  /* On a phone the buttons take a row of their own, under the line. */
  @media (max-width: 599px) {
    .page-head { row-gap: var(--space-2); }
    .actions { order: 3; flex-basis: 100%; justify-content: flex-start; }
  }
</style>
