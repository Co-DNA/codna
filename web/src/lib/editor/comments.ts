import { StateEffect, StateField, type Extension } from '@codemirror/state';
import { Decoration, EditorView, type DecorationSet } from '@codemirror/view';
import { locate } from '../comments';

/* Comments beside a page (docs/adr/0048), in the editor: each open thread's
 * passage is marked in the text being written. The marks follow the text as
 * it is typed -- moved through each change -- so a thread stays on its
 * sentence while the paragraph above it grows. A mark whose text was changed
 * is taken off at once, and the thread said to be not in the text now; if
 * the text comes back (undo), so does the mark. Marks are mark decorations,
 * not widgets: they only style text. */

export interface CommentToMark {
  id: string;
  quote: string;
  prefix: string;
  suffix: string;
  /** Where it was in the saved text, a hint where to look. */
  hint: number;
}

interface Placed {
  id: string;
  quote: string;
  prefix: string;
  suffix: string;
  from: number;
  to: number;
  ok: boolean;
}

interface Marks {
  placed: Placed[];
  active: string | null;
  deco: DecorationSet;
}

export const setComments = StateEffect.define<{ list: CommentToMark[]; active: string | null }>();
export const setActiveComment = StateEffect.define<string | null>();

const norm = (s: string) => s.replace(/\r\n?/g, '\n');

function place(text: string, c: CommentToMark | Placed, hint: number): Placed {
  const quote = norm(c.quote);
  const at = locate(text, quote, norm(c.prefix), norm(c.suffix), hint);
  return at < 0
    ? { id: c.id, quote, prefix: c.prefix, suffix: c.suffix, from: 0, to: 0, ok: false }
    : { id: c.id, quote, prefix: c.prefix, suffix: c.suffix, from: at, to: at + quote.length, ok: true };
}

function decorate(placed: Placed[], active: string | null): DecorationSet {
  const ranges = placed
    .filter((p) => p.ok && p.to > p.from)
    .map((p) =>
      Decoration.mark({
        class: p.id === active ? 'cm-comment-mark cm-comment-active' : 'cm-comment-mark',
        attributes: { 'data-thread': p.id },
      }).range(p.from, p.to),
    );
  return Decoration.set(ranges, true);
}

const marks = StateField.define<Marks>({
  create: () => ({ placed: [], active: null, deco: Decoration.none }),
  update(value, tr) {
    let { placed, active } = value;
    let changed = false;
    if (tr.docChanged) {
      const text = tr.state.doc.toString();
      placed = placed.map((p) => {
        if (p.ok) {
          const from = tr.changes.mapPos(p.from, 1);
          const to = tr.changes.mapPos(p.to, -1);
          if (to > from && tr.state.sliceDoc(from, to) === p.quote) return { ...p, from, to };
        }
        // Changed, or gone before: looked for again, near where it was.
        return place(text, p, tr.changes.mapPos(p.from));
      });
      changed = true;
    }
    for (const e of tr.effects) {
      if (e.is(setComments)) {
        const text = tr.state.doc.toString();
        placed = e.value.list.map((c) => place(text, c, c.hint));
        active = e.value.active;
        changed = true;
      } else if (e.is(setActiveComment)) {
        active = e.value;
        changed = true;
      }
    }
    return changed ? { placed, active, deco: decorate(placed, active) } : value;
  },
  provide: (f) => EditorView.decorations.from(f, (m) => m.deco),
});

/** The ids of the threads whose passage is not in the text now. */
export function unplaced(view: EditorView): string[] {
  return view.state.field(marks, false)?.placed.filter((p) => !p.ok).map((p) => p.id) ?? [];
}

/** Scrolls a thread's passage into view and marks it as the one in hand. */
export function revealComment(view: EditorView, id: string) {
  const p = view.state.field(marks, false)?.placed.find((x) => x.id === id && x.ok);
  view.dispatch({
    effects: [setActiveComment.of(id), ...(p ? [EditorView.scrollIntoView(p.from, { y: 'center' })] : [])],
  });
}

const theme = EditorView.baseTheme({
  '.cm-comment-mark': {
    backgroundColor: 'var(--mark-bg)',
    borderBottom: '2px solid var(--mark-strong, #d9b84a)',
    cursor: 'pointer',
  },
  '.cm-comment-mark.cm-comment-active': {
    backgroundColor: 'color-mix(in srgb, var(--mark-strong, #d9b84a) 35%, transparent)',
  },
});

export interface CommentMarkOptions {
  /** A mark was clicked. */
  onClick?: (id: string) => void;
  /** Which threads are not in the text now, whenever that changes. */
  onPlaced?: (unplaced: string[]) => void;
}

export function commentMarks(o: CommentMarkOptions): Extension {
  let last = '';
  return [
    marks,
    theme,
    EditorView.domEventHandlers({
      click(e) {
        const el = (e.target as Element | null)?.closest?.('.cm-comment-mark') as HTMLElement | null;
        const id = el?.dataset.thread;
        if (id) o.onClick?.(id);
        return false;
      },
    }),
    EditorView.updateListener.of((u) => {
      const now = u.state.field(marks).placed.filter((p) => !p.ok).map((p) => p.id).join(',');
      if (now === last) return;
      last = now;
      o.onPlaced?.(now ? now.split(',') : []);
    }),
  ];
}
