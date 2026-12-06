<script lang="ts" generics="T extends string">
  /** A filter over a list, one choice on at a time: a sunken track, and the
   *  chosen one raised on it. It filters what is already on the page and
   *  switches no panels, so it is a group of toggle buttons (aria-pressed),
   *  not tabs. One Tab stop: the arrow keys, Home and End move within it,
   *  and Enter or Space chooses. */
  let {
    label,
    options,
    value,
    onchange,
  }: {
    /** What the choices are of, for a screen reader: "Show", "Status". */
    label: string;
    options: readonly { value: T; label: string }[];
    value: T;
    onchange: (value: T) => void;
  } = $props();

  function onkeydown(e: KeyboardEvent) {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    const button = e.currentTarget as HTMLButtonElement;
    const buttons = [...(button.parentElement?.querySelectorAll<HTMLButtonElement>('button') ?? [])];
    const at = buttons.indexOf(button);
    if (at < 0) return;
    const to =
      e.key === 'ArrowRight' ? (at + 1) % buttons.length
      : e.key === 'ArrowLeft' ? (at - 1 + buttons.length) % buttons.length
      : e.key === 'Home' ? 0
      : e.key === 'End' ? buttons.length - 1
      : -1;
    if (to < 0) return;
    e.preventDefault();
    buttons[to].focus();
  }
</script>

<div class="seg" role="group" aria-label={label}>
  {#each options as o (o.value)}
    <button type="button" aria-pressed={o.value === value} tabindex={o.value === value ? 0 : -1} onclick={() => onchange(o.value)} {onkeydown}>
      {o.label}
    </button>
  {/each}
</div>

<style>
  .seg {
    display: inline-flex;
    max-width: 100%;
    padding: 2px;
    border-radius: calc(var(--radius) + 2px);
    background: var(--bg-sunken);
    box-shadow: inset 0 0 0 1px var(--border);
  }
  button {
    flex: none;
    height: calc(var(--control-h) - 4px);
    padding: 0 12px;
    border: 1px solid transparent;
    border-radius: var(--radius);
    background: transparent;
    color: var(--text-muted);
    font: inherit;
    font-size: var(--step--1);
    font-weight: 500;
    white-space: nowrap;
    cursor: pointer;
    transition: color var(--dur-2), background var(--dur-2), box-shadow var(--dur-2);
  }
  button:hover { color: var(--text); }
  button[aria-pressed='true'] { background: var(--bg-raised); box-shadow: var(--shadow-sm); color: var(--text); }
  /* Inside the button, so the track never cuts the ring. */
  button:focus-visible { outline-offset: -2px; }
  /* On a phone the choices sit closer, and a set still too long scrolls
     within its track instead of widening the page. */
  @media (max-width: 599px) {
    .seg { overflow-x: auto; scrollbar-width: none; }
    button { padding: 0 8px; }
  }
  @media (forced-colors: active) {
    button[aria-pressed='true'] { border-color: Highlight; }
  }
</style>
