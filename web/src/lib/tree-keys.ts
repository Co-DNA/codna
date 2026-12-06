import { tree } from './tree.svelte';
import type { Space } from './types';

/** The sidebar's spaces, folders and pages, walked from the keyboard as the
 *  WAI-ARIA tree pattern has it: one Tab stop for the whole tree, arrows to
 *  move, Right and Left to open and close, letters to jump. Before this, the
 *  tree was a Tab stop per chevron and per link, and a long one was a wall
 *  to tab through on the way to anything below it.
 *
 *  A row on screen is a link with role="treeitem" (FolderTree.svelte), so
 *  Enter is the link's own: it opens the page as a click does, and ⌘-Enter
 *  still opens it in a new tab. What every other key does is decided from
 *  the rows alone, each as below, so it is tested without a browser
 *  (`step`, `typeahead`); `treeKeys` applies it to the rows on screen. */
export interface Row {
  level: number;
  /** Open or closed for a space or folder; null for a page. */
  expanded: boolean | null;
  name: string;
}

export type Step = { focus: number } | { open: boolean } | { follow: true } | null;

/** The keys the tree answers to, whether or not they move anything: an
 *  arrow at the end of the tree must not scroll the sidebar instead. */
const KEYS = new Set(['ArrowDown', 'ArrowUp', 'Home', 'End', 'ArrowRight', 'ArrowLeft', ' ']);

/** The row above `at` one level up, or -1 for a space's own row. Rows are
 *  in the order they are shown, so a row's parent is the nearest one above
 *  it that sits further out. */
export function parentOf(rows: readonly Row[], at: number): number {
  for (let i = at - 1; i >= 0; i--) if (rows[i].level < rows[at].level) return i;
  return -1;
}

/** What one key does on row `at`. */
export function step(rows: readonly Row[], at: number, key: string): Step {
  const row = rows[at];
  if (!row) return null;
  switch (key) {
    case 'ArrowDown':
      return at + 1 < rows.length ? { focus: at + 1 } : null;
    case 'ArrowUp':
      return at > 0 ? { focus: at - 1 } : null;
    case 'Home':
      return { focus: 0 };
    case 'End':
      return { focus: rows.length - 1 };
    case 'ArrowRight':
      if (row.expanded === false) return { open: true };
      // Open, and its first row shown: a folder still loading has none yet.
      if (row.expanded && rows[at + 1]?.level > row.level) return { focus: at + 1 };
      return null;
    case 'ArrowLeft': {
      if (row.expanded) return { open: false };
      const parent = parentOf(rows, at);
      return parent >= 0 ? { focus: parent } : null;
    }
    case ' ':
      // A folder opens or closes, as its chevron does; a page opens.
      return row.expanded === null ? { follow: true } : { open: !row.expanded };
  }
  return null;
}

/** The row type-ahead lands on: the next whose name starts with what was
 *  typed, wrapping round to the top. More letters typed quickly narrow the
 *  same search, so it starts at the row already reached; one letter typed
 *  again and again steps through the rows starting with it. -1 if none. */
export function typeahead(rows: readonly Row[], at: number, typed: string): number {
  const chars = [...typed.toLocaleLowerCase()];
  if (chars.length === 0 || rows.length === 0) return -1;
  const repeated = chars.every((c) => c === chars[0]);
  const query = repeated ? chars[0] : chars.join('');
  const from = repeated ? at + 1 : at;
  for (let k = 0; k < rows.length; k++) {
    const i = (((from + k) % rows.length) + rows.length) % rows.length;
    if (rows[i].name.toLocaleLowerCase().startsWith(query)) return i;
  }
  return -1;
}

/** A letter or a digit, in any script, starts or continues a type-ahead.
 *  Other characters go on to the page's shortcuts: "/" still searches and
 *  "?" still lists the keys while the tree has focus. */
const typeable = (key: string) => /^[\p{L}\p{N}]$/u.test(key);

/** Letters typed further apart than this start a new search. */
const TYPEAHEAD_MS = 600;

function rowOf(el: HTMLElement): Row {
  const expanded = el.getAttribute('aria-expanded');
  return {
    level: Number(el.getAttribute('aria-level')) || 1,
    expanded: expanded === null ? null : expanded === 'true',
    // A space or folder is named by aria-label: what it owns, its group,
    // would otherwise count as its name too.
    name: (el.getAttribute('aria-label') ?? el.textContent ?? '').trim(),
  };
}

/** The id of the group listing a space's or folder's contents, which its
 *  row owns (aria-owns): the row is a link and cannot contain the list. */
export function groupId(space: string, path: string): string {
  return `tree-${space}:${encodeURIComponent(path)}`;
}

/** Wires the keyboard to a tree: `<ul role="tree" {@attach treeKeys}>`.
 *
 *  The roving tab stop is kept on the rows directly, rather than in state
 *  each row reads, because which rows exist is decided three components
 *  deep, folder by folder, as they load. Rows render with tabindex="-1";
 *  this gives exactly one of them 0, whenever the rows or the current page
 *  change. */
export function treeKeys(root: HTMLElement) {
  /** The row the reader last moved to: the tab stop while it is on screen. */
  let last: HTMLElement | null = null;
  let lastIndex = 0;
  /** The row of the page being read, as last seen. */
  let here: HTMLElement | null = null;
  /** Whether focus is in the tree, kept so that a row taken away from under
   *  it -- its page deleted, or no longer shared -- hands focus to the row
   *  now in its place instead of dropping it on the page. */
  let holding = false;
  let typed = '';
  let typedAt = 0;

  const rows = () => [...root.querySelectorAll<HTMLElement>('[role="treeitem"]')];
  // A chevron is not a row, but the keys work from it too after a click.
  const rowFor = (target: EventTarget | null): HTMLElement | null => {
    const el = target as HTMLElement | null;
    if (!el || !root.contains(el)) return null;
    return el.closest<HTMLElement>('[role="treeitem"]') ?? el.parentElement?.querySelector<HTMLElement>(':scope > [role="treeitem"]') ?? null;
  };

  function sync() {
    const all = rows();
    const current = all.find((el) => el.getAttribute('aria-current') === 'page') ?? null;
    // Going somewhere else moves the tab stop to where the reader now is,
    // unless they are moving through the tree as it happens.
    if (current !== here) {
      here = current;
      if (!holding) last = null;
    }
    if (last && !last.isConnected) {
      const instead = holding && !root.contains(document.activeElement) ? all[Math.min(lastIndex, all.length - 1)] : undefined;
      last = null;
      if (instead) {
        instead.focus();
        return; // focusin syncs again
      }
    }
    const stop = last ?? here ?? all[0];
    for (const el of all) el.tabIndex = el === stop ? 0 : -1;
    if (stop) lastIndex = all.indexOf(stop);
  }

  function move(to: HTMLElement | undefined) {
    if (!to) return;
    to.focus({ preventScroll: true });
    // Only as far as it takes: stepping down a long tree scrolls it a row
    // at a time, not by half a sidebar.
    to.scrollIntoView({ block: 'nearest' });
  }

  /** Opens or closes a space or folder exactly as its chevron does: by the
   *  reader's hand, so going elsewhere never closes it again. */
  function setOpen(row: HTMLElement, open: boolean) {
    const space = row.dataset.space as Space | undefined;
    if (!space) return;
    const path = row.dataset.path ?? '';
    if (tree.isExpanded(space, path) !== open) tree.toggle(space, path);
  }

  function keydown(e: KeyboardEvent) {
    if (e.defaultPrevented || e.isComposing || e.ctrlKey || e.metaKey || e.altKey) return;
    const row = rowFor(e.target);
    if (!row) return;
    const all = rows();
    const at = all.indexOf(row);
    const shown = all.map(rowOf);

    // Space continues a name being typed ("Customer success"), and only
    // otherwise opens and closes.
    const typing = e.timeStamp - typedAt < TYPEAHEAD_MS && typed !== '';
    if (typeable(e.key) || (e.key === ' ' && typing)) {
      e.preventDefault();
      typed = typing ? typed + e.key : e.key;
      typedAt = e.timeStamp;
      const to = typeahead(shown, at, typed);
      if (to >= 0) move(all[to]);
      return;
    }

    if (!KEYS.has(e.key)) return;
    e.preventDefault();
    typed = '';
    const next = step(shown, at, e.key);
    if (!next) return;
    if ('focus' in next) move(all[next.focus]);
    else if ('open' in next) setOpen(row, next.open);
    else row.click();
  }

  function focusin(e: FocusEvent) {
    holding = true;
    const row = rowFor(e.target);
    if (row) last = row;
    sync();
  }

  function focusout(e: FocusEvent) {
    if (root.contains(e.relatedTarget as Node | null)) return;
    // Leaving, for another control or for nowhere. A row removed while it
    // had focus may say so too, and is told apart by being gone.
    const from = e.target as Node;
    queueMicrotask(() => {
      if (from.isConnected) holding = false;
    });
  }

  const observer = new MutationObserver(sync);
  observer.observe(root, { childList: true, subtree: true, attributes: true, attributeFilter: ['aria-current'] });
  root.addEventListener('keydown', keydown);
  root.addEventListener('focusin', focusin);
  root.addEventListener('focusout', focusout);
  sync();
  return () => {
    observer.disconnect();
    root.removeEventListener('keydown', keydown);
    root.removeEventListener('focusin', focusin);
    root.removeEventListener('focusout', focusout);
  };
}
