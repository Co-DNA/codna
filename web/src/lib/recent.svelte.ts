import type { Space } from './types';

/** A document someone opened, remembered on this device. */
export interface RecentDoc {
  id: string;
  address: string;
  title: string;
  space: Space;
  /** When it was last opened. */
  at: string;
}

const LIMIT = 20;
const keyFor = (owner: string) => `codna:recent:${owner}`;

/** What this person read lately, newest first: the home page's "Continue
 *  reading" and the palette's empty state. Kept per person -- titles of
 *  private documents are nobody else's business, even on a shared browser --
 *  and forgotten on signing out. */
class RecentStore {
  items = $state.raw<RecentDoc[]>([]);
  #owner: string | null = null;

  /** Whose list this is; the layout says so whenever the session changes. */
  useOwner(owner: string | null) {
    if (owner === this.#owner) return;
    this.#owner = owner;
    this.items = owner ? read(keyFor(owner)) : [];
  }

  visit(doc: Omit<RecentDoc, 'at'>) {
    if (!this.#owner) return;
    this.items = [{ ...doc, at: new Date().toISOString() }, ...this.items.filter((d) => d.id !== doc.id)].slice(0, LIMIT);
    write(keyFor(this.#owner), this.items);
  }

  /** A remembered address that no longer opens anything is dropped. */
  forgetAddress(address: string) {
    if (!this.#owner || !this.items.some((d) => d.address === address)) return;
    this.items = this.items.filter((d) => d.address !== address);
    write(keyFor(this.#owner), this.items);
  }

  /** On signing out. */
  clear() {
    if (this.#owner) {
      try {
        localStorage.removeItem(keyFor(this.#owner));
      } catch {
        // Nothing was stored.
      }
    }
    this.#owner = null;
    this.items = [];
  }
}

function read(key: string): RecentDoc[] {
  try {
    const raw = JSON.parse(localStorage.getItem(key) ?? '[]');
    return Array.isArray(raw) ? (raw as RecentDoc[]).slice(0, LIMIT) : [];
  } catch {
    return [];
  }
}

function write(key: string, items: RecentDoc[]) {
  try {
    localStorage.setItem(key, JSON.stringify(items));
  } catch {
    // Quota or private mode: remembered for this page only.
  }
}

export const recent = new RecentStore();
