<script lang="ts">
  /** What an AI suggested for this page and waits for someone's answer, in
   *  the top bar: the strand, a dot, and how many. It opens the suggestions.
   *  Shown only when something waits, and only to someone who can answer. */
  let {
    count,
    expanded = false,
    controls,
    onclick,
  }: { count: number; expanded?: boolean; controls?: string; onclick: () => void } = $props();
  const long = $derived(`${count} suggested ${count === 1 ? 'edit' : 'edits'}`);
  const short = $derived(`${count} ${count === 1 ? 'edit' : 'edits'}`);
</script>

<button class="pill" type="button" aria-expanded={expanded} aria-controls={controls} aria-label={long} {onclick}>
  <span class="dot" aria-hidden="true"></span>
  <span class="long" aria-hidden="true">{long}</span>
  <span class="short" aria-hidden="true">{short}</span>
</button>

<style>
  .pill {
    display: inline-flex; align-items: center; gap: 6px;
    height: 26px; padding: 0 10px;
    border: 1px solid transparent; border-radius: 999px;
    background: var(--strand-bg); color: var(--strand);
    font: inherit; font-size: var(--step--1); font-weight: 500;
    cursor: pointer; white-space: nowrap;
  }
  .pill:hover { color: var(--strand-hover); }
  .pill[aria-expanded="true"] { border-color: color-mix(in srgb, var(--strand) 35%, transparent); }
  .dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
  .short { display: none; }
  @media (max-width: 599.98px) {
    .long { display: none; }
    .short { display: inline; }
  }
  @media (forced-colors: active) {
    .pill { border-color: ButtonText; }
    .dot { background: ButtonText; }
  }
</style>
