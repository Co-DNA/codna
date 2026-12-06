import { ensureSyntaxTree, syntaxTree } from '@codemirror/language';
import type { EditorState } from '@codemirror/state';
import type { EditorView } from '@codemirror/view';
import type { ExitAnchor, TextAnchor } from './anchor';

/* Clicking into the text to edit it, on the editor side: the place the reader
 * clicked (anchor.ts) found again in the markdown.
 *
 * `project` says what a reader sees of a stretch of markdown -- its visible
 * characters, without the marks (**, #, [ ](url), backticks, fences...) and
 * without whitespace -- and where each one is in the source. The click's
 * surrounding characters are looked for in that, so the cursor lands on the
 * same character the reader pointed at, whatever markup sits around it. */

/** Nodes whose text a reader never sees. */
const MARKS = new Set([
  'HeaderMark', 'QuoteMark', 'ListMark', 'TaskMarker', 'EmphasisMark', 'StrikethroughMark',
  'CodeMark', 'CodeInfo', 'LinkMark', 'LinkTitle', 'TableDelimiter', 'HTMLTag', 'Comment',
  'CommentBlock', 'ProcessingInstructionBlock', 'HorizontalRule', 'LinkReference', 'Image',
]);

export interface Projection {
  text: string;
  /** The source position of each character of `text`... */
  pos: number[];
  /** ...and just after it: the end of an entity such as &amp; for its "&". */
  end: number[];
}

function decodeEntity(entity: string): string {
  const doc = new DOMParser().parseFromString(entity, 'text/html');
  return doc.body.textContent ?? '';
}

/** What a reader sees of [from, to), whitespace left out, with where each
 *  character is in the markdown. */
export function project(state: EditorState, from: number, to: number): Projection {
  // Parsed far enough to cover the stretch, within a moment; else as far as
  // parsing has got, which near the top of a page is always enough.
  const tree = ensureSyntaxTree(state, to, 200) ?? syntaxTree(state);
  const skip: { from: number; to: number }[] = [];
  const entities = new Map<number, { to: number; text: string }>();
  tree.iterate({
    from,
    to,
    enter: (n) => {
      if (MARKS.has(n.name)) {
        skip.push({ from: n.from, to: n.to });
        return false;
      }
      // A link's address; a bare address is read as it is.
      if (n.name === 'URL' && (n.node.parent?.name === 'Link' || n.node.parent?.name === 'Image')) {
        skip.push({ from: n.from, to: n.to });
        return false;
      }
      if (n.name === 'Escape') skip.push({ from: n.from, to: n.from + 1 });
      if (n.name === 'Entity') entities.set(n.from, { to: n.to, text: decodeEntity(state.sliceDoc(n.from, n.to)) });
    },
  });
  skip.sort((a, b) => a.from - b.from);

  let text = '';
  const pos: number[] = [];
  const end: number[] = [];
  const source = state.sliceDoc(from, to);
  let s = 0;
  for (let i = 0; i < source.length; i++) {
    const at = from + i;
    while (s < skip.length && skip[s].to <= at) s++;
    if (s < skip.length && skip[s].from <= at) continue;
    const entity = entities.get(at);
    if (entity) {
      for (const ch of entity.text) {
        if (/\s/.test(ch)) continue;
        text += ch;
        pos.push(at);
        end.push(entity.to);
      }
      i += entity.to - at - 1;
      continue;
    }
    if (/\s/.test(source[i])) continue;
    text += source[i];
    pos.push(at);
    end.push(at + 1);
  }
  return { text, pos, end };
}

/** The markdown position for a reader's click: always one a reader sees, so
 *  typing there lands where they pointed. */
export function resolveAnchor(state: EditorState, a: TextAnchor): number {
  const range = a.block && a.block.to <= state.doc.length ? a.block : { from: 0, to: state.doc.length };
  const { text, pos, end } = project(state, range.from, range.to);
  if (pos.length === 0) return range.from;
  const expected = a.ratio * text.length;
  // At the end of a word, just after its last character -- inside a closing
  // ** rather than past it, as a reader pointing there means; at the start
  // of one, on its first.
  const at = (k: number) => {
    if (a.joined && k > 0) return end[k - 1];
    return k < pos.length ? pos[k] : end[end.length - 1];
  };

  const tries: [string, string][] = [
    [a.before, a.after],
    [a.before.slice(-12), a.after.slice(0, 12)],
    ['', a.after.slice(0, 12)],
    [a.before.slice(-12), ''],
  ];
  for (const [before, after] of tries) {
    const needle = before + after;
    if (!needle) continue;
    let best = -1;
    let distance = Infinity;
    for (let i = text.indexOf(needle); i >= 0; i = text.indexOf(needle, i + 1)) {
      const k = i + before.length;
      const d = Math.abs(k - expected);
      if (d < distance) {
        best = k;
        distance = d;
      }
    }
    if (best >= 0) return at(best);
  }
  return at(Math.min(pos.length, Math.max(0, Math.round(expected))));
}

/** Where the cursor starts when nothing was clicked: the first character a
 *  reader sees, after a heading's # or a list's bullet, never before them --
 *  on the line at `from`, which is past anything live preview hides. */
export function visibleStart(state: EditorState, from = 0): number {
  const first = state.doc.lineAt(from);
  const { pos } = project(state, first.from, Math.min(state.doc.length, first.to + 1));
  return pos.length ? pos[0] : first.from;
}

/** Where the cursor is, to show the same line on leaving: the cursor if it is
 *  on screen, else the line at the top of the screen. */
export function exitAnchorOf(view: EditorView): ExitAnchor {
  const state = view.state;
  let at = state.selection.main.head;
  let top: number | null = null;
  const coords = view.coordsAtPos(at);
  if (coords && coords.top >= 0 && coords.bottom <= window.innerHeight) top = coords.top;
  else {
    const line = view.lineBlockAtHeight(Math.max(0, -view.documentTop));
    at = line.from;
    top = view.documentTop + line.top;
  }
  const line = state.doc.lineAt(at);
  const { text, pos } = project(state, line.from, line.to);
  let k = pos.findIndex((p) => p >= at);
  if (k < 0) k = pos.length;
  return { pos: at, top, before: text.slice(Math.max(0, k - 12), k), after: text.slice(k, k + 12) };
}
