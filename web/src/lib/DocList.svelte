<script lang="ts">
  import type { Snippet } from 'svelte';
  import Archive from '@lucide/svelte/icons/archive';
  import FileOutput from '@lucide/svelte/icons/file-output';
  import FileText from '@lucide/svelte/icons/file-text';
  import Lock from '@lucide/svelte/icons/lock';
  import { tagColor } from '$lib/tagColor';
  import { checkLine } from '$lib/checks';
  import EmptyState from '$lib/EmptyState.svelte';
  import { docHref } from '$lib/address';
  import { placeOf, placeWithin, spaceLabel } from '$lib/spaces';
  import { dateTime, relativeTime } from '$lib/time';
  import type { Doc, Space } from '$lib/types';

  /** Rows of documents, each the list row every screen uses (app.css,
   *  "lists"): the page's tile, its title, one line saying where it is and
   *  how it begins, then its tags and when it changed. The tags come before
   *  the time, so the times line up down the right edge whatever a row is
   *  tagged. The whole row opens the page; its tags and Restore are its
   *  own. Deleted ones, when a
   *  listing asks for them, say so and offer Restore to whoever may.
   *  `within` is the folder the listing is of: its rows leave out what every
   *  one of them shares, the space and the folders down to it, and say only
   *  where below it each lives. */
  let {
    documents,
    empty = 'Nothing here',
    hint,
    action,
    onrestore,
    within,
  }: {
    documents: Doc[];
    empty?: string;
    hint?: string;
    action?: Snippet;
    onrestore?: (doc: Doc) => void;
    within?: { space: Space; path: string };
  } = $props();

  /** A page, a source as it arrived, or something made for a task. */
  const KIND_ICON = { wiki: FileText, raw: Archive, output: FileOutput } as const;
  /** A row shows this many tags; the rest are counted, and named on hover. */
  const TAGS_SHOWN = 3;

  const placeOfRow = (doc: Doc) =>
    within && doc.space === within.space ? placeWithin(doc.address, within.path) : placeOf(doc.address);
</script>

{#if documents.length === 0}
  <EmptyState icon={FileText} title={empty} {hint}>
    {#if action}{@render action()}{/if}
  </EmptyState>
{:else}
  <ul class="list-rows">
    {#each documents as doc (doc.id)}
      {@const place = placeOfRow(doc)}
      {@const Icon = KIND_ICON[doc.space] ?? FileText}
      <li class="list-row" class:gone={Boolean(doc.deleted_at)}>
        <a class="list-row-main" href={docHref(doc.address)}>
          <span class="list-row-icon" aria-hidden="true"><Icon /></span>
          <span class="list-row-text">
            <span class="list-row-head">
              <span class="list-row-title">{doc.title}</span>
              {#if !within || doc.space !== within.space}
                <span class="space-badge space-{doc.space}">{spaceLabel(doc.space)}</span>
              {/if}
              {#if doc.deleted_at}
                <span class="tag">in Trash</span>
              {:else}
                {#if doc.status !== 'active'}<span class="tag">{doc.status}</span>{/if}
                <!-- A wiki page found wrong, or whose check ran out (adr/0056):
                     the exceptions worth seeing before opening it. -->
                {#if doc.check?.state === 'outdated'}
                  <span class="tag check-outdated" title={checkLine(doc.check)}>outdated</span>
                {:else if doc.check?.state === 'expired'}
                  <span class="tag" title={checkLine(doc.check)}>check ran out</span>
                {/if}
                <!-- Private is the exception worth seeing in a list: a page
                     written and never shared, which colleagues and their
                     agents cannot find. -->
                {#if doc.sharing && !doc.sharing.everyone && doc.sharing.grants === 0}
                  <span class="private faint small" title="Nobody else can see it until you share it"><Lock /> <span class="words">Only you</span></span>
                {/if}
              {/if}
            </span>
            {#if place || doc.excerpt}
              <span class="list-row-sub">
                {#if place}<span class="place">{place}</span>{/if}{#if place && doc.excerpt}<span aria-hidden="true">{' · '}</span>{/if}{doc.excerpt ?? ''}
              </span>
            {/if}
          </span>
        </a>
        {#if !doc.deleted_at && doc.tags.length}
          <!-- Outside the row's link, so each tag is its own. -->
          <span class="list-row-acts wide">
            {#each doc.tags.slice(0, TAGS_SHOWN) as tag (tag)}
              <a class="tag" style:--tag-bg={tagColor(tag)} href="/browse?space={doc.space}&tags={encodeURIComponent(tag)}">{tag}</a>
            {/each}
            {#if doc.tags.length > TAGS_SHOWN}
              <span class="faint small" title={doc.tags.slice(TAGS_SHOWN).join(', ')}>+{doc.tags.length - TAGS_SHOWN}</span>
            {/if}
          </span>
        {/if}
        <span class="list-row-when">
          {#if doc.deleted_at}
            deleted <time datetime={doc.deleted_at} title={dateTime(doc.deleted_at)}>{relativeTime(doc.deleted_at)}</time>
          {:else}
            <span class="sr-only">updated</span>
            <time datetime={doc.updated_at} title="Updated {dateTime(doc.updated_at)}">{relativeTime(doc.updated_at)}</time>
          {/if}
        </span>
        {#if doc.deleted_at && onrestore && doc.access.can_restore}
          <span class="list-row-acts">
            <button class="btn btn-quiet" onclick={() => onrestore(doc)}>Restore</button>
          </span>
        {/if}
      </li>
    {/each}
  </ul>
{/if}

<style>
  .gone .list-row-title { color: var(--text-muted); text-decoration: line-through; text-decoration-color: var(--border-strong); }
  .private { display: inline-flex; align-items: center; gap: 0.25em; white-space: nowrap; }
  .private :global(svg.lucide) { width: 0.9em; height: 0.9em; }
  .place { color: var(--text-faint); }
  /* On a narrow row the title needs the room: the lock stands alone, and
     still says what it means to a screen reader and on hover. */
  @container list-rows (max-width: 34rem) {
    .private .words { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; }
  }
  .check-outdated { color: var(--danger); }
</style>
