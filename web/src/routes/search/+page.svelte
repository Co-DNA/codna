<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import DOMPurify from 'dompurify';
  import Archive from '@lucide/svelte/icons/archive';
  import FileOutput from '@lucide/svelte/icons/file-output';
  import FileText from '@lucide/svelte/icons/file-text';
  import SearchIcon from '@lucide/svelte/icons/search';
  import SearchX from '@lucide/svelte/icons/search-x';
  import { docHref } from '$lib/address';
  import { api } from '$lib/api';
  import EmptyState from '$lib/EmptyState.svelte';
  import { listKeys } from '$lib/listKeys';
  import Loading from '$lib/Loading.svelte';
  import PageHeader from '$lib/PageHeader.svelte';
  import { placeName, placeOf, spaceLabel } from '$lib/spaces';
  import type { SearchResult } from '$lib/types';

  let result = $state<SearchResult | null>(null);
  let loading = $state(false);
  let error = $state<string | null>(null);
  let typed = $state('');

  const q = $derived(page.url.searchParams.get('q') ?? '');
  const space = $derived(page.url.searchParams.get('space') ?? '');
  const path = $derived(page.url.searchParams.get('path') ?? '');
  const tags = $derived((page.url.searchParams.get('tags') ?? '').split(',').filter(Boolean));
  const all = $derived(page.url.searchParams.get('status') === 'any');
  const pageNo = $derived(Math.max(1, Number(page.url.searchParams.get('page')) || 1));
  const perPage = $derived(Math.min(50, Math.max(1, Number(page.url.searchParams.get('per_page')) || 20)));
  const pages = $derived(result ? Math.max(1, Math.ceil(result.found / perPage)) : 1);

  $effect(() => {
    typed = q;
  });

  let seq = 0;
  $effect(() => {
    if (!q) {
      result = null;
      return;
    }
    const mine = ++seq;
    loading = true;
    error = null;
    api
      .search({
        q, space: space || undefined, path: path || undefined, tags: tags.join(',') || undefined,
        status: all ? 'any' : undefined, page: pageNo, per_page: perPage,
      })
      .then((r) => {
        if (mine === seq) result = r;
      })
      .catch((err) => {
        if (mine === seq) error = err instanceof Error ? err.message : String(err);
      })
      .finally(() => {
        if (mine === seq) loading = false;
      });
  });

  /** A link to this page with some parameters changed; the page resets
   *  unless it is the one being changed. */
  function href(changes: Record<string, string | undefined>): string {
    const params = new URLSearchParams(page.url.searchParams);
    if (!('page' in changes)) params.delete('page');
    for (const [k, v] of Object.entries(changes)) {
      if (v === undefined || v === '') params.delete(k);
      else params.set(k, v);
    }
    return `/search?${params}`;
  }
  const toggleSpace = (v: string) => href({ space: space === v ? undefined : v });
  const toggleTag = (v: string) => href({ tags: (tags.includes(v) ? tags.filter((t) => t !== v) : [...tags, v]).join(',') });

  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (typed.trim()) goto(href({ q: typed.trim() }));
  }

  const safe = (html: string) => DOMPurify.sanitize(html, { ALLOWED_TAGS: ['mark', 'b', 'em'], ALLOWED_ATTR: [] });

  /** A page, a source as it arrived, or something made for a task. */
  const KIND_ICON = { wiki: FileText, raw: Archive, output: FileOutput } as const;
  const found = $derived(
    result ? `${result.found} match${result.found === 1 ? '' : 'es'}${pages > 1 ? ` · page ${pageNo} of ${pages}` : ''}` : undefined,
  );
</script>

<svelte:head><title>{pageTitle(q ? `Search: ${q}` : 'Search')}</title></svelte:head>

<div class="page wide-page" {@attach listKeys}>
  <PageHeader
    title={q ? `Results for “${q}”` : 'Search'}
    description={q ? found : 'Search titles, text and tags across everything you can see. Typo tolerant.'}
  />

  <form class="search" role="search" onsubmit={submit}>
    <SearchIcon />
    <input class="input" type="search" bind:value={typed} placeholder="Search the knowledge base…" aria-label="Search" autocomplete="off" />
    <button class="btn btn-primary" type="submit">Search</button>
  </form>

  {#if path}
    <p class="scope small muted">
      In {[space ? spaceLabel(space) : '', placeName(space, path)].filter(Boolean).join(' › ')}
      <span aria-hidden="true">·</span>
      <a href={href({ path: undefined, space: undefined })}>Search everywhere</a>
    </p>
  {/if}

  {#if q && result && (result.facets.spaces.length > 1 || result.facets.tags.length > 0 || space || tags.length)}
    <div class="facets">
      {#each result.facets.spaces as facet (facet.value)}
        <a class="facet" class:on={space === facet.value} href={toggleSpace(facet.value)}>
          <span class="space-badge space-{facet.value}">{spaceLabel(facet.value)}</span> <span class="faint">{facet.count}</span>
        </a>
      {/each}
      {#if result.facets.tags.length}<span class="facet-sep" aria-hidden="true"></span>{/if}
      {#each result.facets.tags.slice(0, 12) as facet (facet.value)}
        <a class="facet facet-tag" class:on={tags.includes(facet.value)} href={toggleTag(facet.value)} aria-label="Tag {facet.value}, {facet.count}">
          <span class="hash" aria-hidden="true">#</span>{facet.value} <span class="faint">{facet.count}</span>
        </a>
      {/each}
      <label class="small muted all">
        <input type="checkbox" checked={all} onchange={(e) => goto(href({ status: (e.currentTarget as HTMLInputElement).checked ? 'any' : undefined }))} />
        Include drafts and archived
      </label>
    </div>
  {/if}

  {#if error}
    <p class="notice notice-error" role="alert">{error}</p>
  {:else if loading}
    <Loading label="Searching…" />
  {:else if !q}
    <!-- Nothing asked yet: the header says what this is for. -->
  {:else if result && result.hits.length === 0}
    <EmptyState icon={SearchX} title="Nothing matches “{q}”" hint="It may not exist yet, or it may be private to someone else." />
  {:else if result}
    <ol class="list-rows">
      {#each result.hits as hit (hit.id)}
        {@const Icon = KIND_ICON[hit.space as keyof typeof KIND_ICON] ?? FileText}
        <li class="list-row">
          <a class="list-row-main" href={docHref(hit.address)}>
            <span class="list-row-icon" aria-hidden="true"><Icon /></span>
            <span class="list-row-text">
              <span class="list-row-head">
                <span class="list-row-title">{hit.title}</span>
                <span class="space-badge space-{hit.space}">{spaceLabel(hit.space)}</span>
                {#if hit.check === 'outdated'}<span class="tag check-outdated">outdated</span>{:else if hit.check === 'expired'}<span class="tag">check ran out</span>{/if}
                {#if hit.by_meaning}<span class="tag" title="None of your words are in this page: it was found by what it means">by meaning</span>{/if}
                {#if placeOf(hit.address)}<span class="where faint small" title={hit.address}>{placeOf(hit.address)}</span>{/if}
              </span>
              <!-- The server marks matches with <mark>; sanitised anyway, at no
                   cost, so nothing depends on that staying true. -->
              <!-- A page found by meaning shows the passage that matched,
                   which is the page's own text and never markup. -->
              <span class="list-row-sub snippet">{#if hit.by_meaning}{hit.snippet}{:else}{@html safe(hit.snippet)}{/if}</span>
            </span>
          </a>
        </li>
      {/each}
    </ol>
    {#if pages > 1}
      <nav class="pager" aria-label="Pages">
        {#if pageNo > 1}<a class="btn" href={href({ page: String(pageNo - 1) })}>Previous</a>{/if}
        <span class="faint small">Page {pageNo} of {pages}</span>
        {#if pageNo < pages}<a class="btn" href={href({ page: String(pageNo + 1) })}>Next</a>{/if}
      </nav>
    {/if}
  {/if}
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-4); }
  /* The box is a field, so it keeps the reading measure on the wide page. */
  .search { display: flex; align-items: center; gap: var(--space-2); max-width: var(--measure); }
  .search :global(svg.lucide) { color: var(--text-faint); }
  .search .input { flex: 1; }
  .scope { margin: 0; display: flex; gap: var(--space-2); }

  .facets { display: flex; gap: var(--space-2); flex-wrap: wrap; align-items: center; }
  .facet {
    display: inline-flex; align-items: center; gap: 0.3em;
    padding: 0.15rem 0.5rem; border: 1px solid var(--border);
    border-radius: 999px; font-size: var(--step--1);
    color: var(--text-muted); text-decoration: none;
  }
  .facet:hover { background: var(--bg-hover); }
  .facet.on { background: var(--accent-bg); border-color: var(--accent); color: var(--accent); }
  .facet-tag { border-style: dashed; }
  .hash { color: var(--text-faint); }
  .facet-sep { width: 1px; align-self: stretch; background: var(--border); margin: 0 var(--space-1); }
  .all { display: inline-flex; align-items: center; gap: var(--space-1); margin-left: auto; }

  /* Why a page matched is what a result is read for: two lines of it. */
  .snippet {
    display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical;
    white-space: normal; overflow-wrap: anywhere;
  }
  .snippet :global(mark) {
    background: var(--mark-bg);
    color: inherit; border-radius: 2px; padding: 0 0.1em;
  }
  /* Where it lives gives way with the title, rather than push it out. */
  .list-row-head .where { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .pager { display: flex; align-items: center; gap: var(--space-3); padding: 0 10px; }
  .check-outdated { color: var(--danger); }
</style>
