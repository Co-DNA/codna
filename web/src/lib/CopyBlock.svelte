<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import Copy from '@lucide/svelte/icons/copy';
  import { toast } from '$lib/toast.svelte';

  /** Something to copy whole -- an address, a command -- shown as it will be
   *  pasted. The clipboard needs a secure page; where there is none, the text
   *  is selected instead, ready for ⌘C. */
  let {
    value,
    label = 'Copy',
    command = false,
  }: {
    value: string;
    label?: string;
    /** A command line: it wraps between words, so no option is ever split
     *  across two lines ("--" / "client-secret"). */
    command?: boolean;
  } = $props();

  let code = $state<HTMLElement>();
  let copied = $state(false);
  const short = $derived(value.length > 48 ? value.slice(0, 48) + '…' : value);

  // A browser may break a line after any hyphen, which in a command splits an
  // option in two. A short word with a hyphen is kept whole; a long one, such
  // as a key, still breaks where it must rather than run out of the box.
  const keepWhole = (word: string) => word.includes('-') && word.length <= 24;

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      copied = true;
      setTimeout(() => (copied = false), 2000);
    } catch {
      if (code) {
        const range = document.createRange();
        range.selectNodeContents(code);
        const selection = window.getSelection();
        selection?.removeAllRanges();
        selection?.addRange(range);
      }
      toast.info('Selected: press ⌘C or Ctrl+C to copy');
    }
  }
</script>

<div class="copy">
  <code bind:this={code}>{#if command}{#each value.split(' ') as word, i (i)}{#if i > 0}{' '}{/if}{#if keepWhole(word)}<span class="word">{word}</span>{:else}{word}{/if}{/each}{:else}{value}{/if}</code>
  <!-- Named for what it copies, since a page may have several; the name says
       when it has, and the live region tells a screen reader the same. -->
  <button class="btn" type="button" onclick={copy} aria-label="{copied ? 'Copied' : label}: {short}">
    {#if copied}<Check /> Copied{:else}<Copy /> {label}{/if}
  </button>
  <span class="sr-only" aria-live="polite">{copied ? 'Copied to the clipboard' : ''}</span>
</div>

<style>
  /* The button goes under the text when there is no room beside it, as on a
     phone, rather than squeezing a command into a column a word wide. */
  .copy { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: flex-start; }
  code {
    flex: 1 1 16rem;
    min-width: 0;
    padding: var(--space-2) var(--space-3);
    background: var(--bg-code);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    font-size: var(--step--1);
    overflow-wrap: anywhere;
    user-select: all;
  }
  .word { white-space: nowrap; }
</style>
