/** No CodeMirror here: Editor.svelte imports this on every document page,
 *  and the reading path must not load the editor (editor/load.ts). */

/** The smallest change that turns `prev` into `next`, or null when they are
 *  the same: what an outside change to the text (a restored draft, "reload
 *  theirs") is applied as, so the cursor and undo history survive it. */
export function minimalChange(prev: string, next: string): { from: number; to: number; insert: string } | null {
  if (prev === next) return null;
  const max = Math.min(prev.length, next.length);
  let from = 0;
  while (from < max && prev.charCodeAt(from) === next.charCodeAt(from)) from++;
  let endPrev = prev.length;
  let endNext = next.length;
  while (endPrev > from && endNext > from && prev.charCodeAt(endPrev - 1) === next.charCodeAt(endNext - 1)) {
    endPrev--;
    endNext--;
  }
  return { from, to: endPrev, insert: next.slice(from, endNext) };
}
