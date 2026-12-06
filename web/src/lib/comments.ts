/* Comments beside a page (docs/adr/0048), on the reading side: what a reader
 * selected found in the markdown, and each thread's passage marked in the
 * rendered page. No CodeMirror here: this runs on the reading path.
 *
 * Reading and markdown are compared by what a reader sees: their visible
 * characters, without whitespace and without the characters markdown uses
 * for its marks (*, _, `, #, >, |, ~, -, [, ], !, \). A link's address, an
 * image, a fence's opening line and an ordered list's numbers are left out
 * of the markdown, since reading shows none of them as text. The same is
 * left out of the reading side's text, so the two line up character by
 * character, and a passage found in one is found in the other. */

import type { CommentThread } from './types';

const STRIP = new Set(['*', '_', '`', '#', '>', '|', '~', '-', '[', ']', '!', '\\', '+', ':']);
const visible = (c: string) => !/\s/.test(c) && !STRIP.has(c);

export interface Projection {
  /** The visible characters... */
  text: string;
  /** ...and where each one is: an offset into the markdown, or the index of
   *  its text node and the offset in it. */
  pos: number[];
}

/** What a reader sees of markdown[from, to), with where each character is. */
export function projectSource(md: string, from = 0, to = md.length): Projection {
  let text = '';
  const pos: number[] = [];
  let i = from;
  let lineStart = true;
  while (i < to) {
    const c = md[i];
    if (lineStart) {
      // A fence's line, language and all.
      const fence = /^[ \t]*(?:`{3,}|~{3,})[^\n]*/.exec(md.slice(i, Math.min(to, i + 400)));
      if (fence) {
        i += fence[0].length;
        continue;
      }
      // An ordered list's number.
      const number = /^[ \t>]*\d{1,9}[.)][ \t]/.exec(md.slice(i, Math.min(to, i + 16)));
      if (number) {
        i += number[0].length;
        lineStart = false;
        continue;
      }
    }
    if (c === '\n') {
      lineStart = true;
      i++;
      continue;
    }
    if (c !== ' ' && c !== '\t' && c !== '>') lineStart = false;
    // An image: nothing of it is text.
    if (c === '!' && md[i + 1] === '[') {
      const end = md.indexOf(')', md.indexOf('](', i));
      if (md.indexOf('](', i) > 0 && end > 0 && end < to) {
        i = end + 1;
        continue;
      }
    }
    // A link's address.
    if (c === ']' && md[i + 1] === '(') {
      const end = md.indexOf(')', i + 2);
      if (end > 0 && end < to) {
        i = end + 1;
        continue;
      }
    }
    if (visible(c)) {
      text += c;
      pos.push(i);
    }
    i++;
  }
  return { text, pos };
}

/** The visible text of some DOM text nodes, with which node and where. */
export function projectNodes(nodes: Text[]): { text: string; node: number[]; offset: number[] } {
  let text = '';
  const node: number[] = [];
  const offset: number[] = [];
  nodes.forEach((n, k) => {
    const s = n.data;
    for (let j = 0; j < s.length; j++) {
      if (visible(s[j])) {
        text += s[j];
        node.push(k);
        offset.push(j);
      }
    }
  });
  return { text, node, offset };
}

/** The occurrence of needle in hay nearest to `near`, or -1. */
export function nearest(hay: string, needle: string, near: number): number {
  if (!needle) return -1;
  let best = -1;
  for (let i = hay.indexOf(needle); i >= 0; i = hay.indexOf(needle, i + 1)) {
    if (best < 0 || Math.abs(i - near) < Math.abs(best - near)) best = i;
  }
  return best;
}

/** markdown offsets with "\r\n" counted as one character, as the reading
 *  view's blocks count them. */
export function normalised(md: string, at: number): number {
  let crs = 0;
  for (let i = md.indexOf('\r\n'); i >= 0 && i < at; i = md.indexOf('\r\n', i + 2)) crs++;
  return at - crs;
}

/** The other way: a normalised offset back into md. */
export function denormalised(md: string, at: number): number {
  let n = 0;
  for (let i = 0; i < md.length; i++) {
    if (n === at) return i;
    if (md[i] === '\r' && md[i + 1] === '\n') continue;
    n++;
  }
  return md.length;
}

function textNodes(root: Node): Text[] {
  const out: Text[] = [];
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n = walk.nextNode(); n; n = walk.nextNode()) out.push(n as Text);
  return out;
}

function blocksOf(prose: HTMLElement): HTMLElement[] {
  return Array.from(prose.querySelectorAll<HTMLElement>(':scope > [data-md-from], :scope > * > [data-md-from]'))
    .filter((b, _, all) => !all.some((o) => o !== b && o.contains(b)));
}

const span = (b: HTMLElement) => ({ from: Number(b.dataset.mdFrom), to: Number(b.dataset.mdTo) });

/** A passage a reader selected, as markdown: where it starts and ends in
 *  the page's text (UTF-16, as the page has it), and its text. Null when
 *  the selection is not inside the page's blocks. */
export function selectionInSource(prose: HTMLElement, md: string, range: Range): { start: number; end: number; quote: string } | null {
  const norm = md.replace(/\r\n?/g, '\n');
  const blocks = blocksOf(prose).filter((b) => range.intersectsNode(b));
  if (blocks.length === 0) return null;
  const from = span(blocks[0]).from;
  const to = span(blocks[blocks.length - 1]).to;
  if (!Number.isFinite(from) || !Number.isFinite(to)) return null;

  // The reading side: the blocks' text, and where the selection starts in it.
  const nodes = blocks.flatMap((b) => textNodes(b));
  const seen = projectNodes(nodes);
  const selected = Array.from(range.toString()).filter(visible).join('');
  if (!selected) return null;
  let before = 0;
  for (let k = 0; k < seen.text.length; k++) {
    const node = nodes[seen.node[k]];
    const cmp = range.comparePoint(node, seen.offset[k]);
    if (cmp >= 0) break;
    before++;
  }

  const source = projectSource(norm, from, to);
  const at = nearest(source.text, selected, before);
  if (at < 0) return null;
  const start = source.pos[at];
  const end = source.pos[at + selected.length - 1] + 1;
  const quote = norm.slice(start, end);
  const realStart = denormalised(md, start);
  return { start: realStart, end: denormalised(md, end), quote: md.slice(realStart, denormalised(md, end)) || quote };
}

/** Marks each open, placed thread's passage in the rendered page with
 *  <mark class="comment-mark" data-thread="…">, and takes away old marks
 *  first. Returns the ids it could mark. */
export function markThreads(prose: HTMLElement, md: string, threads: CommentThread[], active?: string | null): Set<string> {
  for (const m of Array.from(prose.querySelectorAll('mark.comment-mark'))) {
    m.replaceWith(...Array.from(m.childNodes));
  }
  prose.normalize();
  const marked = new Set<string>();
  const norm = md.replace(/\r\n?/g, '\n');
  const blocks = blocksOf(prose);
  for (const t of threads) {
    if (t.status !== 'open' || t.detached || t.quote === null) continue;
    const start = normalised(md, t.start);
    const end = normalised(md, t.end);
    const inside = blocks.filter((b) => {
      const s = span(b);
      return s.from < end && s.to > start;
    });
    if (inside.length === 0) continue;
    const from = span(inside[0]).from;
    const to = span(inside[inside.length - 1]).to;
    const source = projectSource(norm, from, to);
    let first = -1;
    let want = '';
    source.pos.forEach((p, k) => {
      if (p >= start && p < end) {
        if (first < 0) first = k;
        want += source.text[k];
      }
    });
    if (!want) continue;
    const nodes = inside.flatMap((b) => textNodes(b));
    const seen = projectNodes(nodes);
    const at = nearest(seen.text, want, first);
    if (at < 0) continue;
    // Each text node's part, wrapped from the last, so offsets hold.
    const parts = new Map<number, [number, number]>();
    for (let k = at; k < at + want.length; k++) {
      const n = seen.node[k];
      const o = seen.offset[k];
      const was = parts.get(n);
      parts.set(n, was ? [was[0], o + 1] : [o, o + 1]);
    }
    // Spaces between the passage's words, where one node ends and the next
    // begins, are the passage's too: the mark has no gaps.
    const order = Array.from(parts.keys());
    order.forEach((n, k) => {
      const [a, b] = parts.get(n)!;
      const data = nodes[n].data;
      const end = k < order.length - 1 && data.slice(b).trim() === '' ? data.length : b;
      const start = k > 0 && data.slice(0, a).trim() === '' ? 0 : a;
      parts.set(n, [start, end]);
    });
    for (const [n, [a, b]] of Array.from(parts.entries()).reverse()) {
      const node = nodes[n];
      const r = document.createRange();
      r.setStart(node, a);
      r.setEnd(node, b);
      const mark = document.createElement('mark');
      mark.className = 'comment-mark';
      if (t.id === active) mark.classList.add('active');
      mark.dataset.thread = t.id;
      try {
        r.surroundContents(mark);
      } catch {
        continue;
      }
    }
    marked.add(t.id);
  }
  return marked;
}

/** Where a quote is in text now, as the server finds it (internal/comment):
 *  the occurrence whose surroundings match best, then the nearest to hint.
 *  -1 when it is gone. For the editor, whose text may differ from what was
 *  saved. */
export function locate(text: string, quote: string, prefix: string, suffix: string, hint: number): number {
  if (!quote) return -1;
  let best = -1;
  let bestScore = -1;
  let bestDist = 0;
  for (let at = text.indexOf(quote); at >= 0; at = text.indexOf(quote, at + 1)) {
    let score = 0;
    while (score < prefix.length && score < at && text[at - 1 - score] === prefix[prefix.length - 1 - score]) score++;
    let s2 = 0;
    const after = at + quote.length;
    while (s2 < suffix.length && after + s2 < text.length && text[after + s2] === suffix[s2]) s2++;
    score += s2;
    const dist = hint >= 0 ? Math.abs(at - hint) : 0;
    if (score > bestScore || (score === bestScore && dist < bestDist)) {
      best = at;
      bestScore = score;
      bestDist = dist;
    }
  }
  return best;
}

/** A quote as a reader reads it: markdown's inline marks and link
 *  addresses left out, for showing in a list. */
export function readable(md: string): string {
  return md
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/(\*\*|__|~~|`)/g, '')
    .replace(/(^|\s)[*_](\S)/g, '$1$2')
    .replace(/(\S)[*_](?=\s|$|[.,;:!?])/g, '$1')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/^\s*(?:[-*+]|\d+[.)])\s+/gm, '');
}

/** A thread's first line, for a list: its first comment, cut short. */
export function firstWords(text: string, n = 120): string {
  const s = text.replace(/\s+/g, ' ').trim();
  return s.length > n ? s.slice(0, n - 1) + '…' : s;
}
