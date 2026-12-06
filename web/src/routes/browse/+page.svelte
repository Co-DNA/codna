<script lang="ts">
  import { tagColor } from '$lib/tagColor';
  import { pageTitle } from '$lib/title';
  import { untrack } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import BookOpen from '@lucide/svelte/icons/book-open';
  import Folder from '@lucide/svelte/icons/folder';
  import FolderPlus from '@lucide/svelte/icons/folder-plus';
  import Plus from '@lucide/svelte/icons/plus';
  import Search from '@lucide/svelte/icons/search';
  import X from '@lucide/svelte/icons/x';
  import Crumbs from '$lib/Crumbs.svelte';
  import { usePagebar } from '$lib/pagebar.svelte';
  import DocList from '$lib/DocList.svelte';
  import FolderShareDialog from '$lib/FolderShareDialog.svelte';
  import Loading from '$lib/Loading.svelte';
  import PageHeader from '$lib/PageHeader.svelte';
  import Segmented from '$lib/Segmented.svelte';
  import { api } from '$lib/api';
  import { docHref, folderHref, isFolderIntro, normalizePath } from '$lib/address';
  import { listKeys } from '$lib/listKeys';
  import { newFolder } from '$lib/newFolder.svelte';
  import { live } from '$lib/live';
  import { toast } from '$lib/toast.svelte';
  import { SPACE_INFO, folderName, placeName, spaceLabel } from '$lib/spaces';
  import { tree } from '$lib/tree.svelte';
  import { viewAs } from '$lib/viewAs.svelte';
  import type { Doc, DocumentStatus, Space } from '$lib/types';
  import FolderGaps from '$lib/FolderGaps.svelte';

  // A folder's page, or a space's (its top folder): what the folder holds,
  // as the sidebar shows it -- its introduction, its folders, then the pages
  // directly in it, folders and pages alike as rows. Everything beneath it
  // at once is one switch away, and is what a tag or the trash lists. With
  // no space, every document.

  let documents = $state<Doc[]>([]);
  let loading = $state(true);
  let more = $state(false);
  let hasMore = $state(false);
  let error = $state<string | null>(null);

  const space = $derived((page.url.searchParams.get('space') ?? undefined) as Space | undefined);
  const path = $derived(normalizePath(page.url.searchParams.get('path') ?? ''));
  const tags = $derived((page.url.searchParams.get('tags') ?? '').split(',').filter(Boolean));
  const limit = $derived(Math.min(200, Math.max(1, Number(page.url.searchParams.get('limit')) || 50)));
  // One filter covers both: a status, or the deleted listing, which is its
  // own thing (tombstones have no status worth filtering by).
  const deleted = $derived(page.url.searchParams.get('deleted') === '1');
  const status = $derived.by(() => {
    const v = page.url.searchParams.get('status');
    return v === 'draft' || v === 'active' || v === 'archived' ? (v as DocumentStatus) : undefined;
  });
  type Chip = 'all' | 'draft' | 'active' | 'archived' | 'deleted';
  const chips: { value: Chip; label: string; params: Record<string, string | undefined> }[] = [
    { value: 'all', label: 'All', params: { status: undefined, deleted: undefined } },
    { value: 'draft', label: 'Draft', params: { status: 'draft', deleted: undefined } },
    { value: 'active', label: 'Active', params: { status: 'active', deleted: undefined } },
    { value: 'archived', label: 'Archived', params: { status: 'archived', deleted: undefined } },
    { value: 'deleted', label: 'Trash', params: { status: undefined, deleted: '1' } },
  ];
  const chip = $derived<Chip>(deleted ? 'deleted' : (status ?? 'all'));

  // Everything beneath the folder, or only what is directly in it. Raw is
  // filed by when things arrived, so its own page starts with all of it,
  // newest first, rather than a folder for the year.
  const allParam = $derived(page.url.searchParams.get('all'));
  const rawTop = $derived(space === 'raw' && !path);
  const everything = $derived(allParam === '1' || (allParam === null && rawTop));
  const beneath = $derived(!space || everything || tags.length > 0 || deleted);
  // A folder's own pages read like a folder, by name; everything beneath it,
  // and anything in Raw, like a feed, newest first.
  const sort = $derived.by((): 'updated' | 'title' => {
    const v = page.url.searchParams.get('sort');
    if (v === 'title' || v === 'updated') return v;
    return beneath || space === 'raw' ? 'updated' : 'title';
  });

  // The folder's subfolders and its introduction come from the tree, which
  // the sidebar shares: one request for both, cached.
  $effect(() => {
    const s = space;
    const p = path;
    if (s) untrack(() => void tree.load(s, p));
  });
  const node = $derived(space ? tree.node(space, path) : undefined);
  const folders = $derived(node?.folders ?? []);
  const intro = $derived(node?.documents.find(isFolderIntro));
  const showFolders = $derived(folders.length > 0 && !deleted && tags.length === 0);
  const showIntro = $derived(Boolean(intro) && !deleted && tags.length === 0 && !status);
  // Introduced above, it is not listed again among the folder's own pages.
  const listed = $derived(!beneath && showIntro && intro ? documents.filter((d) => d.id !== intro.id) : documents);

  /** The listing this page shows: `n` rows from `offset`. */
  const query = (n: number, offset: number) => ({
    space, path: path || undefined, exact: space && !beneath ? true : undefined,
    tags: tags.join(',') || undefined, sort, limit: n, offset, status, deleted,
  });

  let seq = 0;
  async function load(reset: boolean) {
    const mine = ++seq;
    const offset = reset ? 0 : documents.length;
    if (reset) loading = true;
    else more = true;
    error = null;
    try {
      const r = await api.list(query(limit, offset));
      if (mine !== seq) return;
      documents = reset ? r.documents : [...documents, ...r.documents];
      hasMore = r.documents.length === limit;
    } catch (err) {
      if (mine === seq) error = err instanceof Error ? err.message : String(err);
    } finally {
      if (mine === seq) {
        loading = false;
        more = false;
      }
    }
  }

  $effect(() => {
    // Every parameter is read here, so any change reloads from the top.
    void [space, path, tags.join(','), sort, limit, status, deleted, beneath];
    load(true);
  });

  // Something this person can see changed while the folder is open
  // (lib/live.ts): its pages are fetched again in place -- as many as are
  // shown, up to one request's worth, the rest kept -- with no loading state.
  // Not while a load is out, which brings the news itself.
  async function refresh() {
    if (loading || more) return;
    const mine = ++seq;
    const shown = documents.length;
    const n = Math.min(200, Math.max(limit, shown));
    try {
      const r = await api.list(query(n, 0));
      if (mine !== seq) return;
      const fresh = new Set(r.documents.map((d) => d.id));
      documents = [...r.documents, ...documents.slice(n).filter((d) => !fresh.has(d.id))];
      if (shown <= n) hasMore = r.documents.length === n;
      error = null;
    } catch {
      // Keeps what it shows; the next change tries again.
    }
  }
  $effect(() =>
    live.subscribe(() => {
      void refresh();
      // The folders come from the tree, which looks again at what is open
      // in the sidebar; this folder, if closed there, is looked at here.
      if (space && path && !tree.isExpanded(space, path)) void tree.load(space, path, true);
    }),
  );

  async function restore(doc: Doc) {
    try {
      await api.restore(doc.id);
      documents = documents.filter((d) => d.id !== doc.id);
      tree.invalidate(doc.space);
      toast.success(`Restored “${doc.title}”`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  /** A link to this page with some parameters changed. */
  function href(changes: Record<string, string | undefined>): string {
    const params = new URLSearchParams(page.url.searchParams);
    for (const [k, v] of Object.entries(changes)) {
      if (v === undefined || v === '') params.delete(k);
      else params.set(k, v);
    }
    const q = params.toString();
    return q ? `/browse?${q}` : '/browse';
  }
  const withTag = (t: string) => href({ tags: [...tags, t].join(',') });
  const withoutTag = (t: string) => href({ tags: tags.filter((x) => x !== t).join(',') });
  const choose = (key: Chip) => goto(href(chips.find((c) => c.value === key)!.params), { keepFocus: true, noScroll: true });

  // Tags seen among the rows loaded so far, most common first: a cheap way
  // to narrow a folder without a facets endpoint.
  const seenTags = $derived.by(() => {
    const counts = new Map<string, number>();
    for (const d of documents) for (const t of d.tags) if (!tags.includes(t)) counts.set(t, (counts.get(t) ?? 0) + 1);
    return [...counts.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).slice(0, 12);
  });

  const name = $derived(space ? folderName(space, path) : '');
  const heading = $derived(path ? name : space ? spaceLabel(space) : 'All documents');
  // The line under the title: what a space is for, or where a folder is.
  const what = $derived.by(() => {
    if (!space) return 'Every page you can see, in every space.';
    if (!path) return SPACE_INFO[space]?.description;
    const above = path.split('/').slice(0, -1).join('/');
    return `A folder in ${[spaceLabel(space), above ? placeName(space, above) : ''].filter(Boolean).join(' › ')}.`;
  });
  // One level up, for Alt+↑: a folder's parent, or its space. A space has
  // nothing above it.
  const up = $derived(space && path ? folderHref(space, path.split('/').slice(0, -1).join('/')) : undefined);
  const searchHere = $derived(`/search?${new URLSearchParams({ ...(space ? { space } : {}), ...(path ? { path } : {}) })}`);
  const pages = (n: number) => `${n} ${n === 1 ? 'page' : 'pages'}`;

  // Sharing the folder: the person's own pages in it, now and later.
  let sharing = $state(false);
  let shareButton = $state<HTMLButtonElement>();

  // Where this folder is, in the layout's top bar.
  usePagebar({ crumbs: barCrumbs });
</script>

{#snippet barCrumbs()}
  {#if space && path}<Crumbs {space} {path} here />{/if}
{/snippet}

<svelte:head><title>{pageTitle(path && space ? `${name} · ${spaceLabel(space)}` : heading)}</title></svelte:head>

<div class="page wide-page" data-up={up} {@attach listKeys}>
  <PageHeader title={heading} description={what}>
    {#snippet actions()}
      <a class="btn btn-quiet search" href={searchHere}><Search /> <span>Search {path ? 'in this folder' : space ? `in ${spaceLabel(space)}` : 'everywhere'}</span></a>
      {#if space}
        <button class="btn" type="button" bind:this={shareButton} aria-haspopup="dialog" aria-expanded={sharing} onclick={() => (sharing = !sharing)}>Share this {path ? 'folder' : 'space'}</button>
      {/if}
      <!-- Nothing is made while viewing as an agent: the view is read only. -->
      {#if !viewAs.agent}
        {#if space === 'raw'}
          <!-- Raw is never written by hand: what is made there is added. -->
          <a class="btn btn-primary" href="/upload"><Plus /> Add source material</a>
        {:else}
          {#if space}
            <!-- A folder is made with its introduction page (NewFolderDialog),
                 in the folder being looked at. -->
            <button class="btn" type="button" aria-haspopup="dialog" onclick={() => newFolder.ask({ space, path })}><FolderPlus /> New folder</button>
          {/if}
          <a class="btn btn-primary" href="/new?{new URLSearchParams({ space: space ?? 'wiki', ...(path ? { path } : {}) })}"><Plus /> New page</a>
        {/if}
      {/if}
    {/snippet}
  </PageHeader>
  {#if space}<FolderShareDialog folder="{space}:{path}" bind:open={sharing} anchor={shareButton} />{/if}

  {#if showIntro && intro}
    <a class="intro" data-list-row href={docHref(intro.address)}>
      <span class="list-row-icon" aria-hidden="true"><BookOpen /></span>
      <span class="intro-text">
        <span class="faint small">About this folder</span>
        <span class="intro-title">{intro.title}</span>
        {#if intro.excerpt}<span class="muted small excerpt">{intro.excerpt}</span>{/if}
      </span>
    </a>
  {/if}

  <div class="lists">
    {#if showFolders && space}
      <!-- Folders first, as rows like the pages after them. -->
      <section aria-labelledby="folders-heading">
        <h2 id="folders-heading" class="group-label list-label">Folders</h2>
        <ul class="list-rows">
          {#each folders as f (f.path)}
            <li class="list-row">
              <a class="list-row-main" href={folderHref(space, f.path)}>
                <span class="list-row-icon" aria-hidden="true"><Folder /></span>
                <span class="list-row-text">
                  <span class="list-row-title">{folderName(space, f.path)}</span>
                  <span class="list-row-sub">{pages(f.documents)}</span>
                </span>
              </a>
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    <section class="listing" aria-labelledby="pages-heading">
      {#if space}
        <h2 id="pages-heading" class="group-label list-label">
          {deleted ? 'Trash' : tags.length ? `Tagged ${tags.join(', ')}` : beneath && path ? `Everything in ${name}` : beneath ? `Everything in ${spaceLabel(space)}` : 'Pages'}
        </h2>
      {:else}
        <h2 id="pages-heading" class="sr-only">Documents</h2>
      {/if}

      <!-- Filters and sorting are for a list. A folder holding only folders
           (or only its introduction) has none, until its subfolders' pages
           are asked for -- and a row of controls above "nothing here" reads
           as a broken page. -->
      {#if !(listed.length === 0 && !beneath && !status && tags.length === 0 && (showFolders || showIntro))}
        <div class="toolbar">
          <Segmented label="Status" options={chips} value={chip} onchange={choose} />
          <label class="sort small muted">
            Sort
            <select class="input" aria-label="Sort" value={sort} onchange={(e) => goto(href({ sort: (e.currentTarget as HTMLSelectElement).value }), { keepFocus: true, noScroll: true })}>
              <option value="title">Title</option>
              <option value="updated">Recently updated</option>
            </select>
          </label>
          {#if space && folders.length > 0 && !deleted && tags.length === 0}
            <label class="beneath small muted">
              <input type="checkbox" checked={everything} onchange={(e) => goto(href({ all: (e.currentTarget as HTMLInputElement).checked ? '1' : rawTop ? '0' : undefined, sort: undefined }), { keepFocus: true, noScroll: true })} />
              Include subfolders
            </label>
          {/if}
        </div>
        {#if tags.length || seenTags.length}
          <div class="tagbar" role="group" aria-label="Filter by tag">
            {#each tags as t (t)}
              <a class="tag on" href={withoutTag(t)} aria-label="Remove tag {t}">{t} <X /></a>
            {/each}
            {#each seenTags as [t, n] (t)}
              <a class="tag" style:--tag-bg={tagColor(t)} href={withTag(t)}>{t} <span class="faint">{n}</span></a>
            {/each}
          </div>
        {/if}
      {/if}

      {#if error}
        <p class="notice notice-error" role="alert">{error}</p>
      {:else if loading}
        <Loading />
      {:else}
        {#if deleted}
          <p class="muted small note">Deleted pages you could restore. Their history is kept; restoring brings them back as they were.</p>
          <DocList documents={listed} within={space ? { space, path } : undefined} empty="Nothing in the trash that you could restore" onrestore={restore} />
        {:else if listed.length === 0 && !beneath && !status && (showFolders || showIntro)}
          <!-- A folder that holds folders, or only its introduction: nothing to
               call empty. -->
          <p class="muted small none">
            {showIntro ? `Nothing else directly in ${heading}.` : `No pages directly in ${heading}.`}
            {#if showFolders}<a href={href({ all: '1', sort: undefined })}>Show the pages in its folders</a>{/if}
          </p>
        {:else}
          <DocList documents={listed} within={space ? { space, path } : undefined} empty="Nothing here that you can see" hint="It may be empty, or private to someone else." />
        {/if}
        {#if hasMore}
          <button class="btn more" onclick={() => load(false)} disabled={more}>{more ? 'Loading…' : 'Load more'}</button>
        {/if}
        <!-- What AI tools couldn't find here (adr/0058): a wiki folder's own
             page, not a tag's or the trash's. -->
        {#if space === 'wiki' && path && !deleted && tags.length === 0}
          <FolderGaps folder="wiki:{path}" />
        {/if}
      {/if}
    </section>
  </div>
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-4); }

  /* The folder's introduction: a block of its own above the rows, its tile
     at the rows' left edge. */
  .intro {
    display: flex; gap: 12px; align-items: flex-start;
    padding: 9px;
    border: 1px solid var(--border); border-radius: var(--radius-lg);
    color: inherit; text-decoration: none;
    transition: background var(--dur-1);
  }
  .intro:hover { background: var(--bg-hover); }
  .intro-text { display: flex; flex-direction: column; gap: 2px; min-width: 0; max-width: var(--measure); }
  .intro-title { font-weight: 600; }
  .excerpt {
    display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden;
  }

  .lists { display: flex; flex-direction: column; gap: var(--space-2); }
  .listing { display: flex; flex-direction: column; }
  .toolbar { display: flex; align-items: center; gap: var(--space-2) var(--space-4); flex-wrap: wrap; padding: var(--space-1) 0 var(--space-3); }
  .sort { display: flex; align-items: center; gap: var(--space-2); }
  .sort .input { width: auto; min-height: var(--control-h); padding-block: 6px; }
  .beneath { display: flex; align-items: center; gap: var(--space-2); cursor: pointer; }
  .tagbar { display: flex; gap: var(--space-1); flex-wrap: wrap; padding-bottom: var(--space-3); }
  .tag { display: inline-flex; align-items: center; gap: 0.25em; }
  .tag.on { background: var(--accent-bg); color: var(--accent); border-color: transparent; }
  .tag :global(svg.lucide) { width: 0.8em; height: 0.8em; }
  .note { margin: 0 0 var(--space-2); padding: 0 10px; }
  .none { margin: 0; padding: var(--space-3) 10px; }
  .none a { margin-left: var(--space-1); }
  .more { align-self: flex-start; margin: var(--space-3) 10px 0; }
  /* On a phone Search is its glass alone, so the header's buttons keep to
     one line where they can; its words stay for a screen reader. */
  @media (max-width: 599px) {
    .search span { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; }
  }
</style>
