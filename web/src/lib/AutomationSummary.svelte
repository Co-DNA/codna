<script lang="ts">
  import { firesWords, runWords, scopeWords } from '$lib/automationWords';
  import { dateTime } from '$lib/time';
  import type { Automation } from '$lib/types';

  /** What fires an automation, on what, and when it last ran or runs next,
   *  on its own page. Its row on a list says the same in one line, from the
   *  same words (lib/automationWords.ts). */
  let { automation: a }: { automation: Automation } = $props();

  const fires = $derived(firesWords(a));
  const scope = $derived(scopeWords(a));
  const when = $derived(runWords(a));
</script>

<p class="small muted">
  <span class="kind">{a.kind}</span>
  {fires}
  {#if scope}<span class="faint"> · {scope}</span>{/if}
</p>
{#if when}
  <p class="faint small">{when.label} <time datetime={when.at} title={dateTime(when.at)}>{when.text}</time></p>
{/if}

<style>
  p { margin: 0.15rem 0; }
  .kind {
    display: inline-block; font-size: var(--step--2); font-weight: 500;
    background: var(--bg-code); border-radius: 4px; padding: 0.1rem 0.35rem; margin-right: 0.4rem;
  }
  .kind::first-letter { text-transform: uppercase; }
</style>
