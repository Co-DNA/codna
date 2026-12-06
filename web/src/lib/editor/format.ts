import { isolateHistory } from '@codemirror/commands';
import { syntaxTree } from '@codemirror/language';
import { EditorSelection, type ChangeSpec, type EditorState, type SelectionRange, type StateCommand } from '@codemirror/state';
import type { SyntaxNode } from '@lezer/common';
import { inLiteral } from './syntax';

/* Formatting: bold, italic, struck, code, headings and list indentation, as
 * the smallest edits to the markdown -- marks added or removed around what
 * is selected, a line's # prefix changed, spaces put before a list item. The
 * text in between is never retyped (ADR 0006), and what was selected stays
 * selected. */

export type InlineKind = 'StrongEmphasis' | 'Emphasis' | 'Strikethrough';
const MARK: Record<InlineKind, string> = { StrongEmphasis: '**', Emphasis: '*', Strikethrough: '~~' };
const MARK_NODE: Record<InlineKind, string> = { StrongEmphasis: 'EmphasisMark', Emphasis: 'EmphasisMark', Strikethrough: 'StrikethroughMark' };

const userEvent = 'input.format';

/** The innermost node named `name` around `pos`, looking from both sides. */
function around(state: EditorState, pos: number, name: string): SyntaxNode | null {
  const tree = syntaxTree(state);
  for (const side of [1, -1] as const) {
    for (let n: SyntaxNode | null = tree.resolveInner(pos, side); n; n = n.parent) {
      if (n.name === name && n.from <= pos && n.to >= pos) return n;
    }
  }
  return null;
}

/** The marks that open and close a node (its first and last mark child). */
function marksOf(node: SyntaxNode, markName: string): [SyntaxNode, SyntaxNode] | null {
  const marks = node.getChildren(markName);
  return marks.length >= 2 ? [marks[0], marks[marks.length - 1]] : null;
}

/** Whether the selection sits inside a span of this kind, for the toolbar's
 *  pressed state. */
export function isActive(state: EditorState, kind: InlineKind | 'InlineCode', range: SelectionRange = state.selection.main): boolean {
  const node = around(state, range.from, kind);
  return Boolean(node && node.to >= range.to);
}

function trimmed(state: EditorState, from: number, to: number): [number, number] {
  const text = state.sliceDoc(from, to);
  const lead = text.length - text.trimStart().length;
  const trail = text.length - text.trimEnd().length;
  return lead + trail >= text.length ? [from, to] : [from + lead, to - trail];
}

function inlineRange(state: EditorState, range: SelectionRange, kind: InlineKind): { changes: ChangeSpec[]; range: SelectionRange } {
  const mark = MARK[kind];
  const markName = MARK_NODE[kind];

  if (range.empty) {
    // In a span already: take its marks away.
    const inside = around(state, range.head, kind);
    const marks = inside && marksOf(inside, markName);
    if (inside && marks) {
      const changes = [{ from: marks[0].from, to: marks[0].to }, { from: marks[1].from, to: marks[1].to }];
      return { changes, range: EditorSelection.cursor(state.changes(changes).mapPos(range.head, -1)) };
    }
    // On a word: the word.
    const word = state.wordAt(range.head);
    if (word) return inlineRange(state, EditorSelection.range(word.from, word.to), kind);
    // Nowhere: a pair of marks to type between.
    return { changes: [{ from: range.head, insert: mark + mark }], range: EditorSelection.cursor(range.head + mark.length) };
  }

  const [from, to] = trimmed(state, range.from, range.to);
  const holder = around(state, from, kind);
  const marks = holder && marksOf(holder, markName);
  if (holder && marks && holder.to >= to) {
    const contentFrom = marks[0].to;
    const contentTo = marks[1].from;
    let changes: ChangeSpec[];
    if (from <= contentFrom && to >= contentTo) {
      // All of it: no longer bold.
      changes = [{ from: marks[0].from, to: marks[0].to }, { from: marks[1].from, to: marks[1].to }];
    } else if (from <= contentFrom) {
      // Its start: the span now begins after the selection.
      changes = [{ from: marks[0].from, to: marks[0].to }, { from: to, insert: mark }];
    } else if (to >= contentTo) {
      // Its end: the span now ends before the selection.
      changes = [{ from, insert: mark }, { from: marks[1].from, to: marks[1].to }];
    } else {
      // Its middle: split in two around the selection.
      changes = [{ from, insert: mark }, { from: to, insert: mark }];
    }
    const set = state.changes(changes);
    return { changes, range: EditorSelection.range(set.mapPos(from, 1), set.mapPos(to, -1)) };
  }

  // Not in one: wrap, taking in any span of the kind that the selection
  // overlaps, so bold never nests in bold.
  let wrapFrom = from;
  let wrapTo = to;
  const changes: ChangeSpec[] = [];
  syntaxTree(state).iterate({
    from,
    to,
    enter: (n) => {
      if (n.name !== kind) return;
      const m = marksOf(n.node, markName);
      if (!m) return false;
      wrapFrom = Math.min(wrapFrom, n.from);
      wrapTo = Math.max(wrapTo, n.to);
      changes.push({ from: m[0].from, to: m[0].to }, { from: m[1].from, to: m[1].to });
      return false;
    },
  });
  changes.push({ from: wrapFrom, insert: mark }, { from: wrapTo, insert: mark });
  const set = state.changes(changes);
  return { changes, range: EditorSelection.range(set.mapPos(from, 1), set.mapPos(to, -1)) };
}

/** Bold, italic or struck through: on, off, or split, for each selection. */
export function toggleInline(kind: InlineKind): StateCommand {
  return ({ state, dispatch }) => {
    if (state.selection.ranges.some((r) => inLiteral(state, r.head))) return true;
    const tr = state.changeByRange((range) => inlineRange(state, range, kind));
    dispatch(state.update(tr, { scrollIntoView: true, userEvent, annotations: isolateHistory.of('full') }));
    return true;
  };
}

/** Inline code. Its fence is longer than any run of backticks in what it
 *  wraps, and padded with a space where the code starts or ends with one. */
export const toggleInlineCode: StateCommand = ({ state, dispatch }) => {
  const tr = state.changeByRange((range) => {
    const inside = around(state, range.head, 'InlineCode');
    const marks = inside && marksOf(inside, 'CodeMark');
    if (inside && marks) {
      const changes = [{ from: marks[0].from, to: marks[0].to }, { from: marks[1].from, to: marks[1].to }];
      const set = state.changes(changes);
      return { changes, range: EditorSelection.range(set.mapPos(range.anchor, -1), set.mapPos(range.head, -1)) };
    }
    let [from, to] = range.empty ? [range.head, range.head] : trimmed(state, range.from, range.to);
    if (range.empty) {
      const word = state.wordAt(range.head);
      if (word) [from, to] = [word.from, word.to];
    }
    const code = state.sliceDoc(from, to);
    const longest = Math.max(0, ...(code.match(/`+/g) ?? []).map((run) => run.length));
    const fence = '`'.repeat(longest + 1);
    const pad = code.startsWith('`') || code.endsWith('`') ? ' ' : '';
    const changes = [{ from, insert: fence + pad }, { from: to, insert: pad + fence }];
    const set = state.changes(changes);
    return { changes, range: EditorSelection.range(set.mapPos(from, 1), set.mapPos(to, -1)) };
  });
  dispatch(state.update(tr, { scrollIntoView: true, userEvent, annotations: isolateHistory.of('full') }));
  return true;
};

// A quote's ">" stays in front; the heading's # go after it.
const LINE_PREFIX = /^((?:[ \t]*>[ \t]?)*)([ \t]{0,3})(#{1,6}(?:[ \t]+|$))?/;
const LIST_LINE = /^(?:[ \t]*>[ \t]?)*[ \t]*(?:[-*+]|\d{1,9}[.)])(?:[ \t]|$)/;

/** The heading level of the line holding `pos`, 0 for none. */
export function headingLevel(state: EditorState, pos: number): number {
  const m = LINE_PREFIX.exec(state.doc.lineAt(pos).text);
  return m?.[3] ? m[3].trim().length : 0;
}

/** Makes each selected line a heading of `level`, or plain text with 0; a
 *  line already at that level goes back to plain text. */
export function setHeading(level: number): StateCommand {
  return ({ state, dispatch }) => {
    const lines = new Set<number>();
    for (const r of state.selection.ranges) {
      for (let n = state.doc.lineAt(r.from).number; n <= state.doc.lineAt(r.to).number; n++) lines.add(n);
    }
    const target = level > 0 && [...lines].every((n) => headingLevel(state, state.doc.line(n).from) === level) ? 0 : level;
    const changes: ChangeSpec[] = [];
    for (const n of lines) {
      const line = state.doc.line(n);
      // Code stays code; a list item stays a list item.
      if (inLiteral(state, line.from + 1) || LIST_LINE.test(line.text)) continue;
      const m = LINE_PREFIX.exec(line.text)!;
      const at = line.from + m[1].length + m[2].length;
      changes.push({ from: at, to: at + (m[3]?.length ?? 0), insert: target ? '#'.repeat(target) + ' ' : '' });
    }
    if (changes.length === 0) return true;
    dispatch(state.update({ changes }, { scrollIntoView: true, userEvent, annotations: isolateHistory.of('full') }));
    return true;
  };
}

/** The list item a line starts, if it starts one. */
function itemOnLine(state: EditorState, lineFrom: number): SyntaxNode | null {
  const line = state.doc.lineAt(lineFrom);
  const text = line.text;
  const lead = text.length - text.trimStart().length;
  for (let n: SyntaxNode | null = syntaxTree(state).resolveInner(line.from + lead, 1); n; n = n.parent) {
    if (n.name === 'ListItem') return n.from >= line.from ? n : null;
  }
  return null;
}

/** How far a nested item steps in under `item`: the width of its marker and
 *  the space after it ("- " is 2, "10. " is 4). */
function stepOf(state: EditorState, item: SyntaxNode): number {
  const mark = item.getChild('ListMark');
  if (!mark) return 2;
  const after = state.sliceDoc(mark.to, mark.to + 1) === ' ' ? 1 : 0;
  return mark.to + after - mark.from;
}

/** The selected items, each with every line it holds -- its nested items
 *  move with it. Null when no selected line starts a list item. */
function selectedItems(state: EditorState): { item: SyntaxNode; lines: number[] }[] | null {
  const items = new Map<number, { item: SyntaxNode; lines: number[] }>();
  let inList = false;
  for (const r of state.selection.ranges) {
    for (let n = state.doc.lineAt(r.from).number; n <= state.doc.lineAt(r.to).number; n++) {
      const item = itemOnLine(state, state.doc.line(n).from);
      if (!item) continue;
      inList = true;
      if (items.has(item.from)) continue;
      const first = state.doc.lineAt(item.from).number;
      const last = state.doc.lineAt(Math.max(item.from, item.to - 1)).number;
      items.set(item.from, { item, lines: Array.from({ length: last - first + 1 }, (_, i) => first + i) });
    }
  }
  return inList ? [...items.values()] : null;
}

/** Changes per line, once each, whichever selected items share it. */
function eachLineOnce(state: EditorState, picked: { item: SyntaxNode; lines: number[] }[], change: (line: { from: number; text: string }, item: SyntaxNode) => ChangeSpec | null): ChangeSpec[] {
  const done = new Set<number>();
  const changes: ChangeSpec[] = [];
  for (const { item, lines } of picked) {
    for (const n of lines) {
      if (done.has(n)) continue;
      done.add(n);
      const c = change(state.doc.line(n), item);
      if (c) changes.push(c);
    }
  }
  return changes;
}

/** Tab in a list: the selected items, with what they hold, move in under the
 *  item above them. Anywhere else, Tab leaves the editor as it would a text
 *  box. */
export const indentListItem: StateCommand = ({ state, dispatch }) => {
  const picked = selectedItems(state);
  if (!picked) return false;
  // Only under an item above: a first item has nothing to go under.
  const movable = picked.filter(({ item }) => item.prevSibling?.name === 'ListItem');
  const changes = eachLineOnce(state, movable, (line, item) => ({ from: line.from, insert: ' '.repeat(stepOf(state, item.prevSibling!)) }));
  if (changes.length) dispatch(state.update({ changes }, { userEvent, annotations: isolateHistory.of('full') }));
  return true;
};

/** Shift-Tab in a list: the selected items, with what they hold, move out a
 *  level. */
export const outdentListItem: StateCommand = ({ state, dispatch }) => {
  const picked = selectedItems(state);
  if (!picked) return false;
  const changes = eachLineOnce(state, picked, (line, item) => {
    const lead = line.text.length - line.text.trimStart().length;
    const parentItem = item.parent?.parent;
    const step = parentItem?.name === 'ListItem' ? stepOf(state, parentItem) : 0;
    const cut = Math.min(lead, step);
    return cut > 0 ? { from: line.from, to: line.from + cut } : null;
  });
  if (changes.length) dispatch(state.update({ changes }, { userEvent, annotations: isolateHistory.of('full') }));
  return true;
};
