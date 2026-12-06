import { slugify } from './address';
import { folderName, placeName } from './spaces';

/** How far apart two paths are, in single-character edits. For "did you
 *  mean": short paths, so the plain table is fast enough. */
export function distance(a: string, b: string): number {
  const prev = Array.from({ length: b.length + 1 }, (_, j) => j);
  for (let i = 1; i <= a.length; i++) {
    let diag = prev[0];
    prev[0] = i;
    for (let j = 1; j <= b.length; j++) {
      const keep = prev[j];
      prev[j] = Math.min(prev[j] + 1, prev[j - 1] + 1, diag + (a[i - 1] === b[j - 1] ? 0 : 1));
      diag = keep;
    }
  }
  return prev[b.length];
}

/** The existing folder a new path most likely meant, if one is close: a
 *  slip of a letter or two, never a different word. */
export function nearest(path: string, folders: readonly string[]): string | null {
  let best: string | null = null;
  let least = Infinity;
  for (const f of folders) {
    const d = distance(path, f);
    if (d < least) {
      least = d;
      best = f;
    }
  }
  const allowed = Math.max(1, Math.min(3, Math.floor(path.length / 4)));
  return best !== null && least > 0 && least <= allowed ? best : null;
}

/* --- Making a folder ------------------------------------------------------
 *
 * A folder is only the pages whose address starts with it, so one is made by
 * making its first page: its introduction, <folder>/index. What is decided
 * here is where that would be, before anything is sent. */

/** How deep a path may go (domain.NormalizePath keeps twelve segments). */
const MAX_DEPTH = 12;

export type FolderPlan =
  /** It can be made, at `path`; `meant` is a folder beside it one slip of a
   *  letter away, which the person may have been after. */
  | { ok: true; path: string; meant: string | null }
  /** It cannot: no name was given, a folder is already at `path`, or the
   *  place is as deep as addresses go. */
  | { ok: false; why: 'empty' | 'exists' | 'deep'; path?: string };

/** What making a folder called `name` inside `parent` ("" for the top of a
 *  space) comes to, given the paths of the folders already in the space. The
 *  name becomes one segment of an address, as a page's title becomes its
 *  slug: "Customer Success" is customer-success. */
export function planFolder(name: string, parent: string, existing: readonly string[]): FolderPlan {
  const slug = slugify(name);
  if (!slug) return { ok: false, why: 'empty' };
  const path = parent ? `${parent}/${slug}` : slug;
  if (path.split('/').length > MAX_DEPTH) return { ok: false, why: 'deep' };
  if (existing.includes(path)) return { ok: false, why: 'exists', path };
  // Only a folder in the same place is a likely slip; one of a similar name
  // somewhere else in the space is another folder.
  const beside = existing.filter((f) => f.split('/').slice(0, -1).join('/') === parent);
  return { ok: true, path, meant: nearest(path, beside) };
}

/* --- Finding a folder by its name ----------------------------------------- */

export interface FolderRef {
  space: string;
  path: string;
}

/** The folders a few typed words find. Every word has to be somewhere in
 *  the folder's place as people read it ("Ops › Runbooks") or as its path
 *  spells it; a folder whose own name is what was typed comes first, then
 *  one whose name starts with it, then the rest, the shallowest first. */
export function findFolders<T extends FolderRef>(query: string, folders: readonly T[], limit = 5): T[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return [];
  const typed = words.join(' ');
  const found: { folder: T; rank: number; depth: number }[] = [];
  for (const folder of folders) {
    const place = `${placeName(folder.space, folder.path)} ${folder.path}`.toLowerCase();
    if (!words.every((w) => place.includes(w))) continue;
    const name = folderName(folder.space, folder.path).toLowerCase();
    const rank = name === typed ? 0 : name.startsWith(typed) ? 1 : name.includes(typed) ? 2 : 3;
    found.push({ folder, rank, depth: folder.path.split('/').length });
  }
  found.sort((a, b) => a.rank - b.rank || a.depth - b.depth || a.folder.path.localeCompare(b.folder.path));
  return found.slice(0, limit).map((f) => f.folder);
}
