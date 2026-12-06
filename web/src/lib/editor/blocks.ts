import { cursorLineBoundaryForward } from '@codemirror/commands';
import { ensureSyntaxTree, syntaxTree } from '@codemirror/language';
import { Prec, StateEffect, StateField, type EditorState, type Range } from '@codemirror/state';
import { Decoration, EditorView, WidgetType, keymap, type Command, type DecorationSet } from '@codemirror/view';
import type { SyntaxNode, Tree } from '@lezer/common';
import { CORE_SCHEMA, load } from 'js-yaml';
import { mount, unmount } from 'svelte';
import Properties from '$lib/Properties.svelte';
import { fileUrl, parseAddress, resolveFileHref, slugify } from '$lib/address';
import { isDrawingName } from '$lib/dashboard';
import { diagramFigure, isDiagramFence, onSchemeChange } from '$lib/diagram';
import { drawFigure } from '$lib/diagram-draw';
import { renderMarkdown } from '$lib/markdown';
import { livePreviewOptions } from './livePreview';

/* Live preview, block by block: the parts of the page that span lines, which
 * the line-by-line preview (livePreview.ts) cannot change. Each makes writing
 * look the way the page reads, so opening the editor moves nothing:
 *
 * - A first heading that only repeats the title is not shown, as reading
 *   leaves it out (markdown.ts). The title is in its own field above.
 * - A table is drawn as the table it is, and turns back into its markdown
 *   while the cursor is in it.
 * - A paragraph's single line breaks read as spaces, as they render: text an
 *   agent or another editor wrapped at 80 columns is one paragraph, not a
 *   ragged column. Enter therefore starts a new paragraph, which is what a
 *   new line in the editor would otherwise only pretend to do.
 * - A line that is only images is drawn as the images. With the cursor on
 *   it, its markdown shows and the images stay, below it, so the caption
 *   being written is beside the picture it describes.
 * - A ```mermaid block is drawn as its diagram. With the cursor in it, its
 *   text shows and the diagram stays, below it, drawn again as it is
 *   written.
 * - The page's frontmatter is drawn as its properties, as reading draws them
 *   above the text (docs/adr/0049), with the blank lines after it. A click
 *   on a row, or the cursor coming into it, turns it back into its YAML.
 *
 * Decorations that cross line breaks may only come from a state field, which
 * is why this is one and the inline preview is a view plugin. Nothing here
 * edits the text but Enter and Shift-Enter, which insert what they show. */

/** Tells the editor the title has changed, so a heading that repeats it is
 *  hidden or shown to match. */
export const setTitle = StateEffect.define<string>();

const title = StateField.define<string>({
  create: (state) => state.facet(livePreviewOptions).title ?? '',
  update: (value, tr) => {
    for (const e of tr.effects) if (e.is(setTitle)) return e.value;
    return value;
  },
});

/* --- What is hidden or drawn --------------------------------------------- */

/** The opening heading and the blank lines after it, when the heading says
 *  what the title says -- compared as reading compares them, as addresses
 *  ("CoDNA: Overview" and "codna overview" are the same). Not when nothing
 *  follows it: an empty page would leave nowhere to type. The page's
 *  frontmatter, when it has some, comes first, and stays shown. */
export function titleBlock(state: EditorState, tree: Tree, heading: string): { from: number; to: number } | null {
  if (!heading.trim()) return null;
  let first = tree.topNode.firstChild;
  let start = 0;
  if (first?.name === 'Frontmatter') {
    // The blank lines between are the frontmatter's (frontBlock).
    const after = Math.min(state.doc.length, first.to + 1);
    first = first.nextSibling;
    if (!first || state.sliceDoc(after, first.from).trim() !== '') return null;
    start = state.doc.lineAt(first.from).from;
  }
  if (!first || state.sliceDoc(start, first.from).trim() !== '') return null;
  let text: string;
  if (first.name === 'ATXHeading1') {
    text = state.sliceDoc(first.from, first.to).replace(/^#[ \t]*/, '').replace(/[ \t]+#+[ \t]*$/, '');
  } else if (first.name === 'SetextHeading1') {
    text = state.doc.lineAt(first.from).text;
  } else return null;
  if (slugify(text) !== slugify(heading)) return null;
  let last = state.doc.lineAt(first.to).number;
  while (last < state.doc.lines && state.doc.line(last + 1).text.trim() === '') last++;
  if (last === state.doc.lines) return null;
  return { from: start, to: state.doc.line(last).to };
}

/** The page's frontmatter as the editor draws it: from its first --- line
 *  to the last blank line after its closing one, and the YAML between. The
 *  blank lines are drawn with it, as reading puts its own gap under the
 *  properties; not when nothing follows them, which would leave nowhere to
 *  type. */
export function frontBlock(state: EditorState, tree: Tree): { from: number; to: number; yaml: string } | null {
  const node = tree.topNode.firstChild;
  if (node?.name !== 'Frontmatter') return null;
  const doc = state.doc;
  const open = doc.lineAt(node.from);
  const close = doc.lineAt(node.to);
  if (close.number <= open.number) return null;
  let last = close.number;
  let k = last;
  while (k < doc.lines && doc.line(k + 1).text.trim() === '') k++;
  if (k < doc.lines) last = k;
  const yaml = close.number > open.number + 1 ? state.sliceDoc(doc.line(open.number + 1).from, doc.line(close.number - 1).to) : '';
  return { from: open.from, to: doc.line(last).to, yaml };
}

/** The YAML of a frontmatter block, read as the server reads it closely
 *  enough to draw: keys and values, or nothing at all. Null when it does not
 *  read, and the block then stays as written. */
export function frontValues(yaml: string): Record<string, unknown> | null {
  if (yaml.trim() === '') return {};
  try {
    const value = load(yaml, { schema: CORE_SCHEMA });
    if (value === null || value === undefined) return {};
    if (typeof value !== 'object' || Array.isArray(value)) return null;
    return unfolds(value, yaml.length) ? null : (value as Record<string, unknown>);
  } catch {
    return null;
  }
}

/** Whether what a block's YAML read as is more than was written: a value
 *  named once (&name) and used again and again (*name) is a few lines that
 *  hold gigabytes, and drawing them would take the tab with it. The server
 *  does not read such a block (internal/markdown/plainyaml.go), so it can
 *  sit in a page's text, and here it stays as written too.
 *
 *  Without an alias, every key, every value and every character of them
 *  stands in the text once, so what was read weighs no more than the text.
 *  The walk stops as soon as it has counted more than that, twice over to
 *  leave room for an alias or two that the server will name on saving. */
function unfolds(value: unknown, written: number): boolean {
  let room = 2 * written + 1024;
  const todo: unknown[] = [value];
  while (todo.length > 0) {
    const v = todo.pop();
    room -= 1;
    if (typeof v === 'string') {
      room -= v.length;
    } else if (Array.isArray(v)) {
      room -= v.length;
      if (room >= 0) for (const item of v) todo.push(item);
    } else if (v !== null && typeof v === 'object') {
      for (const [key, item] of Object.entries(v)) {
        room -= key.length;
        todo.push(item);
      }
    }
    if (room < 0) return true;
  }
  return false;
}

/** Where a key's value starts in the block at `from`: on the line that
 *  starts with the key, past its colon. The first key's line when it is not
 *  found. */
export function keyPosition(state: EditorState, from: number, key: string | null): number {
  const doc = state.doc;
  const open = doc.lineAt(from).number;
  const quoted = (k: string) => k.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const pattern = key ? new RegExp(`^(["']?)${quoted(key)}\\1\\s*:\\s?`) : null;
  for (let n = open + 1; n <= doc.lines; n++) {
    const line = doc.line(n);
    if (/^---[ \t]*$/.test(line.text)) break;
    const m = pattern?.exec(line.text);
    if (m) return line.from + m[0].length;
  }
  return open + 1 <= doc.lines ? doc.line(open + 1).from : from;
}

const shown = new WeakMap<HTMLElement, ReturnType<typeof mount>>();

/** The page's frontmatter, drawn as reading draws it: the same component,
 *  so opening the editor moves nothing. A click on a row puts the cursor at
 *  that key's value, which turns the block back into its YAML; a ⌘- or
 *  Ctrl-click on a link follows it, as anywhere in live preview. */
class FrontmatterWidget extends WidgetType {
  constructor(readonly yaml: string, readonly values: Record<string, unknown>, readonly address: string) {
    super();
  }
  eq(other: FrontmatterWidget) {
    return other.yaml === this.yaml && other.address === this.address;
  }
  get estimatedHeight() {
    return Object.keys(this.values).length * 32 + 36;
  }
  toDOM(view: EditorView) {
    const wrap = document.createElement('div');
    wrap.className = 'cm-md-front-block';
    const space = this.address.split(':')[0] ?? '';
    shown.set(wrap, mount(Properties, { target: wrap, props: { frontmatter: this.values, space, address: this.address, pickable: true } }));
    wrap.addEventListener('mousedown', (e) => {
      if (e.button !== 0) return;
      e.preventDefault();
      const target = e.target as Element;
      const link = target.closest?.('a[href]');
      if (link && (e.metaKey || e.ctrlKey)) {
        const href = link.getAttribute('href') ?? '';
        if (link.getAttribute('data-internal')) view.state.facet(livePreviewOptions).follow?.(href);
        else if (/^(https?:|mailto:)/i.test(href)) window.open(href, '_blank', 'noopener,noreferrer');
        return;
      }
      const key = target.closest?.('[data-key]')?.getAttribute('data-key') ?? null;
      view.dispatch({ selection: { anchor: keyPosition(view.state, view.posAtDOM(wrap), key) }, userEvent: 'select.pointer' });
      view.focus();
    });
    wrap.addEventListener('click', (e) => {
      if ((e.target as Element).closest?.('a[href]')) e.preventDefault();
    });
    return wrap;
  }
  destroy(dom: HTMLElement) {
    const component = shown.get(dom);
    if (component) void unmount(component);
  }
  ignoreEvent() {
    return true;
  }
}

/** Where a paragraph's soft line breaks are: from the end of a line's text
 *  (its trailing spaces with it) to the start of the next line's (its
 *  indentation with it). A line ending in two spaces or a backslash is a hard
 *  break, which renders as one and stays. Quoted paragraphs keep their lines:
 *  each starts with the quote's own ">", which is shown and hidden by line. */
export function softBreaks(state: EditorState, tree: Tree): { from: number; to: number }[] {
  const doc = state.doc;
  const out: { from: number; to: number }[] = [];
  tree.iterate({
    enter: (n) => {
      switch (n.name) {
        case 'Blockquote':
        case 'FencedCode':
        case 'CodeBlock':
        case 'Table':
        case 'HTMLBlock':
        case 'CommentBlock':
        case 'ProcessingInstructionBlock':
        case 'LinkReference':
          return false;
        case 'Paragraph': {
          const first = doc.lineAt(n.from).number;
          const last = doc.lineAt(n.to).number;
          for (let k = first; k < last; k++) {
            const line = doc.line(k);
            if (/( {2,}|\\)$/.test(line.text)) continue;
            const next = doc.line(k + 1);
            const trailing = line.text.length - line.text.trimEnd().length;
            const indent = next.text.length - next.text.trimStart().length;
            out.push({ from: line.to - trailing, to: next.from + indent });
          }
          return false;
        }
      }
    },
  });
  return out;
}

class Space extends WidgetType {
  eq() {
    return true;
  }
  toDOM() {
    const span = document.createElement('span');
    span.className = 'cm-md-softbreak';
    span.textContent = ' ';
    return span;
  }
}

const SPACE = Decoration.replace({ widget: new Space() });

/** Where the hidden title heading was: an empty block, named so the line
 *  after it can start at its top, as reading starts the block after the
 *  title it leaves out (liveTheme.ts). Without a widget CodeMirror puts an
 *  unnamed empty <div> there, and that line is no longer the first. */
class HiddenTitle extends WidgetType {
  eq() {
    return true;
  }
  toDOM() {
    const el = document.createElement('div');
    el.className = 'cm-md-title-hidden';
    return el;
  }
  // Hidden, as CodeMirror's own empty placeholder is, so the cursor and its
  // coordinates pass it by as they did.
  get isHidden() {
    return true;
  }
}
const HIDDEN_BLOCK = Decoration.replace({ block: true, widget: new HiddenTitle() });

/** A table, drawn as reading draws it. A click puts the cursor in the cell
 *  that was clicked, which turns the table back into its markdown there; a
 *  ⌘- or Ctrl-click on a link follows it, as anywhere in live preview. */
class TableWidget extends WidgetType {
  constructor(readonly source: string, readonly address: string, readonly rows: number) {
    super();
  }
  eq(other: TableWidget) {
    return other.source === this.source && other.address === this.address;
  }
  get estimatedHeight() {
    return this.rows * 38;
  }
  toDOM(view: EditorView) {
    const wrap = document.createElement('div');
    wrap.className = 'cm-md-table-block prose';
    wrap.innerHTML = renderMarkdown(this.source, this.address).html;
    wrap.addEventListener('mousedown', (e) => {
      if (e.button !== 0) return;
      e.preventDefault();
      const link = (e.target as Element).closest?.('a[href]');
      if (link && (e.metaKey || e.ctrlKey)) {
        const href = link.getAttribute('href') ?? '';
        if (link.getAttribute('data-internal')) view.state.facet(livePreviewOptions).follow?.(href);
        else if (/^(https?:|mailto:)/i.test(href)) window.open(href, '_blank', 'noopener,noreferrer');
        return;
      }
      const at = cellPosition(view, view.posAtDOM(wrap), e.target as Element);
      view.dispatch({ selection: { anchor: at }, userEvent: 'select.pointer' });
      view.focus();
    });
    // The links are drawn as links; following one takes ⌘ or Ctrl, as above.
    wrap.addEventListener('click', (e) => {
      if ((e.target as Element).closest?.('a[href]')) e.preventDefault();
    });
    return wrap;
  }
  ignoreEvent() {
    return true;
  }
}

/* --- Images --------------------------------------------------------------- */

/** One image as a line of images holds it: where it is shown from, and
 *  where its caption (the alt text) is in the markdown. */
export interface LineImage {
  src: string;
  alt: string;
  altFrom: number;
  altTo: number;
}

/** Where an image's href is shown from: a page's file where it is served, a
 *  web address as it is. Anything else names nothing here and is null. */
export function imageSource(address: string, href: string): string | null {
  const source = parseAddress(address);
  const file = source ? resolveFileHref(source, href) : null;
  if (file) return fileUrl(file);
  return /^(https?:|data:image\/)/i.test(href.trim()) ? href.trim() : null;
}

/** The images of a paragraph that holds nothing else, on one line and its
 *  own: a pasted screenshot, as the editor writes it. Null for any other. */
export function lineImages(state: EditorState, paragraph: SyntaxNode): LineImage[] | null {
  const line = state.doc.lineAt(paragraph.from);
  if (paragraph.from !== line.from || state.doc.lineAt(paragraph.to).number !== line.number) return null;
  const images = paragraph.getChildren('Image');
  if (images.length === 0) return null;
  let rest = state.sliceDoc(paragraph.from, paragraph.to);
  for (const img of [...images].reverse()) {
    rest = rest.slice(0, img.from - paragraph.from) + rest.slice(img.to - paragraph.from);
  }
  if (rest.trim() !== '') return null;
  const out: LineImage[] = [];
  for (const img of images) {
    const marks = img.getChildren('LinkMark');
    const url = img.getChild('URL');
    if (marks.length < 2 || !url) return null;
    out.push({
      src: state.sliceDoc(url.from, url.to),
      alt: state.sliceDoc(marks[0].to, marks[1].from),
      altFrom: marks[0].to,
      altTo: marks[1].from,
    });
  }
  return out;
}

/** The images on the line at `pos`, as they are now: a widget's own copy is
 *  kept across edits that do not change what it shows. */
function imagesAt(state: EditorState, pos: number): LineImage[] {
  const line = state.doc.lineAt(pos);
  let found: LineImage[] = [];
  syntaxTree(state).iterate({
    from: line.from,
    to: line.to,
    enter: (n) => {
      if (n.name === 'Paragraph') {
        found = lineImages(state, n.node) ?? [];
        return false;
      }
    },
  });
  return found;
}

/** A line of images, drawn as reading draws it. Each says what its caption
 *  is, on hover or focus, and choosing that selects the caption in the
 *  markdown, to be written over; a click on the picture puts the cursor
 *  there. Neither moves the page: the line stays drawn, and its markdown
 *  shows above the pictures. */
class ImageBlock extends WidgetType {
  constructor(readonly images: { url: string | null; alt: string }[], readonly editing: boolean) {
    super();
  }
  eq(other: ImageBlock) {
    return other.editing === this.editing && other.images.length === this.images.length &&
      other.images.every((img, i) => img.url === this.images[i].url && img.alt === this.images[i].alt);
  }
  get estimatedHeight() {
    return 240;
  }
  toDOM(view: EditorView) {
    const wrap = document.createElement('div');
    wrap.className = `cm-md-image-block prose${this.editing ? ' cm-md-image-editing' : ''}`;
    const p = document.createElement('p');
    wrap.append(p);
    const select = (i: number, caption: boolean) => {
      const at = imagesAt(view.state, view.posAtDOM(wrap))[i];
      if (!at) return;
      view.dispatch({
        selection: caption ? { anchor: at.altFrom, head: at.altTo } : { anchor: at.altTo },
        userEvent: 'select.pointer',
      });
      view.focus();
    };
    this.images.forEach((image, i) => {
      const figure = document.createElement('span');
      figure.className = 'cm-md-figure';
      if (image.url && isDrawingName(image.url)) {
        // A dashboard's drawing (adr/0036) runs only where it is read, in
        // its sandbox; while writing, its place and name stand for it.
        const card = document.createElement('span');
        card.className = 'cm-md-dashboard';
        card.textContent = image.alt ? `Dashboard: ${image.alt}` : 'Dashboard';
        const note = document.createElement('small');
        note.textContent = 'Drawn when you are reading';
        card.append(note);
        figure.append(card);
      } else if (image.url) {
        const img = document.createElement('img');
        img.src = image.url;
        img.alt = image.alt;
        img.decoding = 'async';
        // Its height is known once it loads; the editor measures again.
        img.addEventListener('load', () => view.requestMeasure());
        img.addEventListener('error', () => img.replaceWith(missing(image.alt)));
        figure.append(img);
      } else {
        figure.append(missing(image.alt));
      }
      const caption = document.createElement('button');
      caption.type = 'button';
      caption.className = `cm-md-alt${image.alt ? '' : ' cm-md-alt-empty'}`;
      caption.textContent = image.alt ? `Alt: ${image.alt}` : 'Add a description';
      caption.title = 'What the picture shows, for someone who cannot see it, and for search';
      caption.addEventListener('mousedown', (e) => {
        e.preventDefault();
        e.stopPropagation();
        select(i, true);
      });
      caption.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          select(i, true);
        }
      });
      figure.append(caption);
      figure.addEventListener('mousedown', (e) => {
        if (e.button !== 0) return;
        e.preventDefault();
        select(i, false);
      });
      p.append(figure);
    });
    return wrap;
  }
  ignoreEvent() {
    return true;
  }
}

function missing(alt: string): HTMLElement {
  const span = document.createElement('span');
  span.className = 'img-missing';
  span.setAttribute('role', 'img');
  span.setAttribute('aria-label', alt ? `Missing image: ${alt}` : 'Missing image');
  span.textContent = alt || 'Missing image';
  return span;
}

/* --- Diagrams ------------------------------------------------------------- */

/** How tall each diagram was when it was last drawn, by its text, so the
 *  editor leaves it room before it is drawn again. */
const diagramHeights = new Map<string, number>();
/** How each drawn diagram stops following the theme, once it is gone. */
const unfollow = new WeakMap<HTMLElement, () => void>();
/** A diagram being written waits this long after the last keystroke before
 *  it is drawn again. */
const REDRAW_MS = 250;

/** A ```mermaid block, drawn as reading draws it (lib/diagram.ts). A click
 *  puts the cursor in its text, which shows it -- on the line clicked, when
 *  it could not be drawn and the text is what shows. Its expand button
 *  opens it full size, as while reading, and leaves the cursor be.
 *
 *  `editing` is the copy under the text while the cursor is in it: kept as
 *  the text changes, it is drawn again a moment after each change, and
 *  keeps its last picture until the next is ready -- or, while the text
 *  does not parse, under what was wrong. */
class DiagramWidget extends WidgetType {
  constructor(readonly source: string, readonly editing: boolean) {
    super();
  }
  eq(other: DiagramWidget) {
    return other.source === this.source && other.editing === this.editing;
  }
  get estimatedHeight() {
    return diagramHeights.get(this.source) ?? 160;
  }
  toDOM(view: EditorView) {
    const wrap = document.createElement('div');
    wrap.className = `cm-md-diagram-block prose${this.editing ? ' cm-md-diagram-editing' : ''}`;
    wrap.append(diagramFigure(document, this.source));
    void this.draw(view, wrap);
    unfollow.set(wrap, onSchemeChange(() => void this.draw(view, wrap)));
    wrap.addEventListener('mousedown', (e) => {
      if (e.button !== 0) return;
      e.preventDefault();
      if (this.editing) return view.focus();
      view.dispatch({ selection: { anchor: diagramPosition(view, view.posAtDOM(wrap), e) }, userEvent: 'select.pointer' });
      view.focus();
    });
    return wrap;
  }
  updateDOM(dom: HTMLElement, view: EditorView) {
    if (!this.editing || !dom.classList.contains('cm-md-diagram-editing')) return false;
    const figure = dom.querySelector<HTMLElement>('.diagram');
    const code = figure?.querySelector('.diagram-source code');
    if (!figure || !code) return false;
    code.textContent = this.source;
    figure.dataset.drawnFor = '';
    clearTimeout(Number(dom.dataset.redraw));
    dom.dataset.redraw = String(setTimeout(() => void this.draw(view, dom), REDRAW_MS));
    // The scheme listener draws whatever the figure holds, so it still fits.
    return true;
  }
  async draw(view: EditorView, wrap: HTMLElement) {
    const figure = wrap.querySelector<HTMLElement>('.diagram');
    if (!figure) return;
    await drawFigure(figure, { keepPicture: this.editing });
    if (!wrap.isConnected) return;
    if (!this.editing) diagramHeights.set(this.source, wrap.getBoundingClientRect().height);
    view.requestMeasure();
  }
  destroy(dom: HTMLElement) {
    clearTimeout(Number(dom.dataset.redraw));
    unfollow.get(dom)?.();
    unfollow.delete(dom);
  }
  ignoreEvent() {
    return true;
  }
}

/** Where a click on a drawn diagram puts the cursor: in its text, on the
 *  character clicked when its text is what shows, else at its start. */
function diagramPosition(view: EditorView, from: number, e: MouseEvent): number {
  let fence: SyntaxNode | null = null;
  syntaxTree(view.state).iterate({
    from,
    to: from + 1,
    enter: (n) => {
      if (n.name === 'FencedCode') {
        fence = n.node;
        return false;
      }
    },
  });
  if (!fence) return from;
  const f = fence as SyntaxNode;
  const text = f.getChild('CodeText');
  if (!text) return view.state.doc.lineAt(f.from).to;
  const code = (e.target as Element).closest?.('.diagram-source code');
  if (code) {
    const caret = caretIn(code, e.clientX, e.clientY);
    if (caret !== null) return Math.min(text.from + caret, text.to);
  }
  return text.from;
}

/** The offset into `el`'s text at the point (x, y), if it is in it. */
function caretIn(el: Element, x: number, y: number): number | null {
  const doc = document as Document & {
    caretPositionFromPoint?: (x: number, y: number) => { offsetNode: Node; offset: number } | null;
    caretRangeFromPoint?: (x: number, y: number) => { startContainer: Node; startOffset: number } | null;
  };
  const position = doc.caretPositionFromPoint?.(x, y);
  const at = position
    ? { node: position.offsetNode, offset: position.offset }
    : (() => {
        const range = doc.caretRangeFromPoint?.(x, y);
        return range ? { node: range.startContainer, offset: range.startOffset } : null;
      })();
  if (!at || !el.contains(at.node)) return null;
  const before = document.createRange();
  before.setStart(el, 0);
  before.setEnd(at.node, at.offset);
  return before.toString().length;
}

/** Where in the markdown a clicked cell starts: the same row and column of
 *  the table at `from`. Its first character when the cell has text, else the
 *  row's start. */
function cellPosition(view: EditorView, from: number, target: Element): number {
  let table: SyntaxNode | null = null;
  syntaxTree(view.state).iterate({
    from,
    to: from + 1,
    enter: (n) => {
      if (n.name === 'Table') {
        table = n.node;
        return false;
      }
    },
  });
  const cell = target.closest?.('th, td');
  const tr = cell?.closest('tr');
  if (!table || !cell || !tr) return from;
  const t = table as SyntaxNode;
  const header = t.getChild('TableHeader');
  const rows = t.getChildren('TableRow');
  const inHead = tr.parentElement?.tagName === 'THEAD';
  const index = inHead ? 0 : Array.from(tr.parentElement?.children ?? []).indexOf(tr) + 1;
  const row = index === 0 ? header : rows[index - 1];
  if (!row) return from;
  const cells = row.getChildren('TableCell');
  const column = Array.from(tr.children).indexOf(cell);
  return cells[column]?.from ?? row.from;
}

/** The block decorations for a state: where the syntax shows (`points`)
 *  decides which tables and which title heading are drawn. */
export function decorateBlocks(state: EditorState, tree: Tree, heading: string, points: number[]): Range<Decoration>[] {
  const out: Range<Decoration>[] = [];
  const touches = (a: number, b: number) => points.some((p) => p >= a && p <= b);

  const hidden = titleBlock(state, tree, heading);
  if (hidden && !touches(hidden.from, hidden.to)) out.push(HIDDEN_BLOCK.range(hidden.from, hidden.to));

  const address = state.facet(livePreviewOptions).source ?? '';
  const front = frontBlock(state, tree);
  if (front && !touches(front.from, front.to)) {
    const values = frontValues(front.yaml);
    if (values) out.push(Decoration.replace({ block: true, widget: new FrontmatterWidget(front.yaml, values, address) }).range(front.from, front.to));
  }
  tree.iterate({
    enter: (n) => {
      if (n.name === 'Document') return;
      if (n.name === 'Paragraph') {
        const images = lineImages(state, n.node);
        if (!images) return false;
        const line = state.doc.lineAt(n.from);
        const shown = images.map((img) => ({ url: imageSource(address, img.src), alt: img.alt }));
        if (touches(line.from, line.to)) {
          // Being written: the markdown, and the pictures under it.
          out.push(Decoration.widget({ block: true, side: 1, widget: new ImageBlock(shown, true) }).range(line.to));
        } else {
          out.push(Decoration.replace({ block: true, widget: new ImageBlock(shown, false) }).range(line.from, line.to));
        }
        return false;
      }
      if (n.name === 'FencedCode') {
        const info = n.node.getChild('CodeInfo');
        if (!info || !isDiagramFence(state.sliceDoc(info.from, info.to))) return false;
        const first = state.doc.lineAt(n.from);
        const last = state.doc.lineAt(n.to);
        // As for a table: only a block that owns its lines.
        if (n.from !== first.from) return false;
        const text = n.node.getChild('CodeText');
        const source = text ? state.sliceDoc(text.from, text.to) : '';
        if (touches(first.from, last.to)) {
          out.push(Decoration.widget({ block: true, side: 1, widget: new DiagramWidget(source, true) }).range(last.to));
        } else {
          out.push(Decoration.replace({ block: true, widget: new DiagramWidget(source, false) }).range(first.from, last.to));
        }
        return false;
      }
      if (n.name !== 'Table') return false;
      const first = state.doc.lineAt(n.from);
      const last = state.doc.lineAt(n.to);
      // Only a table that owns its lines: one inside a list item or a quote
      // shares them with the item's indentation or the quote's ">".
      if (n.from !== first.from || touches(first.from, last.to)) return false;
      const source = state.sliceDoc(first.from, last.to);
      out.push(Decoration.replace({
        block: true,
        widget: new TableWidget(source, address, last.number - first.number),
      }).range(first.from, last.to));
      return false;
    },
  });

  for (const r of softBreaks(state, tree)) out.push(SPACE.range(r.from, r.to));
  return out;
}

const blocks = StateField.define<DecorationSet>({
  create: (state) => build(state),
  update: (deco, tr) => {
    if (
      tr.docChanged || tr.selection ||
      tr.effects.some((e) => e.is(setTitle)) ||
      syntaxTree(tr.startState) !== syntaxTree(tr.state)
    ) {
      return build(tr.state);
    }
    return deco.map(tr.changes);
  },
  provide: (f) => EditorView.decorations.from(f),
});

/** Where the cursor is, whatever the focus or the hold on entry: inline
 *  syntax can wait for the first keystroke, but a table or a heading the
 *  cursor is in must be its text at once -- clicking a cell while reading
 *  opens the editor with the cursor in that cell, and a drawn table there
 *  would take the first keystroke somewhere else. */
function cursorPoints(state: EditorState): number[] {
  return state.selection.ranges.flatMap((r) => [r.anchor, r.head]);
}

function build(state: EditorState): DecorationSet {
  try {
    return Decoration.set(decorateBlocks(state, syntaxTree(state), state.field(title), cursorPoints(state)), true);
  } catch (err) {
    // As in livePreview.ts: plain markdown rather than broken, and loud.
    console.error('live preview blocks', err);
    return Decoration.none;
  }
}

/* --- Enter --------------------------------------------------------------- */

/** The paragraph at `pos`, if it is a plain one: not in a list item or a
 *  quote, which continue themselves on Enter (lang-markdown's keymap). */
function plainParagraph(state: EditorState, pos: number): SyntaxNode | null {
  let paragraph: SyntaxNode | null = null;
  for (let n: SyntaxNode | null = syntaxTree(state).resolveInner(pos, -1); n; n = n.parent) {
    if (n.name === 'ListItem' || n.name === 'Blockquote') return null;
    if (n.name === 'Paragraph') paragraph = n;
  }
  return paragraph;
}

/** Enter in a paragraph starts a new one. A single line break would be
 *  joined back into the paragraph -- here as when it is read -- so the
 *  writer would press Enter and see nothing happen. Beside a soft break,
 *  the break itself becomes the paragraph break rather than gaining one. */
export const splitParagraph: Command = (view) => {
  const { state } = view;
  if (state.readOnly || state.selection.ranges.length > 1) return false;
  const range = state.selection.main;
  const paragraph = plainParagraph(state, range.head);
  if (!paragraph) return false;
  let { from, to } = range;
  if (range.empty) {
    const beside = softBreaks(state, syntaxTree(state)).find((b) => b.from <= range.head && range.head <= b.to);
    if (beside) ({ from, to } = beside);
  }
  view.dispatch(state.update({
    changes: { from, to, insert: '\n\n' },
    selection: { anchor: from + 2 },
    scrollIntoView: true,
    userEvent: 'input',
  }));
  return true;
};

/** Shift-Enter in a paragraph: a line break that stays one -- a backslash at
 *  the end of the line, which renders as a break and is not joined. */
export const lineBreak: Command = (view) => {
  const { state } = view;
  if (state.readOnly || state.selection.ranges.length > 1) return false;
  const range = state.selection.main;
  if (!plainParagraph(state, range.head)) return false;
  view.dispatch(state.update({
    changes: { from: range.from, to: range.to, insert: '\\\n' },
    selection: { anchor: range.from + 2 },
    scrollIntoView: true,
    userEvent: 'input',
  }));
  return true;
};

/** End goes to the end of what is there. The line's visual end can sit
 *  before syntax that is hidden there -- a link's "](address)", a closing
 *  "**" -- and stopping before it put the cursor inside the link, so what was
 *  typed next became part of its words. Where the two look the same, the
 *  cursor goes past the hidden syntax. */
export const lineEnd: Command = (view) => {
  if (!cursorLineBoundaryForward(view)) return false;
  const range = view.state.selection.main;
  const line = view.state.doc.lineAt(range.head);
  if (!range.empty || range.head >= line.to) return true;
  const here = view.coordsAtPos(range.head, 1);
  const end = view.coordsAtPos(line.to, -1);
  if (here && end && Math.abs(here.left - end.left) < 1 && Math.abs(here.top - end.top) < 1) {
    view.dispatch({ selection: { anchor: line.to }, userEvent: 'select' });
  }
  return true;
};

/** The block layer of live preview, and the keys that go with it. */
export function liveBlocks() {
  return [
    title,
    blocks,
    Prec.high(keymap.of([
      { key: 'Enter', run: splitParagraph },
      { key: 'Shift-Enter', run: lineBreak },
      { key: 'End', mac: 'Cmd-ArrowRight', run: lineEnd },
    ])),
  ];
}

/** Where the cursor starts when the page is opened for editing without a
 *  click: past the frontmatter, and past a title heading that is not shown. */
export function startPast(state: EditorState, heading: string): number {
  // A state not yet in a view has not been parsed; the top is enough.
  const tree = ensureSyntaxTree(state, Math.min(state.doc.length, 5000), 100) ?? syntaxTree(state);
  const hidden = titleBlock(state, tree, heading);
  if (hidden) return Math.min(state.doc.length, hidden.to + 1);
  const front = frontBlock(state, tree);
  return front ? Math.min(state.doc.length, front.to + 1) : 0;
}
