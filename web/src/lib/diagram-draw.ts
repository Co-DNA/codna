import DOMPurify from 'dompurify';
import { onSchemeChange } from './diagram';

/* Drawing diagrams (diagram.ts): mermaid, the colours it draws in, and what
 * of its output reaches the page. Its own chunk, fetched by the first page
 * with a diagram on it; mermaid is a further one, fetched with it. */

/** What a diagram became: its picture, or why there is none. */
export type Drawing = { svg: string; id: string } | { error: string };

/* --- Colours ------------------------------------------------------------- */

/** The tokens a diagram is drawn in, read from app.css as they apply now. */
interface Palette {
  key: string;
  dark: boolean;
  font: string;
  vars: Record<string, string>;
}

const TOKENS = [
  'bg', 'bg-raised', 'bg-code', 'border', 'border-strong', 'text', 'text-muted', 'accent',
  'danger', 'danger-bg', 'warn', 'warn-bg', 'success', 'code-keyword', 'code-number', 'code-string',
] as const;
type Token = (typeof TOKENS)[number];

/** A colour as the browser computes it, as #rrggbb: rgb() and rgba() as
 *  colours compute to, and color(srgb ...) as color-mix() does. Alpha is
 *  left out; the tokens are opaque. Null for anything else. */
export function toHex(css: string): string | null {
  const s = css.trim();
  let rgb: number[] | null = null;
  let m = /^rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)/i.exec(s);
  if (m) rgb = [m[1], m[2], m[3]].map(Number);
  else if ((m = /^color\(\s*srgb\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)/i.exec(s))) rgb = [m[1], m[2], m[3]].map((v) => Number(v) * 255);
  else if ((m = /^#([0-9a-f]{6})$/i.exec(s))) return `#${m[1].toLowerCase()}`;
  if (!rgb || rgb.some((v) => !Number.isFinite(v))) return null;
  return `#${rgb.map((v) => Math.round(Math.min(255, Math.max(0, v))).toString(16).padStart(2, '0')).join('')}`;
}

/** `a` mixed into `b`, `share` of it: a tint of a colour on the page's own
 *  background, for fills that text on them must still be read against. */
export function mix(a: string, b: string, share: number): string {
  const ch = (hex: string, i: number) => parseInt(hex.slice(1 + i * 2, 3 + i * 2), 16);
  return `#${[0, 1, 2].map((i) => Math.round(ch(a, i) * share + ch(b, i) * (1 - share)).toString(16).padStart(2, '0')).join('')}`;
}

function luminance(hex: string): number {
  const ch = (i: number) => parseInt(hex.slice(1 + i * 2, 3 + i * 2), 16) / 255;
  return 0.2126 * ch(0) + 0.7152 * ch(1) + 0.0722 * ch(2);
}

/** The theme variables for a set of token colours. Neutral, as the page is:
 *  boxes on the raised background, lines in the muted text colour, the
 *  accent kept for what is actionable. Diagrams that tell things apart by
 *  colour -- pie slices, a journey's sections, git branches -- get tints of
 *  the tokens that already mean different things. */
export function themeVariables(c: Record<Token, string>, font: string): { dark: boolean; vars: Record<string, string> } {
  const dark = luminance(c.bg) < 0.5;
  const series = [c.accent, c['code-keyword'], c['code-number'], c.success, c.danger, c.warn, c['code-string'], c['text-muted']];
  const vars: Record<string, string> = {
    darkMode: String(dark),
    background: c.bg,
    fontFamily: font,
    fontSize: '15px',
    textColor: c.text,
    titleColor: c.text,
    lineColor: c['text-muted'],
    primaryColor: c['bg-raised'],
    primaryTextColor: c.text,
    primaryBorderColor: c['border-strong'],
    secondaryColor: c['bg-code'],
    secondaryTextColor: c.text,
    secondaryBorderColor: c.border,
    tertiaryColor: c['bg-code'],
    tertiaryTextColor: c.text,
    tertiaryBorderColor: c.border,
    mainBkg: c['bg-raised'],
    nodeBorder: c['border-strong'],
    nodeTextColor: c.text,
    clusterBkg: c['bg-code'],
    clusterBorder: c.border,
    edgeLabelBackground: c.bg,
    noteBkgColor: c['warn-bg'],
    noteTextColor: c.text,
    noteBorderColor: c.warn,
    actorBkg: c['bg-raised'],
    actorBorder: c['border-strong'],
    actorTextColor: c.text,
    actorLineColor: c['text-muted'],
    signalColor: c.text,
    signalTextColor: c.text,
    labelBoxBkgColor: c['bg-code'],
    labelBoxBorderColor: c.border,
    labelTextColor: c.text,
    loopTextColor: c.text,
    activationBkgColor: c['bg-code'],
    activationBorderColor: c['border-strong'],
    errorBkgColor: c['danger-bg'],
    errorTextColor: c.danger,
    pieTitleTextColor: c.text,
    pieSectionTextColor: c.text,
    pieLegendTextColor: c.text,
    pieStrokeColor: c.bg,
    pieOuterStrokeColor: c.border,
    // Flat, as the page is: no shadow under the boxes.
    dropShadow: 'none',
  };
  series.forEach((colour, i) => {
    vars[`pie${i + 1}`] = mix(colour, c.bg, 0.55);
    vars[`cScale${i}`] = mix(colour, c.bg, 0.3);
    vars[`cScaleLabel${i}`] = c.text;
    vars[`git${i}`] = colour;
    vars[`gitBranchLabel${i}`] = c.bg;
  });
  return { dark, vars };
}

let current: { scheme: string; palette: Palette } | undefined;

/** Resolves once the Georgian face is ready, when `text` has Georgian
 *  letters in it; at once otherwise, or where fonts cannot be asked for. */
async function georgianReady(text: string): Promise<void> {
  const letters = text.match(/[\u10A0-\u10FF\u1C90-\u1CBF\u2D00-\u2D2F]+/gu);
  if (!letters || typeof document === 'undefined' || !document.fonts?.load) return;
  try {
    await document.fonts.load('16px "CoDNA Georgian"', letters.join(''));
  } catch {
    // Drawn in the fallback rather than not at all.
  }
}

/** The palette as the page is drawn now: each token resolved on a probe in
 *  the document, so light-dark() has picked its side. Read again only when
 *  the scheme changes, which is all that changes the tokens. */
function palette(): Palette {
  const scheme = `${document.documentElement.dataset.theme ?? ''} ${matchMedia('(prefers-color-scheme: dark)').matches}`;
  if (current?.scheme !== scheme) current = { scheme, palette: readPalette() };
  return current.palette;
}

function readPalette(): Palette {
  const probe = document.createElement('span');
  probe.style.display = 'none';
  document.body.append(probe);
  const colours = {} as Record<Token, string>;
  try {
    const style = getComputedStyle(probe);
    for (const token of TOKENS) {
      probe.style.color = `var(--${token})`;
      colours[token] = toHex(style.color) ?? '#808080';
    }
  } finally {
    probe.remove();
  }
  const font = getComputedStyle(document.body).fontFamily || 'sans-serif';
  const { dark, vars } = themeVariables(colours, font);
  return { key: JSON.stringify(vars), dark, font, vars };
}

/* --- Drawing ------------------------------------------------------------- */

type Mermaid = (typeof import('mermaid'))['default'];

let loading: Promise<Mermaid> | undefined;

function loadMermaid(): Promise<Mermaid> {
  loading ??= import('mermaid').then(
    (m) => m.default,
    (err) => {
      loading = undefined; // the next diagram tries again
      throw err;
    },
  );
  return loading;
}

/** Mermaid's configuration for a palette. A diagram can change some of it
 *  for itself with an %%{init}%% line; never what keeps it safe -- the keys
 *  in `secure` -- nor the stylesheet and HTML labels. */
export function configFor(p: Pick<Palette, 'dark' | 'font' | 'vars'>) {
  return {
    startOnLoad: false,
    securityLevel: 'strict' as const,
    htmlLabels: false,
    flowchart: { htmlLabels: false },
    suppressErrorRendering: true,
    theme: 'base' as const,
    darkMode: p.dark,
    fontFamily: p.font,
    themeVariables: p.vars,
    secure: ['secure', 'securityLevel', 'startOnLoad', 'maxTextSize', 'suppressErrorRendering', 'maxEdges', 'htmlLabels', 'themeCSS', 'fontFamily', 'altFontFamily', 'dompurifyConfig'],
  };
}

/** Recent drawings, by palette and text: a page opened again, a diagram the
 *  cursor has left, a redraw that changed nothing, are drawn at once. */
const drawn = new Map<string, Drawing>();
const KEEP = 64;

function remember(key: string, drawing: Drawing) {
  drawn.delete(key);
  drawn.set(key, drawing);
  if (drawn.size > KEEP) drawn.delete(drawn.keys().next().value!);
}

let queue: Promise<unknown> = Promise.resolve();
let configured = '';
let count = 0;

/** A diagram's text drawn in the page's colours as they are now, or what was
 *  wrong with it. One at a time: mermaid has one configuration, set here
 *  for each palette in turn. */
export function drawDiagram(source: string): Promise<Drawing> {
  const p = palette();
  const key = `${p.key}\n${source}`;
  const hit = drawn.get(key);
  if (hit) return Promise.resolve(hit);
  const run = queue.then(async (): Promise<Drawing> => {
    let mermaid: Mermaid;
    try {
      mermaid = await loadMermaid();
    } catch {
      return { error: 'Diagrams could not be loaded. Reload the page to try again.' };
    }
    if (configured !== p.key) {
      mermaid.initialize(configFor(p));
      configured = p.key;
    }
    // Mermaid measures labels in the page's font as it draws. Georgian
    // comes from a web font, loaded only when a page has some: wait for it,
    // or the boxes are sized for the fallback and the words overflow them.
    await georgianReady(source);
    // Ends in a letter, so no id is the start of another (dgm1x, dgm10x).
    const id = `dgm${++count}x`;
    let drawing: Drawing;
    try {
      const { svg } = await mermaid.render(id, source);
      const clean = cleanSvg(svg, id);
      drawing = clean ? { svg: clean, id } : { error: 'This diagram could not be drawn.' };
    } catch (err) {
      drawing = { error: errorLine(err) };
    } finally {
      // What mermaid leaves in the page while it measures, if it failed.
      document.getElementById(id)?.remove();
      document.getElementById(`d${id}`)?.remove();
    }
    remember(key, drawing);
    return drawing;
  });
  queue = run.catch(() => {});
  return run;
}

/** A drawing already made for this text in these colours, if there is one. */
export function drawnAlready(source: string): Drawing | undefined {
  return drawn.get(`${palette().key}\n${source}`);
}

/** What mermaid said was wrong, on one line: its first, which says where
 *  ("Parse error on line 3"), and that the text stopped short when that is
 *  what it found. The tokens it expected instead are its grammar's names
 *  ('NODE_STRING', 'AMP'), which say nothing to whoever wrote the text. */
export function errorLine(err: unknown): string {
  const message = err instanceof Error ? err.message : typeof err === 'string' ? err : '';
  const lines = message.split('\n').map((l) => l.trim()).filter(Boolean);
  if (lines.length === 0) return 'This diagram could not be drawn.';
  let line = lines[0].replace(/[:.]$/, '');
  // The parser calls the end of the text token 1 when it has no name for it.
  if (/got '(1|EOF)'/.test(message)) line += ': the text ends too soon';
  return line.length > 200 ? `${line.slice(0, 199)}…` : line;
}

/* --- What reaches the page ------------------------------------------------ */

/** Mermaid's SVG, sanitised as SVG, with its stylesheet kept to rules about
 *  this diagram. Mermaid scopes its own rules under the diagram's id; a
 *  rule that is not -- from a class definition written to break out of
 *  that, say -- would restyle the page around it, and is dropped.
 *
 *  A diagram is a picture, not a menu: what a `click` line made a link is
 *  drawn as it is, but leads nowhere. Such a link would take the reader out
 *  of the app in the same tab, and a page's own relative links would not
 *  even resolve. */
export function cleanSvg(svg: string, id: string): string {
  const fragment = DOMPurify.sanitize(svg, {
    USE_PROFILES: { svg: true, svgFilters: true },
    RETURN_DOM_FRAGMENT: true,
  });
  for (const style of Array.from(fragment.querySelectorAll('style'))) {
    style.textContent = scopedCss(style.textContent ?? '', `#${id}`);
  }
  for (const link of Array.from(fragment.querySelectorAll('a'))) link.replaceWith(...Array.from(link.childNodes));
  for (const el of Array.from(fragment.querySelectorAll('.clickable'))) el.classList.remove('clickable');
  const root = fragment.firstElementChild;
  if (!root || root.tagName.toLowerCase() !== 'svg') return '';
  return root.outerHTML;
}

/** The rules of `css` whose every selector starts with `scope`, and its
 *  keyframes, which edges are animated with. Nothing else: no @import, no
 *  @font-face, no rule about the page. */
export function scopedCss(css: string, scope: string): string {
  const sheet = new CSSStyleSheet();
  try {
    sheet.replaceSync(css);
  } catch {
    return '';
  }
  const kept: string[] = [];
  for (const rule of Array.from(sheet.cssRules)) {
    if (rule.constructor.name === 'CSSKeyframesRule' || rule.cssText.startsWith('@keyframes')) {
      kept.push(rule.cssText);
      continue;
    }
    const selector = (rule as CSSStyleRule).selectorText;
    if (typeof selector !== 'string' || !selector) continue;
    if (selectors(selector).every((s) => inScope(s, scope))) kept.push(rule.cssText);
  }
  return kept.join('\n');
}

function inScope(selector: string, scope: string): boolean {
  return selector === scope || (selector.startsWith(scope) && /^[\s.:#[>+~]/.test(selector.slice(scope.length)));
}

/** A selector list's selectors: split on its commas, but not on those
 *  inside brackets, :is(a, b) or [title="a,b"]. */
function selectors(list: string): string[] {
  const out: string[] = [];
  let depth = 0;
  let quote = '';
  let start = 0;
  for (let i = 0; i < list.length; i++) {
    const ch = list[i];
    if (quote) {
      if (ch === quote) quote = '';
      else if (ch === '\\') i++;
    } else if (ch === '"' || ch === "'") quote = ch;
    else if (ch === '(' || ch === '[') depth++;
    else if (ch === ')' || ch === ']') depth--;
    else if (ch === ',' && depth === 0) {
      out.push(list.slice(start, i).trim());
      start = i + 1;
    }
  }
  out.push(list.slice(start).trim());
  return out;
}

/* --- Figures -------------------------------------------------------------- */

export interface DrawOptions {
  /** Keep the last picture when the text no longer parses, with what is
   *  wrong under it: the editor's copy under text being written, which
   *  would otherwise flicker between the two at every keystroke. */
  keepPicture?: boolean;
  /** A click on the picture opens it full size: while reading, where a
   *  click has nothing else to do. In the editor it puts the cursor in the
   *  text, and the expand button is the way to it. */
  opensOnClick?: boolean;
}

/** Shows `drawing` in its figure: the picture, shrunk to the column when it
 *  is wider, with a button that opens it full size; or the text, with what
 *  was wrong under it. */
export function showDrawing(figure: HTMLElement, drawing: Drawing, key = '', options: DrawOptions = {}): void {
  figure.querySelector(':scope > .diagram-error')?.remove();
  figure.dataset.drawnFor = key;
  if ('error' in drawing) {
    const error = document.createElement('p');
    error.className = 'diagram-error';
    error.textContent = drawing.error;
    figure.append(error);
    if (options.keepPicture && figure.querySelector(':scope > .diagram-canvas')) return;
    figure.querySelector(':scope > .diagram-canvas')?.remove();
    figure.querySelector(':scope > .diagram-expand')?.remove();
    figure.dataset.diagram = 'error';
    return;
  }
  figure.querySelector(':scope > .diagram-canvas')?.remove();
  figure.querySelector(':scope > .diagram-expand')?.remove();
  const canvas = document.createElement('div');
  canvas.className = 'diagram-canvas';
  // Its own ids, so the same diagram twice on a page keeps its arrows.
  canvas.innerHTML = drawing.svg.replaceAll(drawing.id, `dgm${++count}x`);
  const svg = canvas.querySelector('svg');
  if (svg) naturalSize(svg);
  const open = () => openDiagram(sourceOf(figure), expand);
  if (options.opensOnClick) {
    canvas.classList.add('diagram-opens');
    canvas.addEventListener('click', () => {
      // Not the end of selecting a label's words.
      if (getSelection()?.isCollapsed ?? true) open();
    });
  }
  const expand = button('diagram-expand', 'View full size', MAXIMIZE);
  // Before the editor sees the press, which would put the cursor in the text.
  expand.addEventListener('mousedown', (e) => {
    e.preventDefault();
    e.stopPropagation();
  });
  expand.addEventListener('click', (e) => {
    e.stopPropagation();
    open();
  });
  figure.append(canvas, expand);
  figure.dataset.diagram = 'drawn';
}

/** The picture's size as drawn, in its attributes. CSS shrinks it to the
 *  column when it is wider (app.css); the full view (openDiagram) scales it
 *  from there. */
function naturalSize(svg: SVGSVGElement): { width: number; height: number } | null {
  const box = svg.getAttribute('viewBox')?.split(/[\s,]+/).map(Number);
  if (!box || box.length !== 4 || !box.every(Number.isFinite)) return null;
  svg.style.removeProperty('max-width');
  const size = { width: Math.ceil(box[2]), height: Math.ceil(box[3]) };
  svg.setAttribute('width', String(size.width));
  svg.setAttribute('height', String(size.height));
  return size;
}

/* --- Full size ------------------------------------------------------------ */

/** The zoom levels the full view steps through. */
const ZOOMS = [0.25, 0.33, 0.5, 0.67, 0.75, 0.9, 1, 1.25, 1.5, 2, 3];

/** How large a diagram opens: as wide as the window lets it, up to half as
 *  large again as drawn. Fitted to the width alone, so a tall diagram is
 *  scrolled down rather than shrunk to the window's height. */
export function fitScale(width: number, room: number): number {
  if (!(width > 0) || !(room > 0)) return 1;
  return Math.min(room / width, 1.5);
}

/** The next zoom level from `scale`, in (1) or out (-1). */
export function stepZoom(scale: number, direction: 1 | -1): number {
  if (direction > 0) return ZOOMS.find((z) => z > scale + 0.001) ?? ZOOMS[ZOOMS.length - 1];
  return [...ZOOMS].reverse().find((z) => z < scale - 0.001) ?? ZOOMS[0];
}

/** Opens a diagram over the page, as large as the window allows: zoomed with
 *  its buttons, the keys + - 0, or a pinch (Ctrl- or ⌘-wheel), and moved
 *  around by dragging it. Escape, Close or a click outside it closes it,
 *  and focus goes back to where it came from. It is drawn again from its
 *  text, so it follows the theme like the page. */
export function openDiagram(source: string, from?: HTMLElement): void {
  const dialog = document.createElement('dialog');
  dialog.className = 'diagram-view';
  dialog.setAttribute('aria-label', 'Diagram');
  const bar = document.createElement('div');
  bar.className = 'diagram-view-bar';
  const out = button('icon-btn', 'Zoom out', MINUS);
  const level = button('btn small diagram-view-level', 'Fit to the window');
  const zoomIn = button('icon-btn', 'Zoom in', PLUS);
  const close = button('icon-btn', 'Close', CLOSE);
  bar.append(out, level, zoomIn, close);
  const area = document.createElement('div');
  area.className = 'diagram-view-area';
  const stage = document.createElement('div');
  stage.className = 'diagram-view-stage';
  area.append(stage);
  dialog.append(bar, area);

  let size: { width: number; height: number } | null = null;
  let scale = 1;
  let fitted = true;
  const room = () => area.clientWidth - 48;
  const apply = (next: number, around?: { x: number; y: number }) => {
    const svg = stage.querySelector('svg');
    if (!svg || !size) return;
    // The point under the pointer stays under it.
    const box = area.getBoundingClientRect();
    const at = around ?? { x: box.left + area.clientWidth / 2, y: box.top + area.clientHeight / 2 };
    const fx = (area.scrollLeft + at.x - box.left) / Math.max(1, area.scrollWidth);
    const fy = (area.scrollTop + at.y - box.top) / Math.max(1, area.scrollHeight);
    scale = next;
    svg.setAttribute('width', String(Math.round(size.width * scale)));
    svg.setAttribute('height', String(Math.round(size.height * scale)));
    const percent = `${Math.round(scale * 100)}%`;
    level.textContent = percent;
    const label = `${percent}: ${fitted && Math.abs(scale - 1) > 0.001 ? 'show at actual size' : 'fit to the window'}`;
    level.setAttribute('aria-label', label);
    level.title = label;
    area.scrollLeft = fx * area.scrollWidth - (at.x - box.left);
    area.scrollTop = fy * area.scrollHeight - (at.y - box.top);
  };
  const fit = () => {
    fitted = true;
    apply(fitScale(size?.width ?? 0, room()));
  };
  const zoom = (direction: 1 | -1, around?: { x: number; y: number }) => {
    fitted = false;
    apply(stepZoom(scale, direction), around);
  };
  const show = async () => {
    const drawing = await drawDiagram(source);
    if (!dialog.isConnected) return;
    stage.replaceChildren();
    if ('error' in drawing) {
      const error = document.createElement('p');
      error.className = 'diagram-error';
      error.textContent = drawing.error;
      stage.append(error);
      return;
    }
    stage.innerHTML = drawing.svg.replaceAll(drawing.id, `dgm${++count}x`);
    const svg = stage.querySelector('svg');
    size = svg ? naturalSize(svg) : null;
    if (fitted) fit();
    else apply(scale);
  };

  out.addEventListener('click', () => zoom(-1));
  zoomIn.addEventListener('click', () => zoom(1));
  level.addEventListener('click', () => (fitted && Math.abs(scale - 1) > 0.001 ? ((fitted = false), apply(1)) : fit()));
  close.addEventListener('click', () => dialog.close());
  dialog.addEventListener('keydown', (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === '+' || e.key === '=') zoom(1);
    else if (e.key === '-') zoom(-1);
    else if (e.key === '0') fit();
    else return;
    e.preventDefault();
  });
  area.addEventListener('wheel', (e) => {
    if (!e.ctrlKey && !e.metaKey) return;
    e.preventDefault();
    zoom(e.deltaY < 0 ? 1 : -1, { x: e.clientX, y: e.clientY });
  }, { passive: false });
  // Dragging the picture moves it, as a map does.
  area.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    const start = { x: e.clientX, y: e.clientY, left: area.scrollLeft, top: area.scrollTop };
    area.setPointerCapture(e.pointerId);
    area.classList.add('dragging');
    const move = (m: PointerEvent) => {
      area.scrollLeft = start.left - (m.clientX - start.x);
      area.scrollTop = start.top - (m.clientY - start.y);
    };
    const end = () => {
      area.classList.remove('dragging');
      area.removeEventListener('pointermove', move);
    };
    area.addEventListener('pointermove', move);
    area.addEventListener('pointerup', end, { once: true });
    area.addEventListener('pointercancel', end, { once: true });
  });
  // A click on the backdrop, outside the box, closes it.
  dialog.addEventListener('click', (e) => {
    const r = dialog.getBoundingClientRect();
    if (e.target === dialog && (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom)) dialog.close();
  });
  const stop = onSchemeChange(() => void show());
  const resize = () => fitted && fit();
  addEventListener('resize', resize);
  dialog.addEventListener('close', () => {
    stop();
    removeEventListener('resize', resize);
    dialog.remove();
    from?.focus({ preventScroll: true });
  });

  document.body.append(dialog);
  dialog.showModal();
  close.focus();
  void show();
}

/* --- Buttons --------------------------------------------------------------- */

// Lucide's icons, as the rest of the app draws them: maximize-2, minus,
// plus and x.
const MAXIMIZE = ['M15 3h6v6', 'M9 21H3v-6', 'M21 3l-7 7', 'M3 21l7-7'];
const MINUS = ['M5 12h14'];
const PLUS = ['M5 12h14', 'M12 5v14'];
const CLOSE = ['M18 6 6 18', 'm6 6 12 12'];

function button(className: string, label: string, icon?: string[]): HTMLButtonElement {
  const b = document.createElement('button');
  b.type = 'button';
  b.className = className;
  b.setAttribute('aria-label', label);
  b.title = label;
  if (!icon) return b;
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  for (const [k, v] of Object.entries({ viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': '2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true', class: 'lucide' })) {
    svg.setAttribute(k, v);
  }
  for (const d of icon) {
    const path = document.createElementNS(ns, 'path');
    path.setAttribute('d', d);
    svg.append(path);
  }
  b.append(svg);
  return b;
}

function sourceOf(figure: HTMLElement): string {
  return figure.querySelector(':scope > .diagram-source')?.textContent ?? '';
}

/** Draws one figure: at once if it has been drawn before in these colours,
 *  else once mermaid has drawn it. A figure already showing a picture keeps
 *  it until the new one is ready, so a change of theme does not flash. */
export async function drawFigure(figure: HTMLElement, options: DrawOptions = {}): Promise<void> {
  const source = sourceOf(figure);
  const key = palette().key;
  if (figure.dataset.drawnFor === key) return;
  const ready = drawnAlready(source);
  if (ready) return showDrawing(figure, ready, key, options);
  if (figure.dataset.diagram !== 'drawn') figure.dataset.diagram = 'pending';
  const drawing = await drawDiagram(source);
  // Not if the text changed meanwhile: the drawing of the new text is next.
  if (figure.isConnected && sourceOf(figure) === source) showDrawing(figure, drawing, key, options);
}

/** Draws every diagram under `root` that is not drawn in the colours the
 *  page has now. */
export async function drawAll(root: HTMLElement): Promise<void> {
  for (const figure of Array.from(root.querySelectorAll<HTMLElement>('.diagram'))) {
    if (!root.isConnected) return; // the reader has moved on
    await drawFigure(figure, { opensOnClick: true });
  }
}
