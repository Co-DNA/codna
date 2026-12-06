import { api } from './api';
import { parseAddress } from './address';
import type { Doc, Space, TreeFolder } from './types';

/** The folder tree in the sidebar: one level per request, loaded as it is
 *  opened, remembered for the session. Folders are what the paths of visible
 *  documents imply, so the tree is exactly what this person may see. */
export interface TreeNode {
  folders: TreeFolder[];
  documents: Doc[];
  loading: boolean;
  loaded: boolean;
  error: string | null;
  /** Loaded, and possibly out of date: shown as it is, and fetched again
   *  the next time anything asks for it. */
  stale?: boolean;
}

const EXPANDED_KEY = 'codna:tree:expanded';
const AUTO_KEY = 'codna:tree:auto';
const key = (space: Space, path: string) => `${space}:${path}`;
// A space's own row (its top level) is never closed on the reader's behalf.
const isSpaceKey = (k: string) => k.endsWith(':');

function readSet(name: string): Set<string> {
  if (typeof sessionStorage === 'undefined') return new Set();
  try {
    return new Set(JSON.parse(sessionStorage.getItem(name) ?? '[]') as string[]);
  } catch {
    return new Set();
  }
}

function writeSet(name: string, set: Set<string>) {
  try {
    sessionStorage.setItem(name, JSON.stringify([...set]));
  } catch {
    // Session storage is a convenience; the tree works without it.
  }
}

class TreeStore {
  // Raw state, replaced wholesale on change: nodes hold API rows, which are
  // read far more than written and never need deep reactivity.
  nodes = $state.raw<Record<string, TreeNode>>({});
  expanded = $state.raw<Set<string>>(readSet(EXPANDED_KEY));
  /** The open folders that were opened for the reader, to show where they
   *  are, rather than by them. Going somewhere else closes these again, so
   *  the tree does not grow with every page read; a folder the reader opened
   *  themselves stays open until they close it. */
  #auto = readSet(AUTO_KEY);
  /** Per level, which request is the latest: a refresh that answers after a
   *  later load must not put back what that load replaced. */
  #asked = new Map<string, number>();
  #ask(k: string): number {
    const n = (this.#asked.get(k) ?? 0) + 1;
    this.#asked.set(k, n);
    return n;
  }

  node(space: Space, path = ''): TreeNode | undefined {
    return this.nodes[key(space, path)];
  }

  isExpanded(space: Space, path = ''): boolean {
    return this.expanded.has(key(space, path));
  }

  async load(space: Space, path = '', force = false): Promise<void> {
    const k = key(space, path);
    const existing = this.nodes[k];
    if (existing?.loaded && !existing.stale && !force) return;
    if (existing?.loading) return;
    this.#ask(k);
    this.nodes = {
      ...this.nodes,
      [k]: { folders: existing?.folders ?? [], documents: existing?.documents ?? [], loading: true, loaded: existing?.loaded ?? false, error: null },
    };
    try {
      const t = await api.tree(space, path);
      this.nodes = { ...this.nodes, [k]: { folders: t.folders, documents: t.documents, loading: false, loaded: true, error: null } };
    } catch (err) {
      const error = err instanceof Error ? err.message : String(err);
      this.nodes = { ...this.nodes, [k]: { ...this.nodes[k], loading: false, error } };
    }
  }

  #setExpanded(next: Set<string>) {
    this.expanded = next;
    writeSet(EXPANDED_KEY, next);
    writeSet(AUTO_KEY, this.#auto);
  }

  /** Whether any folder below a space's top level is open. */
  get anyFolderOpen(): boolean {
    for (const k of this.expanded) if (!isSpaceKey(k)) return true;
    return false;
  }

  /** The reader opens or closes a folder: theirs from now on, never closed
   *  for them by going elsewhere. */
  toggle(space: Space, path = '') {
    const k = key(space, path);
    const next = new Set(this.expanded);
    this.#auto.delete(k);
    if (next.has(k)) {
      next.delete(k);
    } else {
      next.add(k);
      void this.load(space, path);
    }
    this.#setExpanded(next);
  }

  /** Closes every folder; the spaces stay open at their top level. */
  collapseAll() {
    this.#auto.clear();
    this.#setExpanded(new Set([...this.expanded].filter(isSpaceKey)));
  }

  /** Opens every folder above a document, so the sidebar shows where it is. */
  reveal(address: string) {
    const a = parseAddress(address);
    if (a) this.#follow(a.space, a.path);
  }

  /** Opens a folder and every folder above it: the folder whose page is
   *  being looked at, open to what it holds. */
  revealFolder(space: Space, path: string) {
    this.#follow(space, path);
  }

  /** Shows the way to a place: the space, and each folder down to and
   *  including `path`. What was opened only to show the last place, and is
   *  not on the way to this one, closes. */
  #follow(space: Space, path: string) {
    const segments = path.split('/').filter(Boolean);
    const paths = [''];
    for (let i = 1; i <= segments.length; i++) paths.push(segments.slice(0, i).join('/'));
    const wanted = new Set(paths.map((p) => key(space, p)));

    const next = new Set(this.expanded);
    for (const k of [...this.#auto]) {
      if (!wanted.has(k)) {
        next.delete(k);
        this.#auto.delete(k);
      }
    }
    for (const k of wanted) {
      if (next.has(k)) continue;
      next.add(k);
      if (!isSpaceKey(k)) this.#auto.add(k);
    }
    if (next.size !== this.expanded.size || [...next].some((k) => !this.expanded.has(k))) this.#setExpanded(next);
    for (const p of paths) void this.load(space, p);
  }

  /** Something in the space changed shape: a document was created, moved,
   *  renamed or deleted. Open folders reload; closed ones forget. */
  invalidate(space: Space) {
    const nodes = { ...this.nodes };
    for (const k of Object.keys(nodes)) {
      if (!k.startsWith(`${space}:`)) continue;
      const path = k.slice(space.length + 1);
      if (this.expanded.has(k)) {
        nodes[k] = { ...nodes[k], loaded: false };
        void this.load(space, path, true);
      } else {
        delete nodes[k];
      }
    }
    this.nodes = nodes;
  }

  /** What this person can see changed, somewhere (lib/live.ts). What is on
   *  screen -- each space's top level and every open folder -- is fetched
   *  again in place: nothing closes, nothing shows as loading, and a level
   *  that fails keeps what it had. What is loaded but closed is only marked
   *  stale, and fetched when it is next opened or its page is. */
  refresh() {
    const nodes = { ...this.nodes };
    let marked = false;
    for (const [k, n] of Object.entries(this.nodes)) {
      if (!n.loaded || n.loading) continue;
      const colon = k.indexOf(':');
      const space = k.slice(0, colon) as Space;
      const path = k.slice(colon + 1);
      if (path === '' || this.expanded.has(k)) {
        void this.#reload(space, path);
      } else if (!n.stale) {
        nodes[k] = { ...n, stale: true };
        marked = true;
      }
    }
    if (marked) this.nodes = nodes;
  }

  async #reload(space: Space, path: string) {
    const k = key(space, path);
    const mine = this.#ask(k);
    try {
      const t = await api.tree(space, path);
      const n = this.nodes[k];
      // Forgotten meanwhile, or asked for again since: the later answer wins.
      if (!n || n.loading || this.#asked.get(k) !== mine) return;
      this.nodes = { ...this.nodes, [k]: { ...n, folders: t.folders, documents: t.documents, error: null, stale: false } };
    } catch {
      // Keeps what it shows; the next change, or coming back to the tab,
      // tries again.
    }
  }
}

export const tree = new TreeStore();
