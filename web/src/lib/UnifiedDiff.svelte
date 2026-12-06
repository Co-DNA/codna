<script lang="ts">
  import { diffLines } from '$lib/diffLines';

  /** A unified diff, line by line, with added and removed lines coloured. */
  let { unified }: { unified: string } = $props();

  const lines = $derived(diffLines(unified));
</script>

<pre class="diff">{#each lines as line, i (i)}<span
    class:add={line.kind === 'add'}
    class:del={line.kind === 'del'}
    class:hunk={line.kind === 'hunk'}>{line.text}
</span>{/each}</pre>

<style>
  .diff {
    margin: 0;
    padding: var(--space-4);
    background: var(--bg-code);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    overflow-x: auto;
    font-size: var(--step--1);
    line-height: 1.5;
  }
  .diff .add { color: var(--diff-add); background: var(--diff-add-bg); display: block; }
  .diff .del { color: var(--diff-del); background: var(--diff-del-bg); display: block; }
  .diff .hunk { color: var(--text-faint); display: block; }
</style>
