/* Clicking into the text to edit it, on the reading side: where the click
 * landed, said in a way the editor can find again in the markdown.
 *
 * No CodeMirror here -- this runs on the reading path (editor/load.ts).
 *
 * A place is the block it is in (each top-level block of the reading view
 * carries data-md-from and data-md-to, markdown.ts), the visible characters
 * on either side of it, and how far through the block it is. Whitespace is
 * left out of the comparison, so soft line breaks, indentation and table
 * padding -- which reading and the markdown lay out differently -- do not
 * matter. `top` is where the line is on screen, so the editor can open with
 * it in the same place. */

export interface TextAnchor {
  block: { from: number; to: number } | null;
  /** Up to 32 visible characters before the place, and after it. */
  before: string;
  after: string;
  /** How far through the block's visible text the place is, 0 to 1. */
  ratio: number;
  /** Whether the place directly follows a visible character (the end of a
   *  word) rather than starting one. */
  joined: boolean;
  /** The line's top, in viewport pixels. */
  top: number;
}

/** Where the editor's cursor was, to show the same line on leaving. */
export interface ExitAnchor {
  pos: number;
  top: number;
  before: string;
  after: string;
}

const strip = (s: string) => s.replace(/\s+/g, '');

function caretAt(x: number, y: number): { node: Node; offset: number } | null {
  const doc = document as Document & {
    caretPositionFromPoint?: (x: number, y: number) => { offsetNode: Node; offset: number } | null;
    caretRangeFromPoint?: (x: number, y: number) => Range | null;
  };
  const position = doc.caretPositionFromPoint?.(x, y);
  if (position) return { node: position.offsetNode, offset: position.offset };
  const range = doc.caretRangeFromPoint?.(x, y);
  return range ? { node: range.startContainer, offset: range.startOffset } : null;
}

function blockOf(prose: HTMLElement, node: Node): HTMLElement | null {
  const el = node.nodeType === Node.ELEMENT_NODE ? (node as Element) : node.parentElement;
  const block = el?.closest<HTMLElement>('[data-md-from]') ?? null;
  return block && prose.contains(block) ? block : null;
}

function rangeOf(block: HTMLElement | null): TextAnchor['block'] {
  if (!block) return null;
  const from = Number(block.dataset.mdFrom);
  const to = Number(block.dataset.mdTo);
  return Number.isFinite(from) && Number.isFinite(to) ? { from, to } : null;
}

/** The place in `prose` under the point (x, y), or null if there is none. */
export function anchorAtPoint(prose: HTMLElement, x: number, y: number): TextAnchor | null {
  const caret = caretAt(x, y);
  if (!caret || !prose.contains(caret.node)) return null;
  const block = blockOf(prose, caret.node);
  const root = block ?? prose;

  const head = document.createRange();
  head.setStart(root, 0);
  head.setEnd(caret.node, caret.offset);
  const prefix = head.toString();
  const all = root.textContent ?? '';
  const visibleBefore = strip(prefix);
  const visibleAll = strip(all);

  const point = document.createRange();
  point.setStart(caret.node, caret.offset);
  point.collapse(true);
  const rect = point.getClientRects()[0] ?? point.getBoundingClientRect();
  const top = rect && rect.height > 0 ? rect.top : y;

  return {
    block: rangeOf(block),
    before: visibleBefore.slice(-32),
    after: strip(all.slice(prefix.length)).slice(0, 32),
    ratio: visibleAll.length ? visibleBefore.length / visibleAll.length : 0,
    joined: /\S$/.test(prefix),
    top,
  };
}

/** The first block at the top of the viewport, for editing that starts from
 *  a key or a button rather than a click: that block stays where it is. */
export function topVisibleAnchor(prose: HTMLElement, below = 0): TextAnchor | null {
  for (const block of Array.from(prose.querySelectorAll<HTMLElement>('[data-md-from]'))) {
    const rect = block.getBoundingClientRect();
    if (rect.bottom <= below) continue;
    return { block: rangeOf(block), before: '', after: strip(block.textContent ?? '').slice(0, 32), ratio: 0, joined: false, top: rect.top };
  }
  return null;
}

/** Where on screen the reading view shows the editor's place, to scroll back
 *  to it on leaving: the character itself when it can be found, else its
 *  block, else nothing. */
export function locate(prose: HTMLElement, at: ExitAnchor): DOMRect | null {
  const blocks = Array.from(prose.querySelectorAll<HTMLElement>('[data-md-from]'));
  let block: HTMLElement | undefined;
  for (const b of blocks) {
    if (Number(b.dataset.mdFrom) <= at.pos) block = b;
    else break;
  }
  if (!block) return null;

  // The block's visible characters, each with where it is in the DOM.
  const chars: { node: Text; offset: number }[] = [];
  let text = '';
  const walker = document.createTreeWalker(block, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode() as Text | null; n; n = walker.nextNode() as Text | null) {
    for (let i = 0; i < n.data.length; i++) {
      if (!/\s/.test(n.data[i])) {
        text += n.data[i];
        chars.push({ node: n, offset: i });
      }
    }
  }
  let k = at.before || at.after ? text.indexOf(at.before + at.after) : -1;
  if (k >= 0) k += at.before.length;
  else if (at.after) k = text.indexOf(at.after);
  if (k >= 0 && k < chars.length) {
    const range = document.createRange();
    range.setStart(chars[k].node, chars[k].offset);
    range.setEnd(chars[k].node, chars[k].offset + 1);
    const rect = range.getBoundingClientRect();
    if (rect.height > 0) return rect;
  }
  return block.getBoundingClientRect();
}
