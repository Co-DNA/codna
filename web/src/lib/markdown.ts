import DOMPurify from 'dompurify';
import { marked } from 'marked';
import { docHref, fileUrl, formatAddress, parseAddress, resolveFileHref, resolveHref, slugify, type Address } from './address';
import { dashboardFigure, drawingUrl, isDrawingName } from './dashboard';
import { diagramFigure, isDiagramFence } from './diagram';
import { readSheet, sheetFigure } from './sheet';

marked.setOptions({ gfm: true, breaks: false });

export interface Heading {
  id: string;
  text: string;
  level: number;
}

export interface RenderOptions {
  /** The document's title. A first heading that only repeats it is left out:
   *  the page shows the title already, above the body, and the table of
   *  contents need not open with it. Most documents begin that way, because
   *  markdown files, and the agents that write them, do. */
  title?: string;
  /** Leave out everything that would make the browser fetch from another
   *  site as the text is drawn: an image there becomes a link to it. For
   *  text a model wrote and no person has looked at yet (a chat answer, a
   *  page the chat offers to make): an image's address is fetched without a
   *  click, so text the model read could have it carry away what it read. */
  noRemoteLoads?: boolean;
}

export interface Rendered {
  html: string;
  headings: Heading[];
  /** Languages named on fenced code blocks, for the lazy highlighter. */
  codeLanguages: string[];
  /** How many diagrams there are to draw (diagram.ts). */
  diagrams: number;
  /** How many dashboards there are to put in frames (dashboard.ts). */
  dashboards: number;
  /** How many datasets of rows there are to draw as grids (sheet.ts). */
  sheets: number;
}

// What a page's HTML may not hold, beyond what DOMPurify's html profile takes
// out (scripts, handlers, frames).
//
// A page is drawn inside the app, at the app's own address, in front of
// whoever opens it. So a form in a page is the app's form as far as the
// browser and the server can tell: it posts to the API with the reader's
// session, and one click on a button stretched over the page shared the
// reader's folder with whoever wrote it. Nothing a page is for needs a
// control that submits, so none is drawn: the element goes and what it held
// stays as text. The one control left is a task's checkbox.
//
// A <style> element goes with them. Its rules are not the page's: they apply
// to the whole app, which is how that button was stretched, and how a page
// could redraw the sidebar or ask another site for a picture when a link with
// a given address is on screen.
//
// A style attribute stays, on the page's own elements, for what it says of
// the element's own text and box: its colour, weight, alignment, size. What
// would take the element out of the page goes, since a box laid over the app
// with position: fixed can be drawn as the app's own "your session expired"
// and its link taken for the app's. So do a url(), which loads from another
// site, and anything this list does not name.
const FORM_TAGS = ['form', 'button', 'select', 'option', 'optgroup', 'textarea', 'fieldset', 'legend', 'label',
  'datalist', 'output'];
const FORM_ATTRS = ['action', 'method', 'enctype', 'form', 'formaction', 'formmethod', 'formenctype', 'formtarget',
  'formnovalidate', 'for', 'ping'];
const STYLE_KEPT = new Set(['color', 'background-color', 'text-align', 'vertical-align', 'font-weight', 'font-style',
  'font-size', 'text-decoration', 'white-space', 'width', 'max-width', 'min-width', 'height', 'max-height',
  'border', 'border-color', 'border-radius', 'padding']);
// A value of words, numbers and a colour or calc's brackets: no quote, slash,
// backslash or @, so no string, comment, escape or address hides in it.
const STYLE_VALUE = /^[a-z0-9#%.,()\s+-]+$/i;
const STYLE_CALLS = /\b(?!rgba?\(|hsla?\(|calc\(|min\(|max\(|clamp\()[a-z-]+\(/i;

/** What of a style attribute a page keeps: the declarations STYLE_KEPT names,
 *  each with a plain value, written back in order. */
export function heldStyle(style: string): string {
  const kept: string[] = [];
  for (const part of style.split(';')) {
    const colon = part.indexOf(':');
    if (colon < 0) continue;
    const name = part.slice(0, colon).trim().toLowerCase();
    const value = part.slice(colon + 1).trim();
    if (!STYLE_KEPT.has(name) || !value || value.length > 80) continue;
    if (!STYLE_VALUE.test(value) || STYLE_CALLS.test(value)) continue;
    kept.push(`${name}: ${value}`);
  }
  return kept.join('; ');
}

// A dialog or a popover is the app's to open: one written into a page is drawn
// over it as the app's own would be, and while it is open the app takes a
// dialog to be up and its plain-key shortcuts stand down.
const OVER_TAGS = ['dialog'];
const OVER_ATTRS = ['popover', 'popovertarget', 'popovertargetaction'];
const PAGE_HTML = {
  USE_PROFILES: { html: true },
  FORBID_TAGS: [...FORM_TAGS, ...OVER_TAGS, 'style'],
  FORBID_ATTR: [...FORM_ATTRS, ...OVER_ATTRS],
};

// The marks the steps below put on what they recognised: a page's own file, a
// link to another page, a task's place in the markdown, a figure to frame.
// The app acts on them afterwards, so none may arrive already written in the
// page's HTML: an image marked as the page's own file was left alone by the
// step that holds back images from other sites. Only where a block sits in
// the markdown is written before sanitising, by renderLocated.
const MARKS_KEPT = new Set(['data-md-from', 'data-md-to']);

/** Holds a sanitised page to what a page may be, on the parsed document: the
 *  same rules as PAGE_HTML, kept here as well so they do not rest on one
 *  library's options, and the ones a list of tags cannot say. */
export function holdToAPage(doc: Document) {
  for (const el of Array.from(doc.querySelectorAll('style'))) el.remove();
  for (const el of Array.from(doc.querySelectorAll([...FORM_TAGS, ...OVER_TAGS].join(',')))) el.replaceWith(...Array.from(el.childNodes));
  for (const input of Array.from(doc.querySelectorAll('input'))) {
    if ((input.getAttribute('type') ?? '').toLowerCase() !== 'checkbox') {
      input.remove();
      continue;
    }
    for (const attr of Array.from(input.attributes)) {
      if (!['type', 'checked', 'disabled'].includes(attr.name)) input.removeAttribute(attr.name);
    }
  }
  for (const el of Array.from(doc.querySelectorAll('*'))) {
    for (const attr of Array.from(el.attributes)) {
      if (FORM_ATTRS.includes(attr.name) || OVER_ATTRS.includes(attr.name) || (attr.name.startsWith('data-') && !MARKS_KEPT.has(attr.name))) {
        el.removeAttribute(attr.name);
      } else if (attr.name === 'style') {
        const style = heldStyle(attr.value);
        if (style) el.setAttribute('style', style);
        else el.removeAttribute('style');
      }
    }
  }
}

/** Renders a document body to HTML: sanitised, with internal links rewritten
 * to app routes and headings given anchors.
 *
 * Sanitising comes first and everything else after, because DOMPurify drops
 * attributes it does not know (target among them) and would undo the link
 * rewrite. A body can carry anything an author, an agent, or an ingested
 * file put in it, so nothing reaches {@html} that has not been through it.
 *
 * Without the link rewrite, a link written as ../permissions.md would leave
 * the app and 404 — which on a corpus where every page links to several
 * others would make the whole thing feel broken. */
export function renderMarkdown(body: string, sourceAddress: string, options: RenderOptions = {}): Rendered {
  const raw = renderLocated(body);
  // data-* attributes survive: DOMPurify keeps them unless told otherwise.
  const clean = DOMPurify.sanitize(raw, PAGE_HTML);

  // Parsed rather than regexed: the bodies here contain code blocks full of
  // things that look like links, and the parser already knows which are real.
  const doc = new DOMParser().parseFromString(clean, 'text/html');
  holdToAPage(doc);
  tagTasks(doc, body.replace(/\r\n?/g, '\n'));
  if (options.title) dropRepeatedTitle(doc, options.title);
  const source = parseAddress(sourceAddress);
  rewriteLinks(doc, source);
  const dashboards = markDashboards(doc, source);
  const sheets = markDatasets(doc, body.replace(/\r\n?/g, '\n'), dashboards > 0);
  rewriteImages(doc, source);
  holdOwnLoads(doc);
  if (options.noRemoteLoads) holdRemoteLoads(doc);
  const headings = anchorHeadings(doc);
  const diagrams = markDiagrams(doc);
  makeCallouts(doc);
  frameCode(doc);
  frameTables(doc);
  const codeLanguages = collectLanguages(doc);
  return { html: doc.body.innerHTML, headings, codeLanguages, diagrams, dashboards, sheets };
}

/** Whether an address a page would load from is this instance's own, and not
 *  one of the page files it serves: a picture or a sound there is fetched as
 *  the reader, signed in, the moment the page is drawn. */
function ownLoad(value: string): boolean {
  let url: URL;
  try {
    url = new URL(value.trim(), window.location.href);
  } catch {
    return false;
  }
  return url.origin === window.location.origin && !/^\/api\/files\//.test(url.pathname);
}

/** Takes out what a page would load from this instance itself, other than
 *  its own files: an image, a sound or a video pointed at one of the API's
 *  addresses would have every reader's browser call it, signed in as them,
 *  just by opening the page. An image becomes its caption; the other ways
 *  of loading lose the address. */
function holdOwnLoads(doc: Document) {
  for (const el of Array.from(doc.querySelectorAll('[src], [srcset], [poster], [background]'))) {
    const src = el.getAttribute('src');
    if (src !== null && ownLoad(src) && !(el.tagName === 'IMG' && el.getAttribute('data-file') === 'true')) {
      if (el.tagName === 'IMG') {
        const caption = doc.createElement('span');
        caption.className = 'img-missing';
        caption.textContent = el.getAttribute('alt') || 'Image';
        caption.title = 'An image from this site’s own addresses is not loaded in a page';
        el.replaceWith(caption);
        continue;
      }
      el.removeAttribute('src');
    }
    for (const attr of ['poster', 'background']) {
      const value = el.getAttribute(attr);
      if (value !== null && ownLoad(value)) el.removeAttribute(attr);
    }
    const set = el.getAttribute('srcset');
    if (set !== null && set.split(',').some((c) => ownLoad(c.trim().split(/\s+/)[0] ?? ''))) el.removeAttribute('srcset');
  }
}

/** Takes out what the browser would fetch from another site while drawing
 *  the document (RenderOptions.noRemoteLoads). The page's own files and
 *  inline data: images stay. An image elsewhere becomes a link that names
 *  its site, to open with a click, or its caption alone inside a link. The
 *  other ways HTML has of loading an image go too: a style (its url()), a
 *  background, a srcset, a picture's sources, an image button, a
 *  stylesheet; and sound and video, which load the same way. */
function holdRemoteLoads(doc: Document) {
  for (const img of Array.from(doc.querySelectorAll('img'))) {
    const src = img.getAttribute('src') ?? '';
    if (img.getAttribute('data-file') === 'true' || /^data:image\//i.test(src)) continue;
    const alt = (img.getAttribute('alt') ?? '').trim();
    let host = '';
    try {
      host = new URL(src).host;
    } catch {
      /* not an address: the caption alone */
    }
    if (!host || img.closest('a')) {
      const caption = doc.createElement('span');
      caption.className = 'img-remote';
      caption.textContent = alt || 'Image';
      img.replaceWith(caption);
      continue;
    }
    const link = doc.createElement('a');
    link.className = 'img-remote';
    link.setAttribute('href', src);
    link.setAttribute('target', '_blank');
    link.setAttribute('rel', 'noopener noreferrer');
    link.title = 'An image on another site is not loaded here. This opens it.';
    link.textContent = `${alt || 'Image'} (${host})`;
    img.replaceWith(link);
  }
  // Sound and video load as an image does, and say as much to their host.
  for (const el of Array.from(doc.querySelectorAll('source, style, link, input[type="image" i], audio, video, track'))) el.remove();
  for (const el of Array.from(doc.querySelectorAll('[style], [background], [srcset], [poster]'))) {
    for (const attr of ['style', 'background', 'srcset', 'poster']) el.removeAttribute(attr);
  }
}

/** Turns each image of an HTML file of the page itself, on a line of its
 *  own, into the figure its dashboard is drawn in (docs/adr/0036), where the
 *  line was in the markdown. One in the middle of text, or another page's,
 *  is drawn nowhere -- a drawing is shown only in its own page, in a frame
 *  of its own -- so its caption stands for it. A figure written into the
 *  page's HTML to look like one is not one: what marks a figure to be
 *  framed is taken off everything before the real ones are made. */
function markDashboards(doc: Document, source: Address | null): number {
  for (const forged of Array.from(doc.querySelectorAll('[data-src]'))) forged.removeAttribute('data-src');
  let count = 0;
  for (const img of Array.from(doc.querySelectorAll('img'))) {
    const file = source ? resolveFileHref(source, img.getAttribute('src') ?? '') : null;
    if (!file || !isDrawingName(file.name)) continue;
    const alt = img.getAttribute('alt') ?? '';
    const p = img.parentElement;
    const alone = p?.tagName === 'P' && p.parentElement === doc.body &&
      Array.from(p.childNodes).every((n) => n === img || (n.nodeType === Node.TEXT_NODE && !n.textContent?.trim()));
    const own = !!source && formatAddress(file.page) === formatAddress(source);
    if (!p || !alone || !own) {
      const missing = doc.createElement('span');
      missing.className = 'img-missing';
      missing.textContent = alt || file.name;
      missing.title = 'A dashboard is drawn on a line of its own';
      img.replaceWith(missing);
      continue;
    }
    const figure = dashboardFigure(doc, drawingUrl(file), alt);
    for (const name of ['data-md-from', 'data-md-to']) {
      const value = p.getAttribute(name);
      if (value !== null) figure.setAttribute(name, value);
    }
    p.replaceWith(figure);
    count++;
  }
  return count;
}

// A dataset's fence: json and its name (internal/markdown/datasets.go).
const DATASET_FENCE = /^ {0,3}(?:`{3,}|~{3,})[ \t]*json[ \t]+([A-Za-z0-9][A-Za-z0-9_-]{0,63})[ \t]*$/i;

/** Each dataset that is rows becomes the figure its grid is drawn in
 *  (sheet.ts, docs/adr/0044); datasets of rows next to each other share
 *  one set of tabs, as a workbook's worksheets do. A dataset of any other
 *  shape stays as its JSON.
 *
 *  On a page that shows a dashboard, each dataset instead folds away under
 *  its name and size: the numbers are there for whoever wants to check
 *  them, and the page reads as the dashboard. Returns how many grids there
 *  are to draw. */
function markDatasets(doc: Document, src: string, fold: boolean): number {
  let count = 0;
  let group: HTMLElement | null = null;
  for (const pre of Array.from(doc.body.children).filter((el) => el.tagName === 'PRE')) {
    const from = Number(pre.getAttribute('data-md-from'));
    if (!pre.hasAttribute('data-md-from') || !Number.isFinite(from)) continue;
    const end = src.indexOf('\n', from);
    const match = DATASET_FENCE.exec(src.slice(from, end < 0 ? undefined : end));
    if (!match) continue;
    const text = pre.textContent ?? '';
    const sheet = readSheet(text);
    const place = doc.createComment('');
    pre.replaceWith(place);
    let shown: Element = pre;
    if (sheet) {
      shown = sheetFigure(doc, match[1], sheet, pre);
      copyLocation(pre, shown);
      count++;
    }
    if (fold) {
      const details = doc.createElement('details');
      details.className = 'dataset';
      copyLocation(pre, details);
      const summary = doc.createElement('summary');
      const name = doc.createElement('code');
      name.textContent = match[1];
      summary.append(name, ` · ${datasetSize(text)}`);
      details.append(summary, shown);
      place.replaceWith(details);
      continue;
    }
    if (!sheet) {
      place.replaceWith(pre);
      group = null;
      continue;
    }
    // A grid joins the tabs of the one just before it, when nothing but
    // space is between them.
    if (group && place.previousElementSibling === group) {
      group.append(shown);
      group.setAttribute('data-md-to', shown.getAttribute('data-md-to') ?? '');
      place.remove();
    } else {
      group = doc.createElement('div');
      group.className = 'sheets';
      copyLocation(pre, group);
      group.append(shown);
      place.replaceWith(group);
    }
  }
  return count;
}

function copyLocation(from: Element, to: Element) {
  for (const name of ['data-md-from', 'data-md-to']) {
    const value = from.getAttribute(name);
    if (value !== null) to.setAttribute(name, value);
  }
}

function datasetSize(text: string): string {
  try {
    const value = JSON.parse(text);
    if (Array.isArray(value)) return value.length === 1 ? '1 row' : `${value.length} rows`;
    if (value && typeof value === 'object') return 'an object';
    return 'a value';
  } catch {
    return 'not JSON';
  }
}

// The opening tag of a top-level block, as marked writes it.
const BLOCK_OPEN = /^<(p|h[1-6]|pre|blockquote|ul|ol|table|hr)\b/;

/** Renders the body one top-level block at a time, each marked with where its
 *  markdown is: data-md-from and data-md-to, counted as the editor counts
 *  (line breaks as one character). Clicking into the text to edit it uses
 *  these to put the cursor where the reader clicked.
 *
 *  The raw text of marked's top-level tokens adds up to the source, so each
 *  block's position is a running sum -- checked against the source as it
 *  goes, and skipped rather than guessed when it does not match. Raw HTML is
 *  left unmarked: its first tag is the author's. */
export function renderLocated(body: string): string {
  const src = body.replace(/\r\n?/g, '\n');
  const tokens = marked.lexer(src);
  let at = 0;
  let html = '';
  for (const token of tokens) {
    const from = src.startsWith(token.raw, at) ? at : src.indexOf(token.raw, at);
    const out = marked.parser(Object.assign([token], { links: tokens.links }));
    html += from < 0 || token.type === 'html' ? out : out.replace(BLOCK_OPEN, `<$1 data-md-from="${from}" data-md-to="${from + token.raw.length}"`);
    if (from >= 0) at = from + token.raw.length;
  }
  return html;
}

// A task list item's line: a quote's ">" and indentation, a list marker,
// then the box -- whose "[" is what data-md-task points at.
const TASK_LINE = /^[ \t]*(?:>[ \t]?)*[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]+(\[[ xX]\])(?=[ \t]|$)/gm;

/** Gives each task's checkbox the position of its box in the markdown,
 *  data-md-task, so ticking it while reading changes that one character. A
 *  list's boxes are its task lines, in order; where the count differs (a
 *  task line quoted in a code block inside the list, say) its boxes are left
 *  without, and stay read-only, rather than tick the wrong line. */
function tagTasks(doc: Document, src: string) {
  for (const block of Array.from(doc.querySelectorAll<HTMLElement>('ul[data-md-from], ol[data-md-from], blockquote[data-md-from]'))) {
    const boxes = block.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    if (boxes.length === 0) continue;
    const from = Number(block.dataset.mdFrom);
    const raw = src.slice(from, Number(block.dataset.mdTo));
    const at = Array.from(raw.matchAll(TASK_LINE), (m) => from + m.index + m[0].length - 3);
    if (at.length !== boxes.length) continue;
    boxes.forEach((box, i) => box.setAttribute('data-md-task', String(at[i])));
  }
}

/** Removes a first <h1> that says what the title says, compared as an address
 *  would be ("CoDNA: Overview" and "codna overview" are the same heading). A
 *  heading that says anything more stays. */
function dropRepeatedTitle(doc: Document, title: string) {
  const first = doc.body.firstElementChild;
  if (first?.tagName === 'H1' && slugify(first.textContent ?? '') === slugify(title)) first.remove();
}

function rewriteLinks(doc: Document, source: Address | null) {
  for (const anchor of Array.from(doc.querySelectorAll('a[href]'))) {
    const href = anchor.getAttribute('href') ?? '';
    const target = source ? resolveHref(source, href) : null;
    if (target) {
      anchor.setAttribute('href', docHref(formatTarget(target)));
      anchor.setAttribute('data-internal', 'true');
      continue;
    }
    // A page's file -- a PDF, most often -- is fetched from where it is
    // served, which downloads it.
    const file = source ? resolveFileHref(source, href) : null;
    if (file) {
      anchor.setAttribute('href', fileUrl(file));
      anchor.setAttribute('data-file', 'true');
      continue;
    }
    // Anything genuinely external opens away from the app, and should not be
    // able to reach back through window.opener.
    if (/^https?:/i.test(href)) {
      anchor.setAttribute('target', '_blank');
      anchor.setAttribute('rel', 'noopener noreferrer');
    }
  }
}

/** Points each image that is a page's file at where it is served
 *  (docs/adr/0015): onboarding.files/diagram.png, written in the page, is
 *  /api/files/wiki/onboarding.files/diagram.png. A relative image that names
 *  no page's file has nothing behind it here -- it came in with an import,
 *  most often -- so its caption is shown in its place rather than a broken
 *  picture. Images load as they come into view. */
export function rewriteImages(doc: Document, source: Address | null) {
  for (const img of Array.from(doc.querySelectorAll('img'))) {
    const src = img.getAttribute('src') ?? '';
    img.setAttribute('loading', 'lazy');
    img.setAttribute('decoding', 'async');
    const file = source ? resolveFileHref(source, src) : null;
    if (file) {
      img.setAttribute('src', fileUrl(file));
      img.setAttribute('data-file', 'true');
      continue;
    }
    if (/^(https?:|data:image\/)/i.test(src)) continue;
    const missing = doc.createElement('span');
    missing.className = 'img-missing';
    missing.setAttribute('role', 'img');
    const alt = img.getAttribute('alt') ?? '';
    missing.setAttribute('aria-label', alt ? `Missing image: ${alt}` : 'Missing image');
    missing.textContent = alt || src;
    missing.title = `No image at ${src}`;
    img.replaceWith(missing);
  }
}

/** Gives every heading an id and a link to itself, and returns them in
 * order for a table of contents. Ids that would shadow a property of window
 * or document (DOM clobbering) are prefixed. */
function anchorHeadings(doc: Document): Heading[] {
  const headings: Heading[] = [];
  const used = new Map<string, number>();
  for (const h of Array.from(doc.querySelectorAll('h1, h2, h3, h4, h5, h6'))) {
    const text = h.textContent?.trim() ?? '';
    let id = slugify(text) || 'section';
    if (id in window || id in document) id = `s-${id}`;
    const seen = used.get(id) ?? 0;
    used.set(id, seen + 1);
    if (seen > 0) id = `${id}-${seen + 1}`;

    h.id = id;
    const link = doc.createElement('a');
    link.className = 'h-anchor';
    link.setAttribute('href', `#${id}`);
    link.setAttribute('aria-label', 'Link to this section');
    // The glyph is drawn by CSS, so the heading's text stays the heading.
    h.append(link);
    headings.push({ id, text, level: Number(h.tagName[1]) });
  }
  return headings;
}

/** Turns each ```mermaid block into the figure it is drawn in, keeping its
 *  text and where it is in the markdown. Drawing it is diagram.ts's, once
 *  the HTML is in the page; until then, and if it never is, it is code. */
function markDiagrams(doc: Document): number {
  let count = 0;
  for (const code of Array.from(doc.querySelectorAll<HTMLElement>('pre > code[class*="language-"]'))) {
    if (!isDiagramFence(/language-(\S+)/.exec(code.className)?.[1] ?? '')) continue;
    const pre = code.parentElement!;
    // The text as the editor holds it, without the fence's last line break,
    // so a diagram drawn while writing is the one drawn while reading.
    const figure = diagramFigure(doc, (code.textContent ?? '').replace(/\n$/, ''));
    for (const name of ['data-md-from', 'data-md-to']) {
      const value = pre.getAttribute(name);
      if (value !== null) figure.setAttribute(name, value);
    }
    pre.replaceWith(figure);
    count++;
  }
  return count;
}

// GitHub's alerts, which agents write as often as people do: a quote whose
// first line is [!NOTE] and the like. The label is the app's word for it.
const ALERTS: Record<string, string> = { NOTE: 'Note', TIP: 'Tip', IMPORTANT: 'Important', WARNING: 'Warning', CAUTION: 'Caution' };
const ALERT = /^\s*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\][ \t]*(?:\n|$)\s*/i;

/** Turns a top-level quote that opens with an alert marker ("> [!NOTE]")
 *  into a callout of that kind: its label, then the quote's own content,
 *  where the quote was in the markdown, so a click into it still edits
 *  there. A marker anywhere else, or in a nested quote, is left as text, as
 *  GitHub leaves it. */
function makeCallouts(doc: Document) {
  for (const quote of Array.from(doc.body.children).filter((el) => el.tagName === 'BLOCKQUOTE')) {
    const first = quote.firstElementChild;
    if (first?.tagName !== 'P') continue;
    const match = ALERT.exec(first.textContent ?? '');
    if (!match) continue;
    // Take the marker off the start of the paragraph's text.
    let left = match[0].length;
    const walker = doc.createTreeWalker(first, NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode() as Text | null; n && left > 0; n = walker.nextNode() as Text | null) {
      const cut = Math.min(left, n.data.length);
      n.data = n.data.slice(cut);
      left -= cut;
    }
    if (!first.textContent?.trim() && first.children.length === 0) first.remove();
    const kind = match[1].toUpperCase();
    const box = doc.createElement('div');
    box.className = `callout ${kind.toLowerCase()}`;
    box.setAttribute('role', 'note');
    for (const name of ['data-md-from', 'data-md-to']) {
      const value = quote.getAttribute(name);
      if (value !== null) box.setAttribute(name, value);
    }
    const label = doc.createElement('p');
    label.className = 'callout-label';
    label.textContent = ALERTS[kind];
    quote.parentNode!.insertBefore(box, quote);
    box.append(label, ...Array.from(quote.childNodes));
    quote.remove();
  }
}

/** Gives each code block a bar over it: the language it is written in, and
 *  Copy. The bar sits beside the <pre>, not in it, so the code's own text
 *  -- and where a click in it lands in the markdown -- is untouched. */
function frameCode(doc: Document) {
  for (const pre of Array.from(doc.body.children).filter((el) => el.tagName === 'PRE')) {
    const lang = /language-([\w+#.-]+)/.exec(pre.querySelector(':scope > code')?.className ?? '')?.[1];
    const frame = doc.createElement('div');
    frame.className = 'code';
    pre.parentNode!.insertBefore(frame, pre);
    const bar = doc.createElement('div');
    bar.className = 'code-bar';
    if (lang) {
      const label = doc.createElement('span');
      label.className = 'code-lang';
      label.textContent = lang;
      bar.append(label);
    }
    const copy = doc.createElement('button');
    copy.type = 'button';
    copy.className = 'code-copy';
    copy.textContent = 'Copy';
    copy.setAttribute('aria-label', lang ? `Copy the ${lang} code` : 'Copy the code');
    bar.append(copy);
    frame.append(bar, pre);
  }
}

/** Gives each table its own horizontal scroll: one wider than the column
 *  (many columns, a long address in a cell) scrolls inside the page rather
 *  than pushing the whole page sideways. The table keeps where it is in the
 *  markdown, so a click into it still edits there. */
function frameTables(doc: Document) {
  for (const table of Array.from(doc.body.children).filter((el) => el.tagName === 'TABLE')) {
    const frame = doc.createElement('div');
    frame.className = 'table-scroll';
    table.parentNode!.insertBefore(frame, table);
    frame.append(table);
  }
}

function collectLanguages(doc: Document): string[] {
  const out = new Set<string>();
  for (const code of Array.from(doc.querySelectorAll('pre > code[class*="language-"]'))) {
    const match = /language-([\w+#.-]+)/.exec(code.className);
    if (match) out.add(match[1]);
  }
  return [...out];
}

function formatTarget(a: Address): string {
  return a.path ? `${a.space}:${a.path}/${a.slug}` : `${a.space}:${a.slug}`;
}
