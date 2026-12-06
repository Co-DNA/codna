import type { Space } from './types';

/** A document the palette can offer. */
export interface PaletteRow {
  id: string;
  address: string;
  title: string;
  space: Space;
  /** Where a search matched, with <mark>s; search results only. */
  snippet?: string;
  /** When this person last opened it; recently viewed rows only. */
  at?: string;
}

/** What a pick is for, in the palette's words: its name, and what its box
 *  asks for. */
export interface PickPrompt {
  title: string;
  find: string;
}

const linkPrompt: PickPrompt = { title: 'Link to a document', find: 'Find a document to link to' };

/** The palette is one place for finding a document, used two ways: to open
 *  one (⌘K, /, the sidebar's search) and to pick one (the editor's link
 *  button, an automation's Try it). One instance, so whichever opened it last
 *  is the one answered. */
class PaletteStore {
  open = $state(false);
  mode = $state<'open' | 'pick'>('open');
  prompt = $state<PickPrompt>(linkPrompt);
  #resolve: ((row: PaletteRow | null) => void) | null = null;

  /** Opens it to go to a document. */
  show() {
    this.#settle(null);
    this.mode = 'open';
    this.open = true;
  }

  toggle() {
    if (this.open) this.close();
    else this.show();
  }

  /** Opens it to choose a document; resolves with the choice, or null if it
   *  was closed without one. Choosing a page to link to unless told what
   *  the choice is for. */
  pick(prompt: PickPrompt = linkPrompt): Promise<PaletteRow | null> {
    this.#settle(null);
    this.prompt = prompt;
    this.mode = 'pick';
    this.open = true;
    return new Promise((resolve) => (this.#resolve = resolve));
  }

  /** Called by the palette when a row is chosen in pick mode. */
  choose(row: PaletteRow) {
    const resolve = this.#resolve;
    this.#resolve = null;
    this.open = false;
    resolve?.(row);
  }

  close() {
    this.open = false;
    this.#settle(null);
  }

  #settle(row: PaletteRow | null) {
    const resolve = this.#resolve;
    this.#resolve = null;
    resolve?.(row);
  }
}

export const palette = new PaletteStore();
