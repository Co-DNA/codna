<script lang="ts">
  import { folderHref } from '$lib/address';
  import { folderName, spaceLabel } from '$lib/spaces';
  import type { Space } from '$lib/types';

  /** Where something lives, one link per folder: "Wiki › engineering ›
   *  runbooks", each folder named in words. The same on a document's page and a folder's, so a place reads
   *  one way everywhere. `here` says the last folder is the page being looked
   *  at, which is then named rather than linked. */
  let { space, path, here = false }: { space: Space; path: string; here?: boolean } = $props();

  const folders = $derived(
    path.split('/').filter(Boolean).map((name, i, all) => ({ name, path: all.slice(0, i + 1).join('/') })),
  );
</script>

<nav class="crumbs" aria-label="Location">
  <a href={folderHref(space)}>{spaceLabel(space)}</a>
  {#each folders as folder, i (folder.path)}
    <span class="sep" aria-hidden="true">/</span>
    {#if here && i === folders.length - 1}
      <span class="here" aria-current="page">{folderName(space, folder.path)}</span>
    {:else}
      <a href={folderHref(space, folder.path)}>{folderName(space, folder.path)}</a>
    {/if}
  {/each}
</nav>

<style>
  /* In the top bar: 14px in the muted text, "/" faint between, no
     underline, a quiet fill on hover. The last folder is the one in reach
     on a phone, where the others are left out. */
  .crumbs { display: flex; align-items: center; gap: 2px; min-width: 0; font-size: var(--step-0); color: var(--text-muted); }
  .crumbs a, .here { padding: 2px 4px; border-radius: var(--radius-sm); color: inherit; text-decoration: none; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .crumbs a:hover { background: var(--bg-hover); color: var(--text); }
  .here { color: var(--text); }
  .sep { color: var(--text-faint); }
  @media (max-width: 599.98px) {
    .crumbs > :not(:last-child) { display: none; }
  }
</style>
