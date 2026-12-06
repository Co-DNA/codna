import { goto } from '$app/navigation';
import { comboOf, isTypingTarget, shortcuts } from './shortcuts.svelte';

/** A list walked from the keyboard, the same on every screen that lists:
 *  `<div {@attach listKeys}>` around the rows.
 *
 *  ↓ or J and ↑ or K move between rows, Home and End go to the ends, and
 *  Enter opens the row, which is the row's own link doing what a link does.
 *  From the page, with focus in no row (where a navigation leaves it), ↓ or J
 *  goes to the first row. Alt+↑, and ⌘↑ on a Mac, go up one level, to the
 *  address the container names in `data-up`.
 *
 *  The list is one Tab stop. Only one row is in the Tab order at a time: its
 *  line, then its own controls (a tag, a switch, Edit), and the next Tab
 *  leaves the list. Before this a list of fifty pages was fifty Tab stops,
 *  and their tags fifty more, on the way to anything under it.
 *
 *  Never while typing in a field, never under an open dialog or menu, and
 *  never on a screen with no rows: there ↓ still scrolls the page. The rows'
 *  keys are the page's, so not the sidebar's or the chat's either.
 *
 *  A row is an `li` of a `.list-rows` list (app.css), or anything marked
 *  `data-list-row`. What a key means and where it lands are decided from
 *  the keys and the count alone (`moveOf`, `landing`), so they are tested
 *  without a browser; `listKeys` applies them to the rows on screen. */

export type Move = 'next' | 'previous' | 'first' | 'last';

/** What a key means to a list, by its combination as the shortcuts name it
 *  (so J and K are read by where their keys are on a layout with no Latin
 *  letters), or null for a key that is not the list's. */
export function moveOf(combo: string): Move | null {
  switch (combo) {
    case 'ArrowDown':
    case 'j':
      return 'next';
    case 'ArrowUp':
    case 'k':
      return 'previous';
    case 'Home':
      return 'first';
    case 'End':
      return 'last';
  }
  return null;
}

/** The row a move lands on, from row `at` of `count`; `at` is -1 with focus
 *  on the page, in no row. Null when the key is not the list's to take: the
 *  list is empty, or focus is outside it and the key is not ↓ or J. At an
 *  end, a move stays on the end's row, so the key never falls through to
 *  scroll the page from inside a list. */
export function landing(move: Move, at: number, count: number): number | null {
  if (count === 0) return null;
  if (at < 0) return move === 'next' ? 0 : null;
  switch (move) {
    case 'next':
      return Math.min(at + 1, count - 1);
    case 'previous':
      return Math.max(at - 1, 0);
    case 'first':
      return 0;
    case 'last':
      return count - 1;
  }
}

const mac = () => typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);

/** Whether a key press asks to go up one level: Alt+↑, or ⌘↑ on a Mac. */
export function isUpKey(e: KeyboardEvent): boolean {
  if (e.key !== 'ArrowUp' || e.shiftKey || e.ctrlKey) return false;
  return e.altKey !== e.metaKey && (e.altKey || mac());
}

/** Whether a key is not a list's to act on now: something else took it, a
 *  person is typing, or a dialog or a menu is open over the page. */
function held(e: KeyboardEvent): boolean {
  if (e.defaultPrevented || e.isComposing || isTypingTarget(e.target)) return true;
  try {
    return Boolean(document.querySelector('dialog[open], :popover-open'));
  } catch {
    // A browser with no :popover-open has no popover menus either.
    return Boolean(document.querySelector('dialog[open]'));
  }
}

/** Goes up one level on Alt+↑ or ⌘↑, to `href`: for a page that is one level
 *  down from a list but is not a list itself (a document, up to its folder).
 *  Call it from that page's keydown on the window; with no `href` there is
 *  nowhere up, and the key is left alone. */
export function upKey(e: KeyboardEvent, href: string | undefined): void {
  if (!href || !isUpKey(e) || held(e)) return;
  e.preventDefault();
  void goto(href);
}

const ROWS = '.list-rows > li, [data-list-row]';
const FOCUSABLE = 'a[href], button, input, select, textarea, summary, [tabindex]';
/** On a control whose row is not the one in the Tab order: the tabindex it
 *  had, to give back when its row is. */
const HELD = 'data-list-tab';

/** The row opened from each list, by the list's address, and where in the
 *  session's history the list was: going back to that very entry puts
 *  focus on the row again. The layout does this for a link already in the
 *  page when it looks; a list that loads its rows after it mounts has none
 *  yet. `popped` is the entry the browser last went back or forward to. */
const opened = new Map<string, { href: string; entry: unknown }>();
let popped: { url: string; entry: unknown } | null = null;
const here = () => location.pathname + location.search;
const entry = () => (history.state as Record<string, unknown> | null)?.['sveltekit:history'];
let watching = false;
function watchHistory() {
  if (watching) return;
  watching = true;
  window.addEventListener('popstate', () => {
    popped = { url: here(), entry: entry() };
  });
}

/** What the sheet of shortcuts lists while a list is on screen, once however
 *  many lists the screen has. The keys are named by what is printed on them,
 *  which no key press is called, so the registry shows them and never
 *  answers them: the list does, with the conditions the registry does not
 *  have (an arrow that moves nothing must still scroll the page, and ⌘↑ in a
 *  field is the field's). */
let lists = 0;
let unlist: (() => void)[] = [];
function listShortcuts(): () => void {
  if (lists++ === 0) {
    unlist = [
      shortcuts.register('↓', 'Next row, or J', () => {}, 'Lists'),
      shortcuts.register('↑', 'Previous row, or K', () => {}, 'Lists'),
      shortcuts.register('↵', 'Open the row', () => {}, 'Lists'),
      shortcuts.register('alt+↑', 'Up one level', () => {}, 'Lists'),
    ];
  }
  return () => {
    if (--lists === 0) unlist.forEach((off) => off());
  };
}

export function listKeys(root: HTMLElement) {
  /** The row in the Tab order: the one last moved to, else the first. */
  let current: HTMLElement | null = null;
  let currentIndex = 0;
  /** Whether focus is in the list, kept so that a row taken away from under
   *  it (a suggestion decided, a page deleted) hands focus to the row now in
   *  its place instead of dropping it on the page. */
  let holding = false;
  /** Whether the first key of a two-key sequence ("g", then where) was
   *  waiting when this key came: then the key is the sequence's. */
  let inSequence = false;
  /** The row to put focus back on, having come back to this list. */
  let returning: string | undefined;

  const main = () => document.getElementById('main');

  /** What takes focus for a row: its line, a link where the row leads
   *  somewhere; else its first control. A row with neither is not a stop. */
  function mainOf(row: HTMLElement): HTMLElement | null {
    if (row.matches('a[href], button')) return row;
    const line = row.querySelector<HTMLElement>('.list-row-main');
    if (line) return line;
    return [...row.querySelectorAll<HTMLElement>(FOCUSABLE)].find((el) => !(el as HTMLButtonElement).disabled) ?? null;
  }
  const rows = () => [...root.querySelectorAll<HTMLElement>(ROWS)].filter((row) => mainOf(row) !== null);
  const rowOf = (target: EventTarget | null): HTMLElement | null => {
    const el = target as HTMLElement | null;
    return el && root.contains(el) ? el.closest<HTMLElement>(ROWS) : null;
  };

  function hold(el: HTMLElement) {
    if (!el.hasAttribute(HELD)) el.setAttribute(HELD, el.getAttribute('tabindex') ?? '');
    el.setAttribute('tabindex', '-1');
  }
  function release(el: HTMLElement) {
    const was = el.getAttribute(HELD);
    if (was === null) return;
    if (was === '') el.removeAttribute('tabindex');
    else el.setAttribute('tabindex', was);
    el.removeAttribute(HELD);
  }

  /** Puts exactly one row in the Tab order. Rows come and go as a list
   *  loads, is filtered and is decided, so this runs whenever they change. */
  function sync() {
    const all = rows();
    if (current && !all.includes(current)) {
      current = null;
      const instead = all[Math.min(currentIndex, all.length - 1)];
      // The row with focus went: the one in its place takes it.
      if (holding && instead && (document.activeElement === document.body || document.activeElement === null)) {
        current = instead;
        mainOf(instead)?.focus({ preventScroll: true });
      }
    }
    const stop = current ?? all[0] ?? null;
    for (const row of all) {
      const line = mainOf(row)!;
      const controls = [...row.querySelectorAll<HTMLElement>(FOCUSABLE)];
      for (const el of controls) {
        if (el === line) continue;
        if (row === stop) release(el);
        else hold(el);
      }
      if (row !== stop) {
        hold(line);
        continue;
      }
      release(line);
      // A line that is no link (a group, a connection) is a stop all the same.
      if (line.tabIndex < 0) {
        line.setAttribute(HELD, '');
        line.setAttribute('tabindex', '0');
      }
    }
    if (stop) currentIndex = all.indexOf(stop);
    comeBack(all);
  }

  /** Back on the list a row was opened from: focus returns to that row once
   *  it is there, unless the person has already gone somewhere else. */
  function comeBack(all: HTMLElement[]) {
    const was = opened.get(here());
    if (was && popped && popped.url === here() && popped.entry === entry() && was.entry === entry()) {
      returning = was.href;
      opened.delete(here());
      popped = null;
    }
    if (!returning) return;
    const row = all.find((r) => mainOf(r)?.getAttribute('href') === returning);
    if (!row) return;
    returning = undefined;
    const active = document.activeElement;
    if (active && active !== document.body && active !== main()) return;
    moveTo(row);
  }

  function moveTo(row: HTMLElement | undefined) {
    const line = row ? mainOf(row) : null;
    if (!row || !line) return;
    current = row;
    sync();
    line.focus({ preventScroll: true });
    // Only as far as it takes: a long list scrolls a row at a time.
    row.scrollIntoView?.({ block: 'nearest' });
  }

  function keydown(e: KeyboardEvent) {
    const sequence = inSequence;
    inSequence = false;
    if (sequence || held(e)) return;
    if (isUpKey(e)) {
      const up = root.dataset.up;
      if (!up) return;
      e.preventDefault();
      void goto(up);
      return;
    }
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    const move = moveOf(comboOf(e));
    if (!move) return;
    // The page's keys: from the sidebar or the chat they mean nothing here.
    const target = e.target as HTMLElement | null;
    const page = main();
    if (target !== document.body && !(page && target && page.contains(target))) return;
    const all = rows();
    const row = rowOf(target);
    // Home and End are a row's keys; from one of its controls they are the
    // control's own, and anywhere else the page's.
    if ((move === 'first' || move === 'last') && (!row || target !== mainOf(row))) return;
    const to = landing(move, row ? all.indexOf(row) : -1, all.length);
    if (to === null) return;
    e.preventDefault();
    moveTo(all[to]);
  }

  // Before the shortcuts hear the key: whether it is the second of a sequence.
  const before = () => {
    inSequence = shortcuts.pending !== null;
  };

  function focusin(e: FocusEvent) {
    holding = true;
    returning = undefined;
    const row = rowOf(e.target);
    if (row && row !== current && mainOf(row)) {
      current = row;
      sync();
    }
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
  /** A row's link followed in this tab, by a click or by Enter: remembered,
   *  for coming back. */
  function click(e: MouseEvent) {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const row = rowOf(e.target);
    const line = row ? mainOf(row) : null;
    const href = line?.getAttribute('href');
    if (!line || !href || !line.contains(e.target as Node)) return;
    opened.set(here(), { href, entry: entry() });
  }

  watchHistory();
  const unlisted = listShortcuts();
  const observer = new MutationObserver(sync);
  observer.observe(root, { childList: true, subtree: true });
  window.addEventListener('keydown', before, true);
  window.addEventListener('keydown', keydown);
  root.addEventListener('focusin', focusin);
  root.addEventListener('focusout', focusout);
  root.addEventListener('click', click);
  sync();
  return () => {
    observer.disconnect();
    window.removeEventListener('keydown', before, true);
    window.removeEventListener('keydown', keydown);
    root.removeEventListener('focusin', focusin);
    root.removeEventListener('focusout', focusout);
    root.removeEventListener('click', click);
    unlisted();
    for (const el of root.querySelectorAll<HTMLElement>(`[${HELD}]`)) release(el);
  };
}
