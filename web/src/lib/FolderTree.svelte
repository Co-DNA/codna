<script lang="ts">
  import { untrack } from 'svelte';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import FileText from '@lucide/svelte/icons/file-text';
  import Folder from '@lucide/svelte/icons/folder';
  import FolderOpen from '@lucide/svelte/icons/folder-open';
  import Plus from '@lucide/svelte/icons/plus';
  import FolderTree from '$lib/FolderTree.svelte';
  import { docHref, folderHref, isFolderIntro } from '$lib/address';
  import { folderName } from '$lib/spaces';
  import { tree } from '$lib/tree.svelte';
  import { groupId } from '$lib/tree-keys';
  import { viewAs } from '$lib/viewAs.svelte';
  import type { Space } from '$lib/types';

  /** One folder's contents: its subfolders, each expandable into another of
   *  these, then its documents. A folder's name opens its page; the chevron
   *  beside it only opens it here. `current` is the address of the page being
   *  read and `currentFolder` the path of the folder whose page is open, each
   *  marked so the reader can see where they are.
   *
   *  Each row is an item of the sidebar's tree, walked from the keyboard by
   *  lib/tree-keys.ts: a link, so it opens its page as any link does, at
   *  level `depth + 2` (a space's own row is 1). The chevron is for the
   *  mouse: out of the Tab order and hidden from assistive technology, since
   *  the row itself says whether it is open, and Right and Left open and
   *  close it. It sits over the folder's icon and shows on hover; on a
   *  touch screen, which has no hover, it stands beside the icon.
   *
   *  On hover a + makes a page in that folder (/new?space=&path=), except in
   *  Raw, which takes uploads, not pages. It is for the pointer only, like
   *  the chevron: the New menu makes pages from the keyboard.
   *
   *  The rows carry no aria-selected, which Svelte's check still asks of a
   *  treeitem from ARIA 1.1; ARIA 1.2 does not, and the page being read is
   *  marked aria-current, as in the APG's navigation tree. */
  let {
    space,
    path = '',
    depth = 0,
    current,
    currentFolder,
  }: { space: Space; path?: string; depth?: number; current?: string; currentFolder?: string } = $props();

  const node = $derived(tree.node(space, path));
  const truncated = $derived((node?.documents.length ?? 0) >= 200);
  const canAdd = $derived(space !== 'raw' && !viewAs.agent);
  const newHref = (folder: string) => `/new?${new URLSearchParams({ space, path: folder })}`;
  // A folder's introduction, its index or readme, comes first among its pages.
  const documents = $derived(
    node ? [...node.documents.filter(isFolderIntro), ...node.documents.filter((d) => !isFolderIntro(d))] : [],
  );

  // A folder remembered as open from before a reload has no contents yet;
  // being on screen is what asks for them.
  $effect(() => {
    if (!tree.node(space, path)) untrack(() => tree.load(space, path));
  });

  /** A name cut short by the sidebar's width is shown whole on hover; one
   *  that fits gets no tooltip repeating it. */
  function fullName(e: PointerEvent) {
    const row = e.currentTarget as HTMLElement;
    const name = row.querySelector<HTMLElement>('.name');
    if (!name) return;
    if (name.scrollWidth > name.clientWidth) row.title = name.textContent ?? '';
    else row.removeAttribute('title');
  }
</script>

{#if node}
  <!-- There while it loads too: the folder's row owns it by id. -->
  <ul class="tree" role="group" id={groupId(space, path)}>
    {#if node.loading && !node.loaded}
      <li class="row state faint small" role="none" style="--depth: {depth}">Loading…</li>
    {:else if node.error}
      <li class="row state faint small" role="none" style="--depth: {depth}">Could not load this folder.</li>
    {:else}
      {#each node.folders as f (f.path)}
        {@const open = tree.isExpanded(space, f.path)}
        {@const name = folderName(space, f.path)}
        <li role="none">
          <div class="row folder" style="--depth: {depth}" class:here={f.path === currentFolder}>
            <button class="chev" class:open tabindex="-1" aria-hidden="true" aria-label="{open ? 'Collapse' : 'Expand'} {name}" onclick={() => tree.toggle(space, f.path)}>
              <ChevronRight />
            </button>
            <!-- svelte-ignore a11y_role_has_required_aria_props -->
            <a
              class="label"
              role="treeitem"
              tabindex="-1"
              aria-level={depth + 2}
              aria-expanded={open}
              aria-owns={open ? groupId(space, f.path) : undefined}
              aria-label={name}
              aria-current={f.path === currentFolder ? 'page' : undefined}
              data-space={space}
              data-path={f.path}
              href={folderHref(space, f.path)}
              onpointerenter={fullName}
            >
              <span class="slot">{#if open}<FolderOpen />{:else}<Folder />{/if}</span>
              <span class="name">{name}</span>
            </a>
            {#if canAdd}
              <a class="add" href={newHref(f.path)} tabindex="-1" aria-hidden="true" title="New page in {name}"><Plus /></a>
            {/if}
          </div>
          {#if open}
            <FolderTree {space} path={f.path} depth={depth + 1} {current} {currentFolder} />
          {/if}
        </li>
      {/each}
      {#each documents as d (d.id)}
        <li role="none">
          <!-- svelte-ignore a11y_role_has_required_aria_props -->
          <a
            class="row doc"
            role="treeitem"
            tabindex="-1"
            aria-level={depth + 2}
            aria-current={d.address === current ? 'page' : undefined}
            style="--depth: {depth}"
            href={docHref(d.address)}
            onpointerenter={fullName}
          >
            <span class="slot"><FileText /></span>
            <span class="name">{d.title}</span>
          </a>
        </li>
      {/each}
      {#if truncated}
        <li role="none">
          <!-- svelte-ignore a11y_role_has_required_aria_props -->
          <a class="row doc faint" role="treeitem" tabindex="-1" aria-level={depth + 2} style="--depth: {depth}" href={folderHref(space, path)}>
            <span class="name">Browse all…</span>
          </a>
        </li>
      {/if}
      {#if node.folders.length === 0 && node.documents.length === 0}
        <li class="row state faint small" role="none" style="--depth: {depth}">Empty</li>
      {/if}
    {/if}
  </ul>
{/if}

<style>
  .tree { list-style: none; margin: 0; padding: 0; }
  /* 30px rows, 12px further in for each level. A folder's chevron sits over
     its icon, so its pages line up under its icon, as a folder's own folders
     do. */
  .row {
    --indent: calc(8px + (var(--depth) + 1) * 12px);
    position: relative;
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    height: 30px;
    padding: 0 8px 0 var(--indent);
    border: 0;
    border-radius: var(--radius);
    background: transparent;
    color: var(--text-muted);
    font-size: var(--step-0);
    font-weight: 500;
    text-align: left;
    text-decoration: none;
  }
  .row:hover { background: var(--bg-hover); }
  .state { margin: 0; font-weight: 400; }
  .state:hover { background: transparent; }
  .slot { position: relative; display: grid; place-items: center; flex: none; width: 18px; height: 18px; transition: opacity 0.1s; }
  .slot :global(svg.lucide) { width: 16px; height: 16px; color: var(--text-faint); }
  .chev {
    position: absolute; left: var(--indent); top: 6px; z-index: 1;
    display: grid; place-items: center;
    width: 18px; height: 18px; padding: 0;
    border: 0; border-radius: var(--radius-sm); background: transparent;
    color: var(--text-muted); cursor: pointer;
    opacity: 0; transition: opacity 0.1s;
  }
  .chev:hover { color: var(--text); background: var(--bg-hover); }
  .chev :global(svg.lucide) { width: 14px; height: 14px; transition: rotate 0.1s; }
  .chev.open :global(svg.lucide) { rotate: 90deg; }
  .folder:is(:hover, :focus-within) .chev { opacity: 1; }
  .folder:is(:hover, :focus-within) .slot { opacity: 0; }
  .label {
    display: flex; align-items: center; gap: 8px; flex: 1; min-width: 0;
    align-self: stretch; color: inherit; text-decoration: none;
  }
  .add {
    display: grid; place-items: center; flex: none;
    width: 22px; height: 22px; margin-right: -4px;
    border-radius: var(--radius-sm); color: var(--text-muted);
    opacity: 0; transition: opacity 0.1s;
  }
  .add:hover { background: var(--bg-hover); color: var(--text); }
  .add :global(svg.lucide) { width: 16px; height: 16px; }
  .row:hover .add { opacity: 1; }
  /* A row reached from the keyboard scrolls into view with room for its
     focus ring, which the sidebar's scrolling region would otherwise cut. */
  .label, .doc { scroll-margin-block: var(--space-1); }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; flex: 1; }
  /* Where you are: a fill unlike hover's, the text bolder, and the ink bar. */
  .folder.here, .doc[aria-current="page"] { background: var(--bg-active); color: var(--text); font-weight: 600; }
  .folder.here .slot :global(svg.lucide), .doc[aria-current="page"] .slot :global(svg.lucide) { color: var(--text-muted); }
  /* Inside the row, so the sidebar's edge does not cut the ring. */
  .label:focus-visible, .doc:focus-visible { outline-offset: -2px; }

  /* No hover on a touch screen: the chevron stands beside the icon and the
     + always shows, with a little more room for a finger. */
  @media (hover: none) {
    .row { --indent: calc(8px + (var(--depth) + 1) * 14px); }
    .chev { position: static; opacity: 1; width: 22px; height: 22px; margin-right: -4px; }
    .folder .slot { opacity: 1; }
    .doc, .state { padding-left: calc(var(--indent) + 26px); }
    .add { opacity: 1; }
  }
</style>
