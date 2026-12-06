import { untrack } from 'svelte';

/** Keyboard shortcuts, one registry so the sheet that lists them is never
 *  out of date: a page registers what it handles while it is mounted and
 *  unregisters on the way out. */
export interface Shortcut {
  /** "e", "/", "?", "mod+k", "mod+s", "Escape", "F6", or two keys in turn,
   *  "g i". mod is ⌘ on a Mac, Ctrl elsewhere. */
  keys: string;
  description: string;
  group: string;
  /** Answers false when the key was not its to take here (the chat's ⌘↵
   *  outside the chat): the key then goes on as if nothing were registered.
   *  Anything else it answers is not looked at. */
  handler: () => unknown;
}

/** How long the first key of a sequence waits for its second. */
const SEQUENCE_MS = 1500;

class Shortcuts {
  // Raw, not deeply reactive: entries are compared by identity when they
  // unregister, and a deep $state would hand back proxies that never equal
  // the object that was registered.
  list = $state.raw<Shortcut[]>([]);
  sheetOpen = $state(false);
  /** The first key of a sequence, while it waits for the second ("g", then
   *  "i"); the layout shows what may follow. */
  pending = $state<string | null>(null);
  #timer: ReturnType<typeof setTimeout> | undefined;

  register(keys: string, description: string, handler: () => unknown, group = 'General'): () => void {
    const entry: Shortcut = { keys, description, group, handler };
    // Callers register from inside $effect. Reading the list there would make
    // the effect depend on what it is about to write, and it would re-run
    // until Svelte gave up; untrack keeps the read out of the dependency set.
    this.list = [...untrack(() => this.list), entry];
    return () => {
      this.list = untrack(() => this.list).filter((s) => s !== entry);
    };
  }

  #clear() {
    clearTimeout(this.#timer);
    this.pending = null;
  }

  /** Dispatches a window keydown. Plain keys stay out of anything the person
   *  is typing into and out of open dialogs; mod+ combinations and function
   *  keys go through, so F6 can leave a field. */
  handle(e: KeyboardEvent) {
    if (e.defaultPrevented) return;
    if (e.key === 'Shift' || e.key === 'Control' || e.key === 'Alt' || e.key === 'Meta') return;
    const combo = comboOf(e);
    const plain = !combo.startsWith('mod+') && !combo.startsWith('alt+') && !/^F\d+$/.test(combo);
    const held = plain && (isTypingTarget(e.target) || Boolean(document.querySelector('dialog[open]')));

    // The second key of a sequence. One that completes nothing is handled
    // as a key of its own, so "g" then "/" still searches.
    if (this.pending) {
      const sequence = `${this.pending} ${combo}`;
      this.#clear();
      const second = held ? undefined : this.list.find((s) => s.keys === sequence);
      if (second) {
        e.preventDefault();
        second.handler();
        return;
      }
    }

    const match = this.list.find((s) => s.keys === combo);
    if (!match) {
      if (!held && plain && this.list.some((s) => s.keys.startsWith(`${combo} `))) {
        this.pending = combo;
        this.#timer = setTimeout(() => this.#clear(), SEQUENCE_MS);
      }
      return;
    }
    if (held) return;
    if (match.handler() === false) return;
    e.preventDefault();
  }
}

export const shortcuts = new Shortcuts();

export function comboOf(e: KeyboardEvent): string {
  let key = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  // A letter from a layout with no Latin letters (Georgian, Cyrillic) is read
  // by where its key is, so E edits whatever that key prints. A Latin layout
  // keeps its own letters, wherever it puts them.
  if (e.key.length === 1 && e.key.charCodeAt(0) > 127 && /^Key[A-Z]$/.test(e.code ?? '')) {
    key = e.code.slice(3).toLowerCase();
  }
  return (e.metaKey || e.ctrlKey ? 'mod+' : '') + (e.altKey ? 'alt+' : '') + key;
}

export function isTypingTarget(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el || typeof el.closest !== 'function') return false;
  // A field in a dialog that has closed is not being typed in. A dialog
  // opened by a key with nothing focused (the palette, straight after a
  // navigation) has nothing to give focus back to, and until the browser
  // next draws, keys still arrive at the field inside it.
  if (el.closest('dialog:not([open])')) return false;
  return Boolean(el.closest('input, textarea, select, [contenteditable="true"], .cm-editor'));
}

/** The label for a key on this platform. */
export function keyLabel(key: string): string {
  const mac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);
  switch (key) {
    case 'mod': return mac ? '⌘' : 'Ctrl';
    case 'alt': return mac ? '⌥' : 'Alt';
    case 'Escape': return 'Esc';
    case 'ArrowUp': return '↑';
    case 'ArrowDown': return '↓';
    case 'Enter': return '↵';
    default: return key.length === 1 ? key.toUpperCase() : key;
  }
}
