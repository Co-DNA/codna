<script lang="ts">
  import { tagColor } from '$lib/tagColor';
  import X from '@lucide/svelte/icons/x';
  import { slugify } from '$lib/address';

  /** Tags as chips. Enter, comma or Tab adds what was typed, slugified the
   *  way the server will store it; Backspace on an empty box removes the
   *  last chip. */
  let {
    tags = $bindable<string[]>([]),
    label = 'Add a tag',
    placeholder = 'Add a tag…',
    inline = false,
  }: {
    tags?: string[];
    label?: string;
    placeholder?: string;
    /** Without its box: chips in a line of text, the height of the line of
     *  tags a page shows when it is read, so editing it moves nothing. */
    inline?: boolean;
  } = $props();

  let text = $state('');
  let input = $state<HTMLInputElement>();

  function add(raw: string) {
    for (const part of raw.split(',')) {
      const tag = slugify(part);
      if (tag && !tags.includes(tag)) tags = [...tags, tag];
    }
    text = '';
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' || e.key === ',' || (e.key === 'Tab' && text.trim())) {
      e.preventDefault();
      add(text);
    } else if (e.key === 'Backspace' && !text && tags.length) {
      tags = tags.slice(0, -1);
    } else if (e.key === 'Escape' && text) {
      // Clears what was typed; does not cancel the edit around it.
      e.preventDefault();
      e.stopPropagation();
      text = '';
    }
  }

  function onpaste(e: ClipboardEvent) {
    const pasted = e.clipboardData?.getData('text') ?? '';
    if (pasted.includes(',')) {
      e.preventDefault();
      add(pasted);
    }
  }
</script>

<div class="tags" class:inline role="presentation" onclick={() => input?.focus()}>
  {#each tags as tag (tag)}
    <span class="tag chip" style:--tag-bg={tagColor(tag)}>
      {tag}
      <button type="button" class="remove" aria-label="Remove tag {tag}" onclick={() => (tags = tags.filter((t) => t !== tag))}><X /></button>
    </span>
  {/each}
  <input
    bind:this={input}
    bind:value={text}
    {placeholder}
    aria-label={label}
    onkeydown={onkeydown}
    onpaste={onpaste}
    onblur={() => text.trim() && add(text)}
  />
</div>

<style>
  .tags {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-1);
    padding: 0.3rem 0.5rem;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius);
    background: var(--bg-raised);
    cursor: text;
  }
  .tags:focus-within { outline: 2px solid var(--focus); outline-offset: -1px; }
  .tags.inline { padding: 0; border: 0; background: transparent; }
  .tags.inline:focus-within { outline: none; }
  .tags.inline input { font-size: var(--step--1); padding: 0.1rem 0; min-width: 8rem; }
  .chip { display: inline-flex; align-items: center; gap: 0.2em; }
  .remove {
    display: inline-grid; place-items: center;
    width: 1.1rem; height: 1.1rem;
    border: 0; border-radius: 999px; padding: 0;
    background: transparent; color: inherit; cursor: pointer;
  }
  .remove:hover { background: var(--bg-hover); }
  .remove :global(svg.lucide) { width: 0.75rem; height: 0.75rem; }
  input { flex: 1; min-width: 8rem; border: 0; background: transparent; padding: 0.15rem 0.25rem; }
  input:focus { outline: none; }
</style>
