<script lang="ts">
  import { tick, type Component } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import Search from '@lucide/svelte/icons/search';
  import FilePlus from '@lucide/svelte/icons/file-plus';
  import Folder from '@lucide/svelte/icons/folder';
  import FolderPlus from '@lucide/svelte/icons/folder-plus';
  import BookOpen from '@lucide/svelte/icons/book-open';
  import Archive from '@lucide/svelte/icons/archive';
  import FileOutput from '@lucide/svelte/icons/file-output';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import DOMPurify from 'dompurify';
  import { api } from '$lib/api';
  import { docHref, folderHref } from '$lib/address';
  import { chat } from '$lib/chat.svelte';
  import { findFolders } from '$lib/folders';
  import NewFolderDialog from '$lib/NewFolderDialog.svelte';
  import { newFolder, placeHere } from '$lib/newFolder.svelte';
  import { SPACE_ORDER, folderName, placeName, spaceLabel } from '$lib/spaces';
  import type { Space } from '$lib/types';
  import { palette, type PaletteRow as Row } from '$lib/palette-store.svelte';
  import { recent } from '$lib/recent.svelte';
  import { keyLabel } from '$lib/shortcuts.svelte';
  import { recency, rowTime } from '$lib/time';
  import { viewAs } from '$lib/viewAs.svelte';
  const SPACE_ICON = { wiki: BookOpen, raw: Archive, output: FileOutput } as const;
  /** What this person opened lately, by when: the empty palette's groups. */
  const GROUPS = { today: 'Today', week: 'Past week', earlier: 'Earlier' } as const;

  /** Quick open: type part of a title, arrow to it, Enter. Empty shows what
   *  this person opened lately, or what was updated most recently if they
   *  have opened nothing yet. The same box picks a document for the editor to
   *  link to, without going anywhere (palette.pick()). What was typed can
   *  also be asked of the chat (docs/adr/0050), where this person has one:
   *  the last row. */
  const open = $derived(palette.open);
  const picking = $derived(palette.mode === 'pick');

  let el = $state<HTMLDialogElement>();
  let input = $state<HTMLInputElement>();
  let query = $state('');
  let rows = $state<Row[]>([]);
  let selected = $state(0);
  let searching = $state(false);
  /** Enter pressed while the answer to the latest query was on its way: it
   *  means the top match of that answer, not whatever an older query left on
   *  screen. */
  let pending = $state(false);
  /** Whether the person moved the selection themselves since they last
   *  typed. If they did, Enter means the row they chose, which they saw. */
  let steered = false;
  /** What the empty query shows: what this person opened lately, if anything. */
  let emptyLabel = $state('Recently updated');
  let seq = 0;

  $effect(() => {
    if (!el) return;
    if (open && !el.open) {
      query = '';
      selected = 0;
      el.showModal();
      tick().then(() => input?.focus());
    } else if (!open && el.open) {
      el.close();
    }
  });

  // Whether the chat can be asked is the chat's to say: asked once, the
  // first time the palette opens to go somewhere. Never while viewing as an
  // agent, which is read only.
  $effect(() => {
    if (open && !picking && !viewAs.agent && !chat.loaded) void chat.load();
  });
  const canAsk = $derived(!picking && !viewAs.agent && chat.usable);

  // Every change of query -- opening the palette is one, to empty -- starts a
  // new answer and makes every earlier one stale at once, before it is even
  // asked for. So the palette is busy from the keystroke until the answer to
  // the latest query arrives: a slower answer to an earlier one (the recent
  // documents shown on opening, say) can neither replace the rows nor clear
  // the busy flag, and a choice made meanwhile (End, then Enter) is never
  // undone by rows that arrive after it. Typing waits a beat between
  // keystrokes; the empty query is answered at once.
  $effect(() => {
    if (!open) return;
    const q = query;
    const mine = ++seq;
    searching = true;
    pending = false;
    steered = false;
    const timer = setTimeout(() => look(q, mine), q.trim() ? 150 : 0);
    return () => clearTimeout(timer);
  });

  async function look(q: string, mine: number) {
    try {
      const viewed = recent.items.slice(0, 8);
      let found: Row[];
      if (q.trim()) {
        // By words alone: this runs as the person types, and half a word
        // has no meaning to search by. The search page asks both ways.
        found = (await api.search({ q: q.trim(), per_page: 8, words: true })).hits.map((h) => ({
          id: h.id, address: h.address, title: h.title, space: h.space, snippet: h.snippet,
        }));
      } else if (viewed.length) {
        found = viewed.map((d) => ({ id: d.id, address: d.address, title: d.title, space: d.space, at: d.at }));
        if (mine === seq) emptyLabel = 'Recently viewed';
      } else {
        found = (await api.list({ limit: 8 })).documents.map((d) => ({ id: d.id, address: d.address, title: d.title, space: d.space }));
        if (mine === seq) emptyLabel = 'Recently updated';
      }
      if (mine !== seq) return;
      rows = found.slice(0, pagesShown(q));
      // The top match, unless what was typed is, whole, the name of something
      // that can be made here ("new folder"): then that is what Enter means,
      // not the first page that happens to mention the words. With no page
      // and no folder to go to and nothing to make, asking the chat, where
      // it can be asked: the row after "Search for…".
      const words = q.trim().toLowerCase();
      const made = extras.findIndex((x) => x.key.startsWith('make:') && x.title.toLowerCase() === words);
      selected = made >= 0 ? rows.length + made : rows.length === 0 && extras.length === 0 && words && canAsk ? 1 : 0;
      if (made >= 0) void tick().then(() => document.getElementById(`palette-option-${selected}`)?.scrollIntoView({ block: 'nearest' }));
    } catch {
      if (mine === seq) rows = [];
    } finally {
      if (mine === seq) {
        searching = false;
        if (pending) {
          pending = false;
          // No match leaves "Search for…", or asking the chat where it can
          // be asked: whichever is selected is what Enter meant.
          choose(selected);
        }
      }
    }
  }

  /* --- Folders by name, and what can be made -------------------------------
   *
   * After the pages a query found come the folders it names ("Folder in
   * Wiki"), which open the folder's screen; and with nothing typed, or its
   * name typed, what can be made: a page, a folder. They are rows like the
   * rest, after the documents and before "Search for…". Picking a document
   * offers neither. */
  interface Extra {
    key: string;
    icon: Component;
    title: string;
    /** What it is and where: "Folder in Wiki › Ops". */
    where?: string;
    /** The heading it sits under, with nothing typed. */
    group?: string;
    run: () => void;
  }

  /** Every folder this person can see, asked for once each time the palette
   *  opens; what the last opening found stays until this one answers. */
  let folders = $state.raw<{ space: Space; path: string }[]>([]);
  $effect(() => {
    if (!open || picking) return;
    let stale = false;
    Promise.all(
      SPACE_ORDER.map((space) =>
        api
          .folders(space)
          .then((r) => r.folders.map((f) => ({ space, path: f.path })))
          // An older server has no such list: no folders are offered.
          .catch(() => []),
      ),
    ).then((found) => {
      if (!stale) folders = found.flat();
    });
    return () => {
      stale = true;
    };
  });

  /** What can be made from here, where the person is (the folder being
   *  browsed, or beside the page being read). Nothing while viewing as an
   *  agent, which is read only. */
  function makes(): Extra[] {
    if (viewAs.agent) return [];
    const place = placeHere(page);
    return [
      {
        key: 'make:page',
        icon: FilePlus,
        title: 'New page',
        run: () => void goto(`/new?${new URLSearchParams({ space: place.space, ...(place.path ? { path: place.path } : {}) })}`),
      },
      { key: 'make:folder', icon: FolderPlus, title: 'New folder', run: () => newFolder.ask(place) },
    ];
  }

  /** A list longer than its box hid the folders under the pages. So where a
   *  query names folders, fewer pages are shown above them; "Search for…"
   *  still has every page. */
  const FOLDERS_SHOWN = 4;
  const pagesShown = (q: string) => (!picking && findFolders(q, folders, 1).length ? 5 : 8);

  // A row moved to by a key is brought into view, now that the rows can be
  // more than the box holds. Not on hover, which would scroll the list
  // from under the pointer.
  $effect(() => {
    const box = el;
    if (!box) return;
    const reveal = (e: KeyboardEvent) => {
      if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return;
      void tick().then(() => document.getElementById(`palette-option-${selected}`)?.scrollIntoView({ block: 'nearest' }));
    };
    box.addEventListener('keydown', reveal);
    return () => box.removeEventListener('keydown', reveal);
  });

  const extras = $derived.by((): Extra[] => {
    if (picking) return [];
    const typed = query.trim().toLowerCase();
    if (!typed) return makes().map((m) => ({ ...m, group: 'Create' }));
    const found = findFolders(typed, folders, FOLDERS_SHOWN).map(
      (f): Extra => ({
        key: `folder:${f.space}:${f.path}`,
        icon: Folder,
        title: folderName(f.space, f.path),
        where: `Folder in ${[spaceLabel(f.space), placeName(f.space, f.path.split('/').slice(0, -1).join('/'))].filter(Boolean).join(' › ')}`,
        run: () => void goto(folderHref(f.space, f.path)),
      }),
    );
    // What can be made is offered once its name is what is being typed
    // ("new", "new fo", "folder"), not for any word that shares its letters.
    const named = (title: string) =>
      typed.length >= 2 && [title, ...title.split(' ')].some((part) => part.toLowerCase().startsWith(typed));
    return [...found, ...makes().filter((m) => named(m.title))];
  });
  /* --- end of folders and what can be made --------------------------------- */

  // Picking offers documents only: "search for…" would leave the page, and
  // so would asking. Otherwise, after the pages, the folders and what can be
  // made, what was typed can be searched for, and asked of the chat: the
  // last row.
  const typed = $derived(Boolean(query.trim()) && !picking);
  const asks = $derived(typed && canAsk);
  const searchAt = $derived(rows.length + extras.length);
  const askAt = $derived(searchAt + 1);
  const options = $derived(searchAt + (typed ? 1 : 0) + (asks ? 1 : 0));

  /** A row is chosen by the pointer when the pointer moves onto it: not when
   *  the list scrolls a row under a pointer at rest (an arrow key brought
   *  another row into view), nor when the palette opens under it. */
  let pointer = { x: -1, y: -1 };
  function hover(e: MouseEvent, i: number) {
    if (e.clientX === pointer.x && e.clientY === pointer.y) return;
    pointer = { x: e.clientX, y: e.clientY };
    if (selected === i) return;
    selected = i;
    steered = true;
  }

  function choose(i: number) {
    if (picking) {
      if (i < rows.length) palette.choose(rows[i]);
      return;
    }
    const words = query.trim();
    if (i < rows.length) {
      palette.close();
      void goto(docHref(rows[i].address));
    } else if (i < searchAt) {
      palette.close();
      extras[i - rows.length].run();
    } else if (words && i === askAt && asks) {
      // The chat opens beside the page, or is the page already, and is sent
      // what was typed.
      palette.close();
      if (page.route.id !== '/chat') chat.show();
      chat.ask(words);
    } else if (words) {
      palette.close();
      void goto(`/search?q=${encodeURIComponent(words)}`);
    }
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.isComposing) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      steered = true;
      selected = Math.min(selected + 1, options - 1);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      steered = true;
      selected = Math.max(selected - 1, 0);
    } else if (e.key === 'End') {
      e.preventDefault();
      steered = true;
      selected = Math.max(options - 1, 0);
    } else if (e.key === 'Home') {
      e.preventDefault();
      steered = true;
      selected = 0;
    } else if (e.key === 'Enter') {
      e.preventDefault();
      // Typing fast and pressing Enter must not open (or link) the top row of
      // an older query: the rows on screen are that query's until the answer
      // to the latest one arrives, so wait for it.
      if (searching && !steered) pending = true;
      else choose(selected);
    }
  }

  const safe = (html: string) => DOMPurify.sanitize(html, { ALLOWED_TAGS: ['mark'], ALLOWED_ATTR: [] });

  /** The group heading a row starts, if it starts one: recently viewed
   *  rows fall under Today, Past week and Earlier; anything else under the
   *  one label the empty palette has. */
  function heading(i: number): string | null {
    if (query.trim()) return null;
    const group = (row: Row) => (row.at ? GROUPS[recency(row.at)] : emptyLabel);
    const now = group(rows[i]);
    return i === 0 || group(rows[i - 1]) !== now ? now : null;
  }
</script>

<!-- The close event is queued, not immediate. If ⌘K reopens the palette
     before the event from its last closing arrives, that stale event must not
     close it again; the dialog's own state says which kind it is. -->
<dialog
  bind:this={el}
  class="palette"
  aria-label={picking ? palette.prompt.title : 'Quick open'}
  onclose={() => { if (!el?.open) palette.close(); }}
  onclick={(e) => { if (e.target === el) palette.close(); }}
>
  <div class="box" role="presentation" onkeydown={onkeydown}>
    <div class="field">
      <Search />
      <input
        bind:this={input}
        bind:value={query}
        type="search"
        placeholder={picking ? `${palette.prompt.title}…` : 'Search or go to a page'}
        aria-label={picking ? palette.prompt.find : 'Search documents'}
        role="combobox"
        aria-expanded="true"
        aria-controls="palette-options"
        aria-activedescendant={options ? `palette-option-${selected}` : undefined}
        autocomplete="off"
      />
    </div>
    <ul id="palette-options" role="listbox" aria-label={query.trim() ? 'Matches' : emptyLabel} aria-busy={searching} class:stale={searching && query.trim()} class:asking={asks}>
      {#each rows as row, i (row.id)}
        {@const Icon = SPACE_ICON[row.space as keyof typeof SPACE_ICON] ?? BookOpen}
        {@const head = heading(i)}
        {#if head}<li class="group-label" role="presentation">{head}</li>{/if}
        <li
          id="palette-option-{i}"
          role="option"
          aria-selected={selected === i}
          aria-labelledby="palette-line-{i}"
          aria-describedby={row.snippet ? `palette-snippet-${i}` : undefined}
          class:selected={selected === i}
          onmousemove={(e) => hover(e, i)}
        >
          <button type="button" onclick={() => choose(i)}>
            <span class="line" id="palette-line-{i}">
              <span class="icon sp-{row.space}" aria-hidden="true"><Icon /></span>
              <span class="title">{row.title}</span>
              <span class="addr address" title={row.address}>{row.address}</span>
              {#if row.at && !query.trim()}<time class="when" datetime={row.at}>{rowTime(row.at)}</time>{/if}
            </span>
            <!-- Why it matched: many pages mention a word, and their titles
                 alone do not tell them apart. -->
            {#if row.snippet}<span class="snippet muted small" id="palette-snippet-{i}">{@html safe(row.snippet)}</span>{/if}
          </button>
        </li>
      {/each}
      {#if !rows.length && !searching && !typed}
        <li class="group-label" role="presentation">{query.trim() ? 'Nothing matches.' : 'Nothing yet.'}</li>
      {/if}
      <!-- Folders by name, and what can be made (see `extras`). -->
      {#each extras as extra, n (extra.key)}
        {@const i = rows.length + n}
        {#if extra.group && (n === 0 || extras[n - 1].group !== extra.group)}
          <li class="group-label" role="presentation">{extra.group}</li>
        {/if}
        <li
          id="palette-option-{i}"
          role="option"
          aria-selected={selected === i}
          class:selected={selected === i}
          onmousemove={(e) => hover(e, i)}
        >
          <button type="button" onclick={() => choose(i)}>
            <span class="line">
              <span class="icon" aria-hidden="true"><extra.icon /></span>
              <span class="title">{extra.title}</span>
              {#if extra.where}<span class="address">{extra.where}</span>{/if}
            </span>
          </button>
        </li>
      {/each}
      {#if typed}
        <li
          id="palette-option-{searchAt}"
          role="option"
          aria-selected={selected === searchAt}
          class:selected={selected === searchAt}
          onmousemove={(e) => hover(e, searchAt)}
        >
          <button type="button" onclick={() => choose(searchAt)}>
            <span class="line">
              <span class="icon" aria-hidden="true"><Search /></span>
              <span class="title">Search for “{query.trim()}”</span>
            </span>
          </button>
        </li>
        {#if asks}
          <!-- Asking the chat: the strand marks the row an AI answers. -->
          <li
            id="palette-option-{askAt}"
            role="option"
            aria-selected={selected === askAt}
            class="ask"
            class:selected={selected === askAt}
            onmousemove={(e) => hover(e, askAt)}
          >
            <button type="button" onclick={() => choose(askAt)}>
              <span class="line">
                <span class="icon" aria-hidden="true"><Sparkles /></span>
                <span class="title">Ask “{query.trim()}”</span>
                <span class="hint">Start chat <kbd aria-hidden="true">↵</kbd></span>
              </span>
            </button>
          </li>
        {/if}
      {/if}
    </ul>
    <!-- How it is worked, in words: the keys, in sans. -->
    <div class="foot" aria-hidden="true">
      <span><kbd>↵</kbd> to open</span>
      <span><kbd>Esc</kbd> to close</span>
      {#if !picking}<span class="wide"><kbd>{keyLabel('mod')}K</kbd> anywhere</span>{/if}
    </div>
  </div>
</dialog>

<!-- What New folder opens, from here and from a folder's own screen. It is
     mounted here because the palette is on every screen; only while asked
     for, so its Name field is not one more on every page. -->
{#if newFolder.open}<NewFolderDialog />{/if}

<style>
  /* 47rem wide, 12vh down; the dialog's own 12px corners and large shadow. */
  .palette {
    width: min(47rem, calc(100vw - 32px));
    margin-top: 12vh;
    padding: 0;
  }
  .field { display: flex; align-items: center; gap: var(--space-2); height: 52px; padding: 0 var(--space-4); border-bottom: 1px solid var(--border); }
  .field :global(svg.lucide) { width: 18px; height: 18px; color: var(--text-faint); }
  .field input { flex: 1; border: 0; background: transparent; font-size: var(--step-1); padding: 0; }
  .field input::placeholder { color: var(--text-faint); }
  .field input:focus { outline: none; }
  /* Tall enough for eight pages and, under them, what can be made. */
  ul { list-style: none; margin: 0; padding: 4px; max-height: 60vh; overflow-y: auto; }
  .group-label { padding: 8px 8px 4px; }
  /* 36px rows: the space's icon, the title at 500, the address in faint mono. */
  li[role="option"] button {
    display: flex; flex-direction: column; align-items: stretch; justify-content: center; gap: 2px; width: 100%;
    min-height: 36px; padding: 4px 8px;
    border: 0; border-radius: var(--radius); background: transparent;
    color: var(--text); font: inherit; text-align: left; cursor: pointer;
  }
  /* The chosen row: the fill and the ink bar. Focus stays in the field. */
  li.selected button { background: var(--ink-bar), var(--bg-hover); }
  .line { display: flex; align-items: center; gap: 8px; min-width: 0; }
  .icon { display: grid; place-items: center; flex: none; width: 18px; }
  .icon :global(svg.lucide) { width: 16px; height: 16px; color: var(--text-faint); }
  .icon.sp-wiki :global(svg.lucide) { color: var(--text-muted); }
  .icon.sp-raw :global(svg.lucide) { color: var(--c-brown); }
  /* Asking stays in sight at the foot of the list however many pages match,
     the rows above scrolling under it; the list is its height taller for
     it, so it covers no row that was in view without it. */
  ul.asking { max-height: calc(60vh + 44px); scroll-padding-bottom: 48px; }
  li.ask {
    position: sticky; bottom: 0; margin-top: 4px; padding-top: 4px; background: var(--bg-raised);
    box-shadow: 0 -1px 0 var(--border), 0 4px 0 var(--bg-raised);
  }
  .ask .icon :global(svg.lucide) { color: var(--strand); }
  .hint { flex: none; display: inline-flex; align-items: center; gap: 6px; color: var(--text-faint); font-size: var(--step--1); white-space: nowrap; }
  .hint kbd { font-size: var(--step--2); }
  .title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 500; }
  .address { flex: 0 1 auto; min-width: 0; max-width: 45%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-faint); font-size: var(--step--1); }
  /* When it was opened, in figures that line up down the list. */
  .when { flex: none; min-width: 3.25em; text-align: right; color: var(--text-faint); font-size: var(--step--1); font-variant-numeric: tabular-nums; }
  .snippet { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding-left: 26px; }
  .snippet :global(mark) {
    background: var(--mark-bg);
    color: inherit; border-radius: 2px; padding: 0 0.1em;
  }
  .foot { display: flex; gap: var(--space-4); padding: 8px 12px; border-top: 1px solid var(--border); color: var(--text-faint); font-size: var(--step--1); }
  .foot kbd { font-size: var(--step--2); }
  @media (pointer: coarse) { .foot { display: none; } }
  @media (max-width: 599.98px) { .foot .wide { display: none; } }
  /* Rows from an older query, while the latest one is answered. Only after a
     beat, so ordinary typing does not flicker. */
  ul.stale li[role="option"] { opacity: 0.55; transition: opacity 0s 0.3s; }
</style>
