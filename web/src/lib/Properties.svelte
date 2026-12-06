<script lang="ts">
  import Braces from '@lucide/svelte/icons/braces';
  import Calendar from '@lucide/svelte/icons/calendar';
  import Check from '@lucide/svelte/icons/check';
  import Globe from '@lucide/svelte/icons/globe';
  import Hash from '@lucide/svelte/icons/hash';
  import Link from '@lucide/svelte/icons/link';
  import List from '@lucide/svelte/icons/list';
  import Mail from '@lucide/svelte/icons/mail';
  import SquareCheck from '@lucide/svelte/icons/square-check';
  import Type from '@lucide/svelte/icons/type';
  import { propertyRows, type PropertyKind, type ShownValue } from './properties';
  import { tagColor } from './tagColor';

  /* A page's frontmatter above its text, a row a key, as Notion lists a
   * page's properties (docs/adr/0049). Reading draws it, and so does the
   * editor until the cursor goes into the block, from this same component,
   * so opening the editor moves nothing. In the editor a row is a place to
   * click: it opens the block at that key (`pickable`). */
  let { frontmatter, space, address, pickable = false }: {
    frontmatter?: Record<string, unknown>;
    space: string;
    address: string;
    pickable?: boolean;
  } = $props();

  const rows = $derived(propertyRows(frontmatter, space, address));

  const ICONS: Record<PropertyKind, typeof Type> = {
    text: Type, link: Link, url: Globe, email: Mail, date: Calendar, number: Hash, check: SquareCheck, list: List, object: Braces,
  };

  const textOf = (v: ShownValue) => ('text' in v ? v.text : v.html.replace(/<[^>]+>/g, ''));
</script>

{#if rows.length > 0}
  <div class="properties-block">
    <dl class="properties" class:pickable aria-label="Properties">
      {#each rows as row (row.key)}
        {@const Icon = ICONS[row.kind]}
        <div class="row" data-key={row.key}>
          <dt title={row.key}><Icon class="kind" aria-hidden="true" /><span class="label">{row.label}</span></dt>
          <dd data-kind={row.kind}>
            {#if row.kind === 'check'}
              <span class="box" class:on={row.checked} aria-hidden="true">{#if row.checked}<Check />{/if}</span><span class="sr-only">{textOf(row.value)}</span>
            {:else if row.kind === 'list' && row.items}
              {#each row.items as item, i (i)}<span class="tag" style:--tag-bg={tagColor(textOf(item))}>{#if 'html' in item}{@html item.html}{:else}{item.text}{/if}</span>{/each}
            {:else if row.kind === 'date'}
              <time datetime={row.written} title={row.written}>{textOf(row.value)}</time>
            {:else if 'html' in row.value}
              {@html row.value.html}
            {:else}
              {row.value.text}
            {/if}
          </dd>
        </div>
      {/each}
    </dl>
  </div>
{/if}

<style>
  /* Its own spacing in padding, never margin: in the editor it is a block
     CodeMirror measures, and a margin there would go unmeasured. */
  .properties-block {
    padding-bottom: var(--space-5);
    white-space: normal;
    word-break: normal;
    overflow-wrap: normal;
    font-family: var(--font-sans);
  }
  .properties {
    margin: 0;
    padding-bottom: var(--space-3);
    border-bottom: 1px solid var(--border);
    font-size: var(--step-0);
    line-height: 1.5;
  }
  /* A row: the key in a column of its own, faint, its icon before it; the
     value beside it in the page's ink. */
  .row {
    display: flex;
    align-items: flex-start;
    gap: var(--space-2);
    padding: 0.3125rem 0;
  }
  dt {
    flex: 0 0 clamp(7.5rem, 32%, 11rem);
    display: flex;
    align-items: center;
    gap: 0.375rem;
    min-width: 0;
    color: var(--text-muted);
  }
  dt :global(.kind) { flex: none; width: 15px; height: 15px; color: var(--text-faint); stroke-width: 1.75; }
  .label { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  dd {
    flex: 1 1 auto;
    min-width: 0;
    margin: 0;
    color: var(--text);
    overflow-wrap: anywhere;
  }
  dd[data-kind='number'] { font-variant-numeric: tabular-nums; }
  dd :global(code) { font-family: var(--font-mono); font-size: 0.9em; padding: 0.05em 0.3em; border-radius: var(--radius-sm); background: var(--code-inline-bg); }
  /* A list, as tags are drawn. */
  dd[data-kind='list'] { display: flex; flex-wrap: wrap; gap: 0.25rem; padding-top: 1px; }
  dd[data-kind='list'] .tag { max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
  /* Yes or no, as a box ticked or not. */
  .box {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    height: 16px;
    margin-top: 2px;
    vertical-align: top;
    border: 1.5px solid var(--border-strong);
    border-radius: 4px;
  }
  .box.on { border-color: var(--accent); background: var(--accent); color: var(--on-accent); }
  .box :global(svg) { width: 12px; height: 12px; stroke-width: 3; }
  /* In the editor, a row is where a click opens the block at its key. */
  .pickable .row { margin: 0 -0.375rem; padding-inline: 0.375rem; border-radius: var(--radius-sm); cursor: text; }
  .pickable .row:hover { background: var(--bg-hover); }
  @media (max-width: 599.98px) {
    dt { flex-basis: 40%; }
  }
</style>
