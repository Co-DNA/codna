<script lang="ts">
  import { untrack } from 'svelte';
  import { page } from '$app/state';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { onSchemeChange } from '$lib/diagram';
  import EmptyState from '$lib/EmptyState.svelte';
  import {
    FLAT_DEFAULTS, counted, find, graphHref, groupsOf, mostLinked, mostRead, shape,
    type Drawn, type FlatOptions, type Page, type Shaped,
  } from '$lib/graph';
  import Loading from '$lib/Loading.svelte';
  import { SPACE_INFO, SPACE_ORDER, crumbsOf, folderWords } from '$lib/spaces';
  import { pageTitle } from '$lib/title';
  import { ApiError } from '$lib/types';

  // The wiki, drawn (docs/adr/0046). Three pictures of it:
  //   links   its pages as a flat graph of the links between them, the
  //           way a notes app draws one; what the page opens on
  //   tree    its folders as the branches of a tree, a leaf a page
  //   around  with ?around=, the pages within a few links of one, sources
  //           and reports included
  // A picture is for looking; the panel over its corner says the same in
  // words, and is what a keyboard and a screen reader use. The picture has
  // the page's whole width: the panel is a box to find a page in until a
  // page is chosen.

  const around = $derived(page.url.searchParams.get('around') ?? '');
  const depth = $derived.by(() => {
    const n = Number(page.url.searchParams.get('depth'));
    return n === 1 || n === 3 ? n : 2;
  });
  const mode = $derived<'tree' | 'links' | 'around'>(
    around ? 'around' : page.url.searchParams.get('view') === 'tree' ? 'tree' : 'links',
  );

  let graph = $state.raw<Shaped | null>(null);
  let loading = $state(true);
  let error = $state<string | null>(null);
  let selected = $state<string | null>(null);
  let query = $state('');
  // The find box, focused and empty, offers the pages most worth a look.
  let suggest = $state(false);
  // How the flat graph is drawn and laid out: the controls of its Settings.
  let tune = $state<FlatOptions>({ ...FLAT_DEFAULTS });
  // No WebGL, or the renderer would not start: the panel stands alone.
  let undrawn = $state(false);

  let stage = $state<HTMLElement>();
  let drawn: Drawn | undefined;

  const root = $derived(around && graph ? (graph.pages.find((p) => p.depth === 0) ?? null) : null);
  const chosen = $derived(selected && graph ? (graph.byId.get(selected) ?? null) : null);
  const unlinked = $derived(graph ? graph.pages.filter((p) => p.links === 0).length : 0);
  const read = $derived(graph ? mostRead(graph.pages, 10) : []);
  // The tree is about what is read; the links, about what is linked.
  const top = $derived(
    !graph ? [] : mode === 'tree' && read.length > 0 ? read : mostLinked(graph.pages, 10),
  );
  const topIsRead = $derived(mode === 'tree' && read.length > 0);
  const found = $derived(graph ? find(graph.pages, query, 8) : []);
  // The folders the flat graph's colours stand for, the biggest few.
  const groups = $derived(graph && mode === 'links' ? groupsOf(graph.pages).filter((g) => g.colour).slice(0, 8) : []);
  const pagesOf = (ids: string[]) =>
    ids.map((id) => graph?.byId.get(id)).filter((p): p is Page => Boolean(p)).sort((a, b) => a.title.localeCompare(b.title));

  // Asked for again whenever the address says another graph: the wiki alone
  // for the tree and the links, every space around a page.
  $effect(() => {
    const a = around;
    const d = depth;
    let stale = false;
    loading = true;
    error = null;
    api
      .graph(a ? { around: a, depth: d } : { space: 'wiki' })
      .then((data) => {
        if (stale) return;
        const shaped = shape(data);
        graph = shaped;
        // A graph around a page starts with that page chosen.
        selected = a ? (shaped.pages.find((p) => p.depth === 0)?.id ?? null) : null;
        query = '';
      })
      .catch((err) => {
        if (stale) return;
        graph = null;
        error = err instanceof ApiError && err.status === 404 ? 'That page is not here, or is not yours to read.' : 'Could not load the graph.';
      })
      .finally(() => {
        if (!stale) loading = false;
      });
    return () => {
      stale = true;
    };
  });

  // Drawn once there is a graph and somewhere to draw it, and again when the
  // picture asked for changes. Each renderer is a chunk of its own, fetched
  // here and nowhere else.
  $effect(() => {
    const g = graph;
    const el = stage;
    const tree = mode === 'tree';
    if (!g || !el || g.pages.length === 0) return;
    let gone = false;
    let mine: Drawn | undefined;
    undrawn = false;
    const options = {
      selected: untrack(() => selected),
      still: matchMedia('(prefers-reduced-motion: reduce)').matches,
      onpick: (id: string | null) => choose(id),
      by: untrack(() => (around ? 'space' : 'folder')) as 'space' | 'folder',
      flat: untrack(() => $state.snapshot(tune)),
    };
    void (tree
      ? import('$lib/graph-tree').then(({ drawTree }) => drawTree(el, g, options))
      : import('$lib/graph-flat').then(({ drawFlat }) => drawFlat(el, g, options))
    )
      .then((made) => {
        if (gone) {
          made.destroy();
          return;
        }
        mine = made;
        drawn = made;
      })
      .catch(() => {
        if (!gone) undrawn = true;
      });
    const unwatch = onSchemeChange(() => mine?.recolour());
    return () => {
      gone = true;
      unwatch();
      mine?.destroy();
      if (drawn === mine) drawn = undefined;
    };
  });

  function choose(id: string | null) {
    selected = id;
    query = '';
    suggest = false;
    drawn?.select(id);
  }

  function retune() {
    drawn?.tune?.($state.snapshot(tune));
  }

  function pickFirst(e: SubmitEvent) {
    e.preventDefault();
    if (found[0]) choose(found[0].id);
  }

  // The suggestions close when the keyboard or the pointer leaves the panel.
  function left(e: FocusEvent & { currentTarget: HTMLElement }) {
    if (!(e.relatedTarget instanceof Node) || !e.currentTarget.contains(e.relatedTarget)) suggest = false;
  }

  const readsWords = (n: number) =>
    n === 0 ? 'Not read by an AI tool in the last 30 days' : `Read ${counted(n, 'time', 'times')} by AI tools in the last 30 days`;
</script>

<svelte:head><title>{pageTitle(root ? `Graph around ${root.title}` : 'Graph')}</title></svelte:head>

<div class="graph-page">
  <div class="head-row">
    <h1 class="page-title">Graph</h1>
    <div class="head-side">
      {#if graph && graph.pages.length > 0}
        <p class="counts muted small" data-testid="graph-counts">
          {counted(graph.pages.length, 'page', 'pages')} · {counted(graph.links.length, 'link', 'links')}
        </p>
      {/if}
      {#if !around}
        <span class="seg" role="group" aria-label="How the wiki is drawn">
          <a href={graphHref()} aria-current={mode === 'links' ? 'true' : undefined} data-sveltekit-noscroll>Links</a>
          <a href={graphHref(undefined, undefined, 'tree')} aria-current={mode === 'tree' ? 'true' : undefined} data-sveltekit-noscroll>Tree</a>
        </span>
      {/if}
    </div>
  </div>

  {#if around && root}
    <p class="muted">
      The pages within {depth === 1 ? 'one link' : `${depth} links`} of
      <a href={docHref(root.address)}>{root.title}</a>.
      <a href="/graph">Show the whole wiki</a>
    </p>
  {:else if mode === 'tree'}
    <p class="muted">
      The wiki as a tree. Each folder is a branch, each page a leaf at the end of its own strand, and a
      leaf burns brighter the more AI tools read the page. Drag to turn it, scroll to zoom, and click a
      leaf to see the page and its links.
    </p>
  {:else if mode === 'links'}
    <p class="muted">
      The wiki's pages and the links between them. Scroll to zoom in where you point, drag the
      background to move, and hover a page to light what it is joined to.
    </p>
  {/if}

  {#if error}
    <p class="notice notice-error" role="alert">{error} {#if around}<a href="/graph">Show the whole wiki</a>{/if}</p>
  {:else if loading && !graph}
    <Loading />
  {:else if graph && graph.pages.length === 0}
    <EmptyState title="No wiki pages to draw yet" hint="Pages you write in the wiki, and pages shared with you, grow into a tree here.">
      <a class="btn btn-outline" href="/new?space=wiki">New page</a>
    </EmptyState>
  {:else if graph}
    {#if graph.total > graph.pages.length}
      <p class="notice small" data-testid="graph-cut">
        Showing the {graph.pages.length.toLocaleString('en')} {around ? 'nearest' : 'most linked'} of
        {counted(graph.total, 'page', 'pages')}.
        {#if !around}Open “Graph around this page” from a page’s menu to see the rest.{/if}
      </p>
    {/if}
    {#if graph.links.length === 0 && mode === 'links'}
      <p class="notice small">
        None of these pages link to each other yet. A link is ordinary markdown,
        <code>[the runbook](../ops/deploy.md)</code>, and appears here once the page is saved.
      </p>
    {/if}

    <div class="picture">
      <div class="frame" class:plain={undrawn}>
        {#if undrawn}
          <p class="notice" role="status" data-testid="graph-undrawn">
            This browser could not start the drawing, so there is no picture. Find a page below to
            read what it links to and from.
          </p>
        {:else}
          <div class="stage" data-testid="graph-stage" data-view={mode} bind:this={stage}></div>
        {/if}

        <aside class="panel" aria-label="Pages in the graph" data-testid="graph-panel" onfocusout={left}>
          <form class="find" role="search" onsubmit={pickFirst}>
            <label class="sr-only" for="graph-find">Find a page in the graph</label>
            <input
              id="graph-find"
              class="input"
              type="search"
              placeholder="Find a page…"
              autocomplete="off"
              bind:value={query}
              onfocus={() => (suggest = true)}
              onkeydown={(e) => {
                if (e.key === 'Escape') suggest = false;
              }}
            />
          </form>

          {#if query.trim()}
            <div class="sheet">
              {#if found.length > 0}
                <ul class="pages" aria-label="Pages found">
                  {#each found as p (p.id)}
                    <li><button type="button" onclick={() => choose(p.id)}><span class="dot {p.space}" aria-hidden="true"></span><span class="t">{p.title}</span></button></li>
                  {/each}
                </ul>
              {:else}
                <p class="muted small none">No page in this graph matches.</p>
              {/if}
            </div>
          {:else if chosen}
            <div class="sheet">
              <section aria-live="polite" data-testid="graph-chosen">
                <h2 class="chosen"><span class="dot {chosen.space}" aria-hidden="true"></span>{chosen.title}</h2>
                <p class="muted small where">{crumbsOf(chosen.address)}</p>
                <p class="muted small where" data-testid="graph-reads">{readsWords(chosen.reads)}</p>
                <p class="actions">
                  <a class="btn btn-outline" href={docHref(chosen.address)}>Open page</a>
                  {#if chosen.id !== root?.id}
                    <a class="btn" href={graphHref(chosen.address)}>Graph around it</a>
                  {/if}
                  {#if !around}
                    <button class="btn" type="button" onclick={() => choose(null)}>Clear</button>
                  {/if}
                </p>

                {#each [{ title: 'Links to', ids: chosen.to }, { title: 'Linked from', ids: chosen.from }] as group (group.title)}
                  <h3>{group.title} <span class="faint">{group.ids.length}</span></h3>
                  {#if group.ids.length > 0}
                    <ul class="pages">
                      {#each pagesOf(group.ids) as p (p.id)}
                        <li><button type="button" onclick={() => choose(p.id)}><span class="dot {p.space}" aria-hidden="true"></span><span class="t">{p.title}</span></button></li>
                      {/each}
                    </ul>
                  {:else}
                    <p class="muted small none">{group.title === 'Links to' ? 'No page here that it links to.' : 'No page here links to it.'}</p>
                  {/if}
                {/each}
              </section>
            </div>
          {:else if suggest && top.length > 0}
            <!-- The pointer picks one without taking the find box's focus,
                 which is what keeps the list open. -->
            <div class="sheet" role="presentation" onmousedown={(e) => e.preventDefault()}>
              <h2 class="list-title">{topIsRead ? 'Most read by AI tools' : 'Most linked'}</h2>
              <ul class="pages">
                {#each top as p (p.id)}
                  <li>
                    <button type="button" onclick={() => choose(p.id)}>
                      <span class="dot {p.space}" aria-hidden="true"></span><span class="t">{p.title}</span>
                      {#if topIsRead}
                        <span class="n faint" aria-label={counted(p.reads, 'read', 'reads')}>{p.reads.toLocaleString('en')}</span>
                      {:else}
                        <span class="n faint" aria-label={counted(p.links, 'linked page', 'linked pages')}>{p.links}</span>
                      {/if}
                    </button>
                  </li>
                {/each}
              </ul>
            </div>
          {/if}
        </aside>

        {#if !undrawn && mode !== 'tree'}
          <details class="tune" data-testid="graph-settings">
            <summary>Settings</summary>
            <fieldset>
              <legend>Filters</legend>
              <label><span>Pages with no links{#if unlinked > 0} <span class="faint">{unlinked}</span>{/if}</span><input type="checkbox" bind:checked={tune.unlinked} onchange={retune} /></label>
            </fieldset>
            <fieldset>
              <legend>Colour</legend>
              {#if mode === 'links'}
                <label><span>By folder</span><input type="checkbox" bind:checked={tune.groups} onchange={retune} /></label>
              {/if}
              <label><span>Glow by AI reads</span><input type="checkbox" bind:checked={tune.glow} onchange={retune} /></label>
            </fieldset>
            <fieldset>
              <legend>Display</legend>
              <label class="stack"><span>Show names from this zoom</span><input type="range" min="0.4" max="3" step="0.05" bind:value={tune.names} oninput={retune} /></label>
              <label class="stack"><span>Page size</span><input type="range" min="0.5" max="2.2" step="0.05" bind:value={tune.size} oninput={retune} /></label>
              <label class="stack"><span>Link thickness</span><input type="range" min="0.3" max="3" step="0.1" bind:value={tune.thick} oninput={retune} /></label>
            </fieldset>
            <fieldset>
              <legend>Forces</legend>
              <label class="stack"><span>Pull to the middle</span><input type="range" min="0" max="0.3" step="0.005" bind:value={tune.centre} oninput={retune} /></label>
              <label class="stack"><span>Push apart</span><input type="range" min="10" max="600" step="5" bind:value={tune.repel} oninput={retune} /></label>
              <label class="stack"><span>Link length</span><input type="range" min="10" max="240" step="2" bind:value={tune.length} oninput={retune} /></label>
            </fieldset>
          </details>
        {/if}
      </div>

      <div class="under">
        <ul class="legend small muted" aria-label="What the picture shows">
          {#if mode === 'tree'}
            <li><span class="glow dim" aria-hidden="true"></span>A page</li>
            <li><span class="glow" aria-hidden="true"></span>Read more by AI tools, last 30 days</li>
            <li><span class="line arc" aria-hidden="true"></span>A link across folders</li>
          {:else}
            {#if mode === 'around'}
              {#each SPACE_ORDER as space (space)}
                <li><span class="dot on-stage {space}" aria-hidden="true"></span>{SPACE_INFO[space].label}</li>
              {/each}
            {:else if tune.groups}
              {#each groups as g (g.name)}
                <li><span class="dot" style:background={g.colour} aria-hidden="true"></span>{folderWords(g.name)}</li>
              {/each}
            {/if}
            <li><span class="line" aria-hidden="true"></span>A link whose page has moved</li>
          {/if}
        </ul>
        <div class="controls small">
          {#if around}
            <span class="seg" role="group" aria-label="How many links away">
              {#each [1, 2, 3] as d (d)}
                <a href={graphHref(around, d)} aria-current={d === depth ? 'true' : undefined} data-sveltekit-noscroll>
                  {d === 1 ? '1 link' : `${d} links`}
                </a>
              {/each}
            </span>
          {/if}
          {#if !undrawn}
            <button class="btn small" type="button" onclick={() => drawn?.fit()}>Fit to view</button>
          {/if}
        </div>
      </div>
    </div>
  {/if}
</div>

<style>
  /* The one page wider than the reading column: a picture wants the room. */
  .graph-page { max-width: none; }
  .head-row { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
  .head-row h1 { margin: 0; }
  .head-side { display: flex; align-items: center; gap: var(--space-4); flex-wrap: wrap; }
  .counts { margin: 0; font-variant-numeric: tabular-nums; }

  .picture { margin-top: var(--space-4); }

  /* The picture is light on darkness whatever the app's theme. Inside the
     stage the scheme is dark, so every token read in it -- the names over
     the picture, the colours the links are drawn in -- is its dark value,
     and the ground is a night sky of the stage's own. */
  .stage {
    color-scheme: dark;
    --bg: #05070f;
    position: relative;
    height: clamp(340px, calc(100dvh - 310px), 1100px);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    overflow: hidden;
    background: var(--bg);
    /* The picture takes the drag: the page behind it does not scroll or
       select with it. */
    touch-action: none;
    user-select: none;
  }
  /* The names over the picture are made by the renderers, outside Svelte. */
  .stage :global(.graph-labels) { position: absolute; inset: 0; overflow: hidden; pointer-events: none; }
  .stage :global(.graph-labels span) {
    position: absolute;
    top: 0;
    left: 0;
    margin: -0.7em 0 0 12px;
    max-width: 15rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--step--1);
    line-height: 1.4;
    color: var(--text);
    /* A halo in the sky's own colour, so a name reads over a strand. */
    text-shadow: 0 0 3px var(--bg), 0 0 3px var(--bg), 0 0 6px var(--bg);
    will-change: transform;
  }
  .stage :global(.graph-labels span[data-chosen]) { font-weight: 600; }
  /* A folder's name, on the tree: quieter than a page's, and centred on
     where its branch ends. */
  .stage :global(.graph-labels span[data-folder]) {
    margin: -0.7em 0 0 0;
    translate: -50% 0;
    color: var(--text-muted);
    font-size: var(--step--2);
    letter-spacing: 0.08em;
    text-transform: uppercase;
  }

  /* The stage, with the panel over one corner and the flat graph's
     settings over the other. */
  .frame { position: relative; }
  .tune {
    color-scheme: dark;
    position: absolute;
    top: var(--space-2);
    right: var(--space-2);
    width: 15rem;
    max-width: calc(100% - 2 * var(--space-2));
    max-height: calc(100% - 2 * var(--space-2));
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: color-mix(in srgb, var(--bg-raised) 96%, transparent);
    color: var(--text);
    font-size: var(--step--1);
  }
  .tune summary { padding: 6px 10px; font-weight: 600; cursor: pointer; }
  .tune fieldset { margin: 0; padding: 8px 10px 10px; border: 0; border-top: 1px solid var(--border); display: grid; gap: 7px; min-width: 0; }
  .tune legend { float: left; width: 100%; padding: 0; margin-bottom: 2px; color: var(--text-muted); font-size: var(--step--2); letter-spacing: 0.08em; text-transform: uppercase; }
  .tune label { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); clear: both; cursor: pointer; }
  .tune label.stack { display: grid; gap: 3px; cursor: default; }
  .tune input[type='range'] { width: 100%; margin: 0; accent-color: var(--text); }
  .tune input[type='checkbox'] { margin: 0; accent-color: var(--text); }

  .under { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); flex-wrap: wrap; margin-top: var(--space-3); }
  .legend { display: flex; gap: var(--space-4); flex-wrap: wrap; list-style: none; margin: 0; padding: 0; }
  .legend li { display: inline-flex; align-items: center; gap: 6px; }
  .controls { display: flex; align-items: center; gap: var(--space-3); flex-wrap: wrap; }

  .dot { flex: none; width: 9px; height: 9px; border-radius: 50%; background: var(--text-muted); }
  .dot.wiki { background: var(--c-blue); }
  .dot.raw { background: var(--c-orange); }
  .dot.output { background: var(--c-purple); }
  /* The same three, as the flat graph draws them on its dark ground. */
  .dot.on-stage.wiki { background: #7aa2ff; }
  .dot.on-stage.raw { background: #ffa56b; }
  .dot.on-stage.output { background: #c69bff; }
  .line { flex: none; width: 16px; height: 2px; background: #d9a441; }
  .line.arc { background: var(--c-purple); }
  /* A leaf, in the legend: small and plain, or large and ringed for one
     that is read a lot. */
  .glow { flex: none; width: 11px; height: 11px; border-radius: 50%; background: var(--c-blue); box-shadow: 0 0 0 3px color-mix(in srgb, var(--c-blue) 30%, transparent); }
  .glow.dim { width: 7px; height: 7px; box-shadow: none; opacity: 0.7; }

  .seg { display: inline-flex; border: 1px solid var(--border); border-radius: var(--radius); overflow: hidden; font-size: var(--step--1); }
  .seg a { padding: 2px 9px; color: var(--text-muted); text-decoration: none; }
  .seg a + a { border-left: 1px solid var(--border); }
  .seg a:hover { background: var(--bg-hover); }
  .seg a[aria-current] { background: var(--bg-active); color: var(--text); font-weight: 600; }

  /* A box to find a page in, and under it a sheet for what was found or
     chosen. Only those two take the pointer: the picture has the rest. */
  .panel {
    color-scheme: dark;
    position: absolute;
    top: var(--space-2);
    left: var(--space-2);
    display: flex;
    flex-direction: column;
    gap: 6px;
    width: 19rem;
    max-width: calc(100% - 2 * var(--space-2));
    max-height: calc(100% - 2 * var(--space-2));
    min-width: 0;
    color: var(--text);
    pointer-events: none;
  }
  .panel > :global(*) { pointer-events: auto; }
  .find { margin: 0; }
  .find .input { width: 100%; background: color-mix(in srgb, var(--bg-raised) 96%, transparent); }
  .sheet {
    min-height: 0;
    overflow: auto;
    padding: var(--space-3);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: color-mix(in srgb, var(--bg-raised) 96%, transparent);
  }
  /* With no picture, or on a phone, where there is no room to lay the panel
     over one, it stands under it. */
  .frame.plain .panel { position: static; width: auto; max-width: none; max-height: none; margin-top: var(--space-3); color-scheme: normal; }
  @media (max-width: 699.98px) {
    .panel { position: static; width: auto; max-width: none; max-height: none; margin-top: var(--space-3); }
  }
  .chosen { display: flex; align-items: baseline; gap: 8px; margin: 0; font-size: var(--step-1); line-height: 1.3; overflow-wrap: anywhere; }
  .chosen .dot { transform: translateY(-1px); }
  .where { margin: 2px 0 0; }
  .actions { display: flex; gap: var(--space-2); flex-wrap: wrap; margin: var(--space-3) 0 0; }
  .panel h3, .list-title {
    margin: var(--space-5) 0 var(--space-1);
    font-size: var(--step--1);
    font-weight: 600;
    color: var(--text-muted);
  }
  .panel h3:first-child, .list-title { margin-top: 0; }
  .none { margin: 0; }

  .pages { list-style: none; margin: 0 calc(-1 * var(--space-2)); padding: 0; }
  .pages button {
    display: flex;
    align-items: baseline;
    gap: 8px;
    width: 100%;
    padding: 4px var(--space-2);
    border: 0;
    border-radius: var(--radius-sm);
    background: none;
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .pages button:hover { background: var(--bg-hover); }
  .pages .dot { transform: translateY(-1px); }
  .pages .t { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .pages .n { flex: none; font-size: var(--step--1); font-variant-numeric: tabular-nums; }
</style>
