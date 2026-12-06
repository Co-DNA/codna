import { syntaxTree } from '@codemirror/language';
import { isolateHistory } from '@codemirror/commands';
import { Facet, StateField, type EditorState, type Range } from '@codemirror/state';
import { Decoration, EditorView, ViewPlugin, WidgetType, type DecorationSet, type ViewUpdate } from '@codemirror/view';
import { editorFocus, focusTracking } from './focus';
import type { SyntaxNode, Tree } from '@lezer/common';
import { docHref, formatAddress, parseAddress, resolveHref } from '$lib/address';

/* Live preview: the markdown is shown as it will read -- headings large,
 * emphasis emphasised, links as their words, bullets and checkboxes -- and its
 * syntax appears only where the cursor is, so it can be edited. Nothing here
 * changes the text: the marks are hidden, never removed, and every edit a
 * person makes is to the markdown itself (ADR 0006).
 *
 * Rules, so the page holds still while writing:
 * - Inline marks (**, *, ~~, `) show while a cursor or selection end touches
 *   their span, from its first mark to its last.
 * - A link's address shows only while the cursor is strictly inside the link:
 *   just after it, typing goes on as prose.
 * - Line prefixes (#, >, rules) show on the line holding a cursor; a list's
 *   bullet only while the cursor is in the bullet itself.
 * - Nothing shows while the editor is not focused, nor just after it opens:
 *   the first click or keystroke reveals (revealHold).
 * - Hidden ranges never cross a line break: CodeMirror refuses that from a
 *   plugin, and keeping to it means the decorations can never throw. */

export interface LivePreviewOptions {
  /** Where the text lives, to resolve its relative links. */
  source?: string;
  /** Follows a link the reader ⌘- or Ctrl-clicked: an in-app href. */
  follow?: (href: string) => void;
  /** Keep the syntax hidden until the first selection or edit. */
  hold?: boolean;
  /** The document's title, as its field says now: a first heading that
   *  repeats it is not shown (blocks.ts). */
  title?: string;
}

export const livePreviewOptions = Facet.define<LivePreviewOptions, LivePreviewOptions>({
  combine: (values) => Object.assign({}, ...values),
});

/* --- The hold on entry ------------------------------------------------- */

export const revealHold = StateField.define<boolean>({
  create: (state) => state.facet(livePreviewOptions).hold ?? true,
  update: (held, tr) =>
    held && !(tr.docChanged || tr.isUserEvent('select') || tr.isUserEvent('input') || tr.isUserEvent('delete')),
});

/** Where the syntax should show: each selection's ends, while focused and not
 *  held. A selection's middle reveals nothing, so selecting a paragraph does
 *  not reflow it. */
export function revealPoints(state: EditorState): number[] {
  if (!state.field(editorFocus, false) || state.field(revealHold, false)) return [];
  const points = new Set<number>();
  for (const r of state.selection.ranges) {
    points.add(r.anchor);
    points.add(r.head);
  }
  return [...points];
}

/* --- Widgets ------------------------------------------------------------- */

class Bullet extends WidgetType {
  constructor(readonly depth: number) {
    super();
  }
  eq(other: Bullet) {
    return other.depth === this.depth;
  }
  toDOM() {
    const span = document.createElement('span');
    span.className = 'cm-md-bullet';
    span.setAttribute('aria-hidden', 'true');
    span.textContent = ['•', '◦', '▪'][(this.depth - 1) % 3];
    return span;
  }
}

class Check extends WidgetType {
  constructor(readonly checked: boolean) {
    super();
  }
  eq(other: Check) {
    return other.checked === this.checked;
  }
  toDOM() {
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.className = 'cm-md-task';
    box.checked = this.checked;
    box.tabIndex = -1;
    box.setAttribute('aria-label', this.checked ? 'Done' : 'Not done');
    return box;
  }
  ignoreEvent() {
    return false;
  }
}

/** A callout's label where its marker is ("[!NOTE]" reads "Note"), as the
 *  reading view labels it (markdown.ts). */
class CalloutLabel extends WidgetType {
  constructor(readonly kind: string) {
    super();
  }
  eq(other: CalloutLabel) {
    return other.kind === this.kind;
  }
  toDOM() {
    const span = document.createElement('span');
    span.className = 'cm-md-callout-label';
    span.textContent = CALLOUTS[this.kind];
    return span;
  }
}

class Rule extends WidgetType {
  eq() {
    return true;
  }
  toDOM() {
    const span = document.createElement('span');
    span.className = 'cm-md-rule';
    span.setAttribute('aria-hidden', 'true');
    return span;
  }
}

/* --- Decorations --------------------------------------------------------- */

const HIDE = Decoration.replace({});
const FAINT = Decoration.mark({ class: 'cm-md-mark' });
const EM = Decoration.mark({ class: 'cm-md-em' });
const STRONG = Decoration.mark({ class: 'cm-md-strong' });
const STRIKE = Decoration.mark({ class: 'cm-md-strike' });
const CODE = Decoration.mark({ class: 'cm-md-code-inline', attributes: { spellcheck: 'false' } });
const URL_TEXT = Decoration.mark({ class: 'cm-md-url', attributes: { spellcheck: 'false' } });
const IMAGE = Decoration.mark({ class: 'cm-md-image' });
const RULE = Decoration.replace({ widget: new Rule() });

const linkMark = (href: string) => Decoration.mark({ class: 'cm-md-link', attributes: { 'data-href': href } });

const LIST = new Set(['BulletList', 'OrderedList']);
const HEADING = /^ATXHeading([1-6])$/;
const SETEXT = /^SetextHeading([12])$/;

/** The callouts, as markdown.ts makes them: a top-level quote whose first
 *  line is only an alert marker. */
const CALLOUTS: Record<string, string> = { note: 'Note', tip: 'Tip', important: 'Important', warning: 'Warning', caution: 'Caution' };
const CALLOUT = /^\s*>[ \t]?[ \t]*(\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\])[ \t]*$/i;
/** A line that is a gap between blocks: empty, or a quote's ">" alone. */
const GAP = /^[\s>]*$/;

/** The decorations for what is in `ranges`, given where the syntax shows. */
export function decorate(state: EditorState, tree: Tree, ranges: readonly { from: number; to: number }[], points: number[]): Range<Decoration>[] {
  const doc = state.doc;
  const out: Range<Decoration>[] = [];
  const lines = new Map<number, Set<string>>();
  const hidden: { from: number; to: number }[] = [];

  const lineClass = (pos: number, cls: string) => {
    const at = doc.lineAt(pos).from;
    let set = lines.get(at);
    if (!set) lines.set(at, (set = new Set()));
    set.add(cls);
  };
  const eachLine = (from: number, to: number, cls: (n: number, of: number) => string) => {
    const first = doc.lineAt(from).number;
    const last = doc.lineAt(Math.max(from, to - 1)).number;
    for (let n = first; n <= last; n++) lineClass(doc.line(n).from, cls(n - first, last - first));
  };
  // Never across a line break, and never over a range already hidden.
  const hide = (a: number, b: number, deco: Decoration = HIDE) => {
    if (a >= b || doc.lineAt(a).to < b || hidden.some((r) => a < r.to && b > r.from)) return;
    hidden.push({ from: a, to: b });
    out.push(deco.range(a, b));
  };
  const touches = (a: number, b: number) => points.some((p) => p >= a && p <= b);
  const strictlyInside = (a: number, b: number) => points.some((p) => p > a && p < b);
  const onLine = (pos: number) => {
    const line = doc.lineAt(pos);
    return points.some((p) => p >= line.from && p <= line.to);
  };
  const spaceAfter = (pos: number) => (doc.sliceString(pos, pos + 1) === ' ' ? 1 : 0);
  const faintOrHide = (from: number, to: number, show: boolean) => {
    if (show) out.push(FAINT.range(from, to));
    else hide(from, to);
  };
  const children = (node: SyntaxNode, name: string) => node.getChildren(name);

  const enter = (ref: { name: string; from: number; to: number; node: SyntaxNode }): boolean | void => {
    const { name, from, to, node } = ref;

    let m = HEADING.exec(name);
    if (m) {
      lineClass(from, `cm-md-h cm-md-h${m[1]}`);
      const show = onLine(from);
      const marks = children(node, 'HeaderMark');
      marks.forEach((mark, i) => {
        if (i === 0) faintOrHide(mark.from, mark.to + (show ? 0 : spaceAfter(mark.to)), show);
        else {
          // A closing run of #, with the spaces before it.
          let start = mark.from;
          while (start > from && doc.sliceString(start - 1, start) === ' ') start--;
          faintOrHide(show ? mark.from : start, mark.to, show);
        }
      });
      return;
    }
    m = SETEXT.exec(name);
    if (m) {
      const underline = node.getChild('HeaderMark');
      eachLine(from, underline ? underline.from : to, () => `cm-md-h cm-md-h${m![1]}`);
      if (underline) lineClass(underline.from, 'cm-md-setext');
      return;
    }

    switch (name) {
      case 'Emphasis':
      case 'StrongEmphasis':
      case 'Strikethrough': {
        out.push((name === 'Emphasis' ? EM : name === 'StrongEmphasis' ? STRONG : STRIKE).range(from, to));
        const show = touches(from, to);
        for (const mark of children(node, name === 'Strikethrough' ? 'StrikethroughMark' : 'EmphasisMark')) {
          faintOrHide(mark.from, mark.to, show);
        }
        return;
      }
      case 'InlineCode': {
        out.push(CODE.range(from, to));
        const show = touches(from, to);
        for (const mark of children(node, 'CodeMark')) faintOrHide(mark.from, mark.to, show);
        return false;
      }
      case 'Link': {
        const url = node.getChild('URL');
        const marks = children(node, 'LinkMark');
        // A link with nowhere to go ([this]) is text, as the reader sees it.
        if (!url || marks.length < 2) return;
        const show = strictlyInside(from, to);
        const labelFrom = marks[0].to;
        const labelTo = marks[1].from;
        if (labelTo > labelFrom) out.push(linkMark(doc.sliceString(url.from, url.to)).range(labelFrom, labelTo));
        if (show) {
          out.push(FAINT.range(marks[0].from, marks[0].to));
          out.push(FAINT.range(marks[1].from, to));
          out.push(URL_TEXT.range(url.from, url.to));
        } else {
          hide(marks[0].from, marks[0].to);
          hide(marks[1].from, to);
        }
        return;
      }
      case 'Image':
        out.push(IMAGE.range(from, to));
        return false;
      case 'Autolink': {
        const url = node.getChild('URL');
        if (url) out.push(linkMark(doc.sliceString(url.from, url.to)).range(url.from, url.to));
        const show = touches(from, to);
        for (const mark of children(node, 'LinkMark')) faintOrHide(mark.from, mark.to, show);
        return false;
      }
      case 'URL': {
        // A bare address in prose; one inside a link is the link's.
        const parent = node.parent?.name;
        if (parent !== 'Link' && parent !== 'Image' && parent !== 'Autolink') {
          out.push(linkMark(doc.sliceString(from, to)).range(from, to));
        }
        return;
      }
      case 'Escape':
        if (!touches(from, to)) hide(from, from + 1);
        return;
      case 'HardBreak':
        // A backslash ending the line: the break shows, the backslash only
        // where the cursor is. Two trailing spaces need no hiding.
        if (doc.sliceString(from, from + 1) === '\\' && !touches(from, to)) hide(from, from + 1);
        return;
      case 'Blockquote': {
        const first = doc.lineAt(from);
        const callout = node.parent?.name === 'Document' ? CALLOUT.exec(first.text) : null;
        if (!callout) {
          eachLine(from, to, () => 'cm-md-quote');
          return;
        }
        // A callout: its kind's fill on every line, its label where the
        // marker is, the marker itself only on the line holding a cursor.
        const kind = callout[2].toLowerCase();
        eachLine(from, to, (i, last) =>
          `cm-md-callout cm-md-callout-${kind}${i === 0 ? ' cm-md-callout-first' : ''}${i === last ? ' cm-md-callout-last' : ''}`);
        const markFrom = first.from + first.text.indexOf(callout[1]);
        const markTo = markFrom + callout[1].length;
        if (onLine(from)) out.push(FAINT.range(markFrom, markTo));
        else hide(markFrom, markTo, Decoration.replace({ widget: new CalloutLabel(kind) }));
        return;
      }
      case 'QuoteMark': {
        const show = onLine(from);
        faintOrHide(from, to + (show ? 0 : spaceAfter(to)), show);
        return;
      }
      case 'ListMark': {
        const item = node.parent;
        const list = item?.parent;
        if (!item || !list || !LIST.has(list.name)) return;
        let depth = 0;
        for (let p: SyntaxNode | null = list; p; p = p.parent) if (LIST.has(p.name)) depth++;
        lineClass(from, `cm-md-li cm-md-li-${Math.min(depth, 4)}`);
        if (item.prevSibling) lineClass(from, 'cm-md-li-next');
        // The prefix is the indentation and the marker, not a quote's ">"
        // before them, which is the quote's own to show.
        const line = doc.lineAt(from);
        let indent = from;
        while (indent > line.from && /[ \t]/.test(doc.sliceString(indent - 1, indent))) indent--;
        // "> - item": the space after ">" is the quote's.
        if (indent > line.from && doc.sliceString(indent - 1, indent) === '>') indent = Math.min(from, indent + 1);
        const prefixTo = to + spaceAfter(to);
        const revealed = points.some((p) => p >= indent && p <= to);
        if (list.name === 'BulletList') {
          if (revealed) out.push(FAINT.range(from, to));
          else hide(indent, prefixTo, Decoration.replace({ widget: new Bullet(depth) }));
        } else {
          out.push(Decoration.mark({ class: 'cm-md-listnum' }).range(from, to));
          if (!revealed) hide(indent, from);
        }
        return;
      }
      case 'TaskMarker': {
        if (touches(from, to)) out.push(FAINT.range(from, to));
        else hide(from, to, Decoration.replace({ widget: new Check(/x/i.test(doc.sliceString(from, to))) }));
        return;
      }
      case 'FencedCode':
      case 'CodeBlock': {
        // The lines holding a fence (```), faint like a language label.
        const fences = new Set(children(node, 'CodeMark').map((mark) => doc.lineAt(mark.from).number));
        const first = doc.lineAt(from).number;
        eachLine(from, to, (i, last) => {
          const edge = (i === 0 ? ' cm-md-code-first' : '') + (i === last ? ' cm-md-code-last' : '');
          return `cm-md-code${edge}${fences.has(first + i) ? ' cm-md-fence' : ''}`;
        });
        return false;
      }
      case 'HorizontalRule':
        if (onLine(from)) out.push(FAINT.range(from, to));
        else hide(from, to, RULE);
        return false;
      case 'Table': {
        eachLine(from, to, (i) => (i === 0 ? 'cm-md-table cm-md-table-head' : 'cm-md-table'));
        tree.iterate({
          from,
          to,
          enter: (c) => {
            if (c.name === 'TableDelimiter') out.push(FAINT.range(c.from, c.to));
          },
        });
        return false;
      }
      case 'Frontmatter': {
        // The page's frontmatter (docs/adr/0049): written as it is, small
        // and in a typewriter face, its --- lines faint.
        eachLine(from, to, (i, last) => `cm-md-front${i === 0 || i === last ? ' cm-md-front-fence' : ''}${i === last ? ' cm-md-front-last' : ''}`);
        return false;
      }
      case 'HTMLBlock':
      case 'CommentBlock':
      case 'ProcessingInstructionBlock':
      case 'LinkReference':
        eachLine(from, to, () => 'cm-md-html');
        return false;
    }
  };

  for (const { from, to } of ranges) tree.iterate({ from, to, enter });
  // The gap between blocks: a blank line, or a quote's ">" alone, is 1rem
  // tall, reading's block gap, not a line of text (liveTheme.ts). Not in
  // code or raw HTML, where a blank line is the block's own.
  for (const { from, to } of ranges) {
    for (let pos = from; pos <= to; ) {
      const line = doc.lineAt(pos);
      const own = lines.get(line.from);
      if (GAP.test(line.text) && !(own && [...own].some((c) => c.startsWith('cm-md-code') || c === 'cm-md-html' || c === 'cm-md-front'))) {
        lineClass(line.from, 'cm-md-blank');
      }
      pos = line.to + 1;
    }
  }
  for (const [at, classes] of lines) out.push(Decoration.line({ class: [...classes].join(' ') }).range(at));
  return out;
}

/* --- The plugin ---------------------------------------------------------- */

const preview = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;
    #stale = false;
    constructor(view: EditorView) {
      this.decorations = this.#build(view);
    }
    update(u: ViewUpdate) {
      // Typing through an input method: keep the decorations where they are
      // until the composition ends, so the text does not jump under it.
      if (u.view.composing) {
        this.decorations = this.decorations.map(u.changes);
        this.#stale = true;
        return;
      }
      if (
        this.#stale || u.docChanged || u.viewportChanged || u.selectionSet ||
        syntaxTree(u.startState) !== syntaxTree(u.state) ||
        u.startState.field(editorFocus) !== u.state.field(editorFocus) ||
        u.startState.field(revealHold) !== u.state.field(revealHold)
      ) {
        this.#stale = false;
        this.decorations = this.#build(u.view);
      }
    }
    #build(view: EditorView): DecorationSet {
      try {
        return Decoration.set(decorate(view.state, syntaxTree(view.state), view.visibleRanges, revealPoints(view.state)), true);
      } catch (err) {
        // Shown as plain markdown rather than broken; the browser tests fail
        // on any console error, so this cannot go unnoticed.
        console.error('live preview', err);
        return Decoration.none;
      }
    }
  },
  { decorations: (p) => p.decorations },
);

/* --- Clicks: checkboxes and ⌘-click on links ----------------------------- */

/** Ticks or unticks the task at `pos`: one character, " " and "x". */
export function toggleTask(view: EditorView, pos: number): boolean {
  const text = view.state.sliceDoc(pos, pos + 3);
  if (!/^\[[ xX]\]$/.test(text)) return false;
  view.dispatch({
    changes: { from: pos + 1, to: pos + 2, insert: text[1] === ' ' ? 'x' : ' ' },
    annotations: isolateHistory.of('full'),
    userEvent: 'input.toggle',
  });
  return true;
}

function follow(view: EditorView, href: string) {
  const opts = view.state.facet(livePreviewOptions);
  const source = opts.source ? parseAddress(opts.source) : null;
  const target = source ? resolveHref(source, href) : null;
  if (target) opts.follow?.(docHref(formatAddress(target)));
  else if (/^(https?:|mailto:)/i.test(href)) window.open(href, '_blank', 'noopener,noreferrer');
}

const clicks = EditorView.domEventHandlers({
  mousedown(e, view) {
    const target = e.target as HTMLElement;
    if (target.matches?.('input.cm-md-task')) {
      e.preventDefault();
      return toggleTask(view, view.posAtDOM(target));
    }
    if ((e.metaKey || e.ctrlKey) && e.button === 0) {
      const link = target.closest<HTMLElement>('.cm-md-link');
      if (link?.dataset.href) {
        e.preventDefault();
        follow(view, link.dataset.href);
        return true;
      }
    }
    return false;
  },
});

/** Live preview for markdown, with its options. */
export function livePreview(options: LivePreviewOptions = {}) {
  return [livePreviewOptions.of(options), focusTracking, revealHold, preview, clicks];
}
