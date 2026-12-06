/* Dashboards (docs/adr/0036): a page shows an HTML file of its own, its
 * drawing, as ![Campaigns](campaigns.files/dashboard.html) on a line of its
 * own. The drawing is someone else's code, so it is never put in the page: it
 * is served with its page's data put in, under a policy that sandboxes it,
 * and shown in a frame sandboxed the same way. It tells the page how tall
 * it is, and the frame is made that tall.
 *
 * markdown.ts makes the figure a drawing is shown in; mountDashboards puts
 * the frame in it once the page is in the DOM, with what keeps its numbers
 * current under it. */

import type { FileRef } from './address';
import { relativeTime } from './time';

/** What a drawing's frame allows: its own scripts, and nothing else. Not
 *  allow-same-origin, which would let it act as the person reading; not
 *  popups, which would leave it a hold on the tab it opened (its links are
 *  opened by the page, below); not downloads, which would let it hand
 *  anyone a file from inside a page they trust. */
export const SANDBOX = 'allow-scripts';

/** Whether a page's file is a drawing: an HTML file. */
export function isDrawingName(name: string): boolean {
  return /\.html$/i.test(name);
}

/** Where a drawing is served with its page's data: its path in an export,
 *  under /api/dashboards/, each segment escaped. */
export function drawingUrl(f: FileRef): string {
  const segments = [f.page.space, ...(f.page.path ? f.page.path.split('/') : []), `${f.page.slug}.files`, f.name];
  return `/api/dashboards/${segments.map(encodeURIComponent).join('/')}`;
}

/** The figure a drawing is shown in, before its frame is put in: its title,
 *  which shows if it never is. */
export function dashboardFigure(doc: Document, src: string, title: string): HTMLElement {
  const figure = doc.createElement('figure');
  figure.className = 'dashboard';
  figure.dataset.src = src;
  figure.dataset.title = title;
  const frame = doc.createElement('div');
  frame.className = 'dashboard-frame';
  frame.textContent = title || 'Dashboard';
  const caption = doc.createElement('figcaption');
  caption.className = 'dashboard-caption';
  figure.append(frame, caption);
  return figure;
}

/** What keeps a page's numbers current, as GET /documents/{id}/refresher
 *  says it. Only the automation's owner is told its id, kind and last
 *  failure. */
export interface Refresher {
  automation: string;
  refreshed_at: string;
  yours: boolean;
  id?: string;
  url?: string;
  kind?: string;
  enabled?: boolean;
  last_failure?: { at: string; error: string };
}

/** What a page keeps of what people change in its dashboard (adr/0042), as
 *  GET /documents/{id}/state says it. */
export interface PageState {
  state: Record<string, unknown>;
  /** Who had the dashboard open when each key was last changed, and when. */
  changed: Record<string, { by: string; at: string }>;
  bytes: number;
  max_bytes: number;
  /** Whether this person may change it themselves. */
  editable: boolean;
  /** The page's drawings that are not run, by file name, with why: whoever
   *  published one can no longer read the page. */
  held?: Record<string, string>;
  /** For each drawing this person published, by file name: the data pages
   *  the page links to that the drawing was not published to draw. */
  unnamed?: Record<string, UnnamedSource[]>;
  /** What the page's data pages keep, by the names the page gives them, as
   *  one of its drawings is given them: asked for with that drawing's name. */
  sources?: Record<string, { state: Record<string, unknown>; changed: Record<string, { by: string; at: string }>; editable: boolean; version: number }>;
}

/** A link under a page's Data heading that a drawing was not published to
 *  draw, as its publisher is shown it: its name, and the page it leads to
 *  now. One they cannot read has only its name, and cannot be named. */
export interface UnnamedSource {
  name: string;
  id?: string;
  title?: string;
  address?: string;
  /** They had named this name for another page before; `was` is that
   *  page's address, when they can still read it. */
  was_named?: boolean;
  was?: string;
}

/** One change to it: a key set to a value (null takes it out), or a number
 *  added to it. */
export type StateChange = { key: string; value: unknown } | { key: string; add: number };

/** A key as a change left it; no value when it was taken out. */
export interface Kept {
  key: string;
  value?: unknown;
  by: string;
  at: string;
}

export interface Mount {
  theme: 'light' | 'dark';
  /** The page's version: a new one loads its drawing again, with its data. */
  version: number;
  /** Counts the new versions of the data pages it draws from (adr/0042)
   *  heard since the page was opened: one more loads its drawing again. */
  sources?: number;
  refresher: Refresher | null;
  /** Runs the automation now; given only to its owner, for a scheduled one. */
  onRefresh?: () => void;
  refreshing?: boolean;
  /** Why the last Refresh now did not go through. */
  refreshError?: string;
  /** Changes what the page keeps, for the drawing named, as the person
   *  looking (adr/0042). A drawing has no way to the API of its own: it asks
   *  the page, and this is the page asking. Left out, a drawing's requests
   *  are refused. `on` is the data page whose state it asked to change, by
   *  the name this page gives it. */
  change?: (drawing: string, changes: StateChange[], on?: string) => Promise<Kept[]>;
  /** The drawings that are not run, by file name, with why (adr/0042). */
  held?: Record<string, string>;
  /** Publishes the drawing named again as this person's own; given only
   *  to whoever can edit the page. */
  onAdopt?: (drawing: string) => void;
  adopting?: boolean;
  /** The links each of this person's drawings was not published to draw,
   *  by the drawing's file name (adr/0042). */
  unnamed?: Record<string, UnnamedSource[]>;
  /** Names one of them for the drawing; given only to its publisher. */
  onName?: (drawing: string, source: UnnamedSource) => void;
  naming?: boolean;
  /** Says once that something was done, as a toast: "Copied". */
  say?: (message: string) => void;
  /** Asks the person whether a drawing may copy to the clipboard or open
   *  the mail app, when the browser cannot say they just clicked for it. */
  confirm?: (what: HandOff) => Promise<boolean>;
}

/** What a drawing hands off to, outside the page (adr/0042). */
export type HandOff = 'copy' | 'mail' | 'link';

/** How tall each drawing last said it was, so a page drawn again does not
 *  jump while its frame loads. */
const heights = new Map<string, number>();

/** Where in itself each drawing last said it was (its #...), given back when
 *  it is loaded again: after someone typed in the page, or at a new version. */
const ats = new Map<string, string>();

/** Whether this person let a drawing hand off, when the browser could not
 *  say they had just clicked: asked once for each drawing and kind, in this
 *  tab. */
const allowed = new Map<string, Promise<boolean>>();
/** The drawings and kinds this person said no to: final while the tab is
 *  open, whatever they click afterwards. */
const refused = new Set<string>();

/** When this person last clicked or pressed a key in the page itself. A
 *  click inside a drawing's frame never reaches the page as an event, so
 *  this is the page's own controls: the browser counts those as "just
 *  clicked" too, and a drawing must not ride on them. */
let ownActivity = -Infinity;
if (typeof window !== 'undefined') {
  const own = () => { ownActivity = performance.now(); };
  // Down and up: on a touch screen the browser counts the click when the
  // finger lifts, however long it was held.
  window.addEventListener('pointerdown', own, true);
  window.addEventListener('pointerup', own, true);
  window.addEventListener('keydown', own, true);
}
/** Forgets what was allowed, refused and clicked: for tests, which share one
 *  page. */
export function forgetHandOffs() {
  allowed.clear();
  refused.clear();
  ownActivity = -Infinity;
}
/** How long a browser goes on saying "just clicked" after a click. */
const ACTIVATION_MS = 5000;

/** The most a drawing copies at once, and the longest mail link it opens:
 *  beyond that a mail app or the system cuts it, so the text is better
 *  copied. */
export const MAX_COPY_BYTES = 64 << 10;
export const MAX_MAIL_CHARS = 8000;

const FIRST_HEIGHT = 420;
const MIN_HEIGHT = 120;
const MAX_HEIGHT = 20000;

/** Puts each drawing under `root` in its frame, and what refreshes it under
 *  it, and sizes each frame to what it says it draws. Returns how to stop
 *  listening. */
export function mountDashboards(root: HTMLElement, m: Mount): () => void {
  const frames: HTMLIFrameElement[] = [];
  for (const figure of Array.from(root.querySelectorAll<HTMLElement>('figure.dashboard[data-src]'))) {
    const base = figure.dataset.src!;
    // Held, it is loaded again, so the notice takes the place of code that
    // was running in a tab opened before its publisher lost the page.
    const isHeld = Boolean(m.held?.[decodeURIComponent(base.slice(base.lastIndexOf('/') + 1))]);
    const src = `${base}?theme=${m.theme}&v=${m.version}${m.sources ? `&s=${m.sources}` : ''}${isHeld ? '&held=1' : ''}${ats.get(base) ?? ''}`;
    let frame = figure.querySelector<HTMLIFrameElement>(':scope > .dashboard-frame > iframe');
    if (!frame) {
      frame = document.createElement('iframe');
      frame.setAttribute('sandbox', SANDBOX);
      frame.title = figure.dataset.title || 'Dashboard';
      frame.referrerPolicy = 'no-referrer';
      // As tall as what it draws, so never scrolled (see the drawing's
      // script in internal/dashboard).
      frame.setAttribute('scrolling', 'no');
      frame.style.height = `${heights.get(base) ?? FIRST_HEIGHT}px`;
      figure.querySelector(':scope > .dashboard-frame')?.replaceChildren(frame);
    }
    // Its address, kept for when it is loaded again after someone typed.
    frame.dataset.src = src;
    if (!held(frame) && frame.getAttribute('src') !== src) frame.setAttribute('src', src);
    frames.push(frame);
    caption(figure, m);
  }
  if (frames.length === 0) return () => {};

  const onMessage = (e: MessageEvent) => {
    const frame = frames.find((f) => f.contentWindow === e.source);
    if (!frame || typeof e.data !== 'object' || e.data === null) return;
    if (e.data.codna === 'dashboard-open') {
      void open(frame, e.data.href, m);
      return;
    }
    if (e.data.codna === 'dashboard-copy') {
      void copy(frame, e.data as Record<string, unknown>, m);
      return;
    }
    if (e.data.codna === 'dashboard-at') {
      at(frame, e.data.hash);
      return;
    }
    if (e.data.codna === 'dashboard-remember' || e.data.codna === 'dashboard-add') {
      void carry(frame, e.data as Record<string, unknown>, m);
      return;
    }
    if (e.data.codna !== 'dashboard-height' || held(frame)) return;
    const said = Number(e.data.height);
    if (!Number.isFinite(said)) return;
    const height = Math.min(MAX_HEIGHT, Math.max(MIN_HEIGHT, Math.ceil(said)));
    frame.style.height = `${height}px`;
    const base = frame.closest<HTMLElement>('figure.dashboard')?.dataset.src;
    if (base) heights.set(base, height);
  };
  window.addEventListener('message', onMessage);

  // While someone types in a field of the page, its drawings are unloaded:
  // a drawing can take the focus whenever it likes (Chromium and Firefox let
  // a frame's script focus its own field, and WebKit lets even a hidden one),
  // and what they type would go to it. Unloaded, there is no script to take
  // it. Its place is kept, so nothing on the page moves, and it is loaded
  // again once they are done.
  const guard = () => {
    const typing = isField(document.activeElement);
    for (const frame of frames) {
      const box = frame.parentElement;
      if (!box) continue;
      if (typing && !held(frame)) {
        box.style.minHeight = `${frame.offsetHeight}px`;
        box.dataset.hidden = '';
        frame.style.display = 'none';
        frame.setAttribute('src', 'about:blank');
      } else if (!typing && held(frame)) {
        frame.setAttribute('src', frame.dataset.src ?? 'about:blank');
        frame.style.display = '';
        box.style.minHeight = '';
        delete box.dataset.hidden;
      }
    }
  };
  const later = () => setTimeout(guard);
  document.addEventListener('focusin', guard, true);
  document.addEventListener('focusout', later, true);
  guard();
  return () => {
    window.removeEventListener('message', onMessage);
    document.removeEventListener('focusin', guard, true);
    document.removeEventListener('focusout', later, true);
  };
}

/** The name of the drawing a frame shows (dashboard.html), from its address. */
export function drawingName(frame: HTMLIFrameElement): string {
  const src = (frame.dataset.src ?? '').split('?')[0];
  try {
    return decodeURIComponent(src.slice(src.lastIndexOf('/') + 1));
  } catch {
    return '';
  }
}

/** What a drawing calls one of its requests, to be answered by: short text
 *  that names the load it was made in, so an answer that arrives after the
 *  drawing was loaded again settles nothing there. Null for anything else. */
function askId(ask: unknown): string | number | null {
  if (typeof ask === 'string' && ask.length > 0 && ask.length <= 64) return ask;
  if (typeof ask === 'number' && Number.isFinite(ask)) return ask;
  return null;
}

/** How many requests of each drawing are on their way to the API. A drawing
 *  that asks without end is refused past a few, here, before each becomes a
 *  request made as the person looking. */
const carrying = new WeakMap<HTMLIFrameElement, number>();
const MAX_CARRYING = 8;

/** Carries one request of a drawing to change what its page keeps, and
 *  answers it. The page decides which page and which drawing: the message
 *  says only a key and a value, so a drawing cannot reach anything but the
 *  page it is on. Whether the change is allowed is the API's to say. */
async function carry(frame: HTMLIFrameElement, said: Record<string, unknown>, m: Mount) {
  const ask = askId(said.ask);
  if (ask === null) return;
  const answer = (body: Record<string, unknown>) => {
    // Unloaded since it asked: nothing is there to hear the answer.
    if (!held(frame)) frame.contentWindow?.postMessage({ codna: 'dashboard-answer', ask, ...body }, '*');
  };
  const key = said.key;
  if (typeof key !== 'string') return answer({ error: 'A key must be text.' });
  let change: StateChange;
  if (said.codna === 'dashboard-add') {
    if (typeof said.by !== 'number' || !Number.isFinite(said.by)) return answer({ error: 'What is added must be a number.' });
    change = { key, add: said.by };
  } else {
    change = { key, value: said.value ?? null };
  }
  // A data page of this page, by the name the page gives it: the API
  // looks the name up in the page, so a drawing reaches no other.
  const on = typeof said.on === 'string' ? said.on : undefined;
  if (!m.change) return answer({ error: 'This page cannot keep changes here.' });
  const busy = carrying.get(frame) ?? 0;
  if (busy >= MAX_CARRYING) return answer({ error: 'Too many changes at once: wait for the last ones to be kept.' });
  carrying.set(frame, busy + 1);
  try {
    const kept = await m.change(drawingName(frame), [change], on);
    answer({ kept, value: kept[0]?.value ?? null, ...(on === undefined ? {} : { on }) });
  } catch (err) {
    answer({ error: err instanceof Error ? err.message : String(err) });
  } finally {
    carrying.set(frame, Math.max(0, (carrying.get(frame) ?? 1) - 1));
  }
}

/** Tells every drawing under `root` what its page keeps now: a change made
 *  in another tab, or by someone else (adr/0042). With `sourcesFor`, what
 *  its data pages keep too, asked for each drawing by its name: a data page
 *  is given to a drawing or not by who published that drawing. */
export async function tellDashboards(
  root: HTMLElement,
  state: Pick<PageState, 'state' | 'changed' | 'held'>,
  sourcesFor?: (drawing: string) => Promise<PageState>,
) {
  for (const frame of Array.from(root.querySelectorAll<HTMLIFrameElement>('figure.dashboard > .dashboard-frame > iframe'))) {
    if (held(frame)) continue;
    // A drawing that is not run is told nothing: until it is loaded again
    // as the notice, the frame may still hold the code that was.
    if (state.held?.[drawingName(frame)]) continue;
    frame.contentWindow?.postMessage({ codna: 'dashboard-state', state: state.state, changed: state.changed }, '*');
    if (!sourcesFor) continue;
    try {
      const got = await sourcesFor(drawingName(frame));
      if (held(frame)) continue;
      for (const [on, kept] of Object.entries(got.sources ?? {})) {
        frame.contentWindow?.postMessage({ codna: 'dashboard-state', on, state: kept.state, changed: kept.changed }, '*');
      }
    } catch {
      // Still what it was given: the next change says so again.
    }
  }
}

/** Whether a drawing is unloaded while someone types. */
function held(frame: HTMLIFrameElement): boolean {
  return frame.parentElement?.hasAttribute('data-hidden') ?? false;
}

/** Whether an element takes typing: a field, or text being edited. */
function isField(el: Element | null): boolean {
  if (!el || el.tagName === 'IFRAME') return false;
  return el.matches('input, textarea, select') || (el as HTMLElement).isContentEditable;
}

/** Opens a link a drawing was clicked on, or asked to open: a web address in
 *  a tab of its own that neither the drawing nor the page holds, or a mail
 *  link in the mail app (adr/0042). Nothing else: a link of another kind
 *  would start a program on this computer with text a drawing wrote. */
async function open(frame: HTMLIFrameElement, href: unknown, m: Mount) {
  if (typeof href !== 'string') return;
  let url: URL;
  try {
    url = new URL(href);
  } catch {
    return;
  }
  if (url.protocol === 'https:' || url.protocol === 'http:') {
    // Only on the person's own click, or with their yes: a drawing that
    // could open a site by itself could put one in front of them that looks
    // like a sign-in, whenever the page was looked at.
    if (!(await mayHandOff(frame, 'link', m))) return;
    window.open(url.href, '_blank', 'noopener,noreferrer');
    return;
  }
  if (url.protocol !== 'mailto:') return;
  const mail = mailLink(href);
  if (!mail) {
    // Said only on a click, or a drawing could fill the page with it.
    if (justClicked()) m.say?.('That message is too long to open in a mail app: copy it instead.');
    return;
  }
  if (!(await mayHandOff(frame, 'mail', m))) return;
  follow(mail);
}

/** Follows a mail link as a click on one does: the mail app opens, and the
 *  page stays. Replaced in tests, where there is no mail app to see. */
let follow = (mail: string) => {
  const a = document.createElement('a');
  a.href = mail;
  a.click();
};
export function setMailFollower(fn: (mail: string) => void): () => void {
  const was = follow;
  follow = fn;
  return () => { follow = was; };
}

/** A mail link as the page will open it: who it is to, and of its fields
 *  only the subject, the body, cc and bcc. Null for what is not one, or is
 *  too long. Anything else a mail link can carry is dropped. */
export function mailLink(href: string): string | null {
  let url: URL;
  try {
    url = new URL(href);
  } catch {
    return null;
  }
  if (url.protocol !== 'mailto:') return null;
  const fields: string[] = [];
  const seen = new Set<string>();
  // A + in a mail link is a plus, not a space.
  for (const [name, value] of new URLSearchParams(url.search.replace(/\+/g, '%2B'))) {
    const field = name.toLowerCase();
    if (!['to', 'subject', 'body', 'cc', 'bcc'].includes(field) || seen.has(field)) continue;
    seen.add(field);
    fields.push(`${field}=${encodeURIComponent(value)}`);
  }
  const out = `mailto:${url.pathname}${fields.length ? `?${fields.join('&')}` : ''}`;
  return out.length > MAX_MAIL_CHARS ? null : out;
}

/** Puts a drawing's text on the clipboard, and answers it (adr/0042). A
 *  drawing never reads the clipboard. */
async function copy(frame: HTMLIFrameElement, said: Record<string, unknown>, m: Mount) {
  const ask = askId(said.ask);
  if (ask === null) return;
  const answer = (body: Record<string, unknown>) => {
    if (!held(frame)) frame.contentWindow?.postMessage({ codna: 'dashboard-answer', ask, ...body }, '*');
  };
  const text = said.text;
  if (typeof text !== 'string') return answer({ error: 'What is copied must be text.' });
  if (new Blob([text]).size > MAX_COPY_BYTES) return answer({ error: `At most ${MAX_COPY_BYTES >> 10} KB is copied at once.` });
  if (!(await mayHandOff(frame, 'copy', m))) return answer({ error: 'Copying was not allowed.' });
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    return answer({ error: 'The browser did not allow the copy.' });
  }
  m.say?.('Copied from the dashboard');
  answer({ value: true });
}

/** Whether a drawing may hand off now: the person has just clicked or
 *  pressed a key, as the browser says it, or they said it may. A drawing
 *  that could do it by itself could fill the clipboard, or open mail
 *  windows, whenever it was looked at.
 *
 *  A click inside the drawing counts for the page around it in Chromium and
 *  WebKit (tried 2026-11-11: active on the click, not before it, not seven
 *  seconds after). Where the browser does not say so, the person is asked,
 *  once for each drawing and kind. */
async function mayHandOff(frame: HTMLIFrameElement, what: HandOff, m: Mount): Promise<boolean> {
  const key = `${frame.closest<HTMLElement>('figure.dashboard')?.dataset.src ?? ''} ${what}`;
  // A no is final. Pressing Cancel is itself a click, and must not be the
  // click that lets the next request through.
  if (refused.has(key)) return false;
  if (justClicked()) return true;
  // Asked once: a second request while the first is being answered waits
  // for the same answer.
  let answer = allowed.get(key);
  if (!answer) {
    if (!m.confirm) return false;
    answer = m.confirm(what).catch(() => false).then((ok) => {
      if (!ok) refused.add(key);
      return ok;
    });
    allowed.set(key, answer);
  }
  return answer;
}

/** Whether the browser says this person clicked or pressed a key a moment
 *  ago, in the page or in a frame of it. */
function justClicked(): boolean {
  const activation = (navigator as Navigator & { userActivation?: { isActive: boolean } }).userActivation;
  if (activation?.isActive !== true) return false;
  // The click was in the page's own controls, not in a drawing: the person
  // is asked instead.
  return performance.now() - ownActivity > ACTIVATION_MS;
}

/** Keeps where a drawing says it is, so it is put back there when it is
 *  loaded again. */
function at(frame: HTMLIFrameElement, hash: unknown) {
  const base = frame.closest<HTMLElement>('figure.dashboard')?.dataset.src;
  if (!base) return;
  const to = typeof hash === 'string' && /^#\S{1,512}$/.test(hash) ? hash : '';
  if (to) ats.set(base, to);
  else ats.delete(base);
  frame.dataset.src = (frame.dataset.src ?? '').split('#')[0] + to;
}

/** The line under a drawing: when its numbers were refreshed and by what,
 *  Refresh now for the automation's owner, and its last failure. */
function caption(figure: HTMLElement, m: Mount) {
  const line = figure.querySelector<HTMLElement>(':scope > .dashboard-caption');
  if (!line) return;
  const parts: Node[] = [];
  const r = m.refresher;
  if (r) {
    const when = document.createElement('span');
    when.className = 'dashboard-when';
    const time = document.createElement('time');
    time.dateTime = r.refreshed_at;
    time.title = new Date(r.refreshed_at).toLocaleString();
    time.textContent = relativeTime(r.refreshed_at);
    when.append('Refreshed ', time, ' by ');
    if (r.yours && r.url) {
      const link = document.createElement('a');
      link.href = r.url;
      link.textContent = `the automation “${r.automation}”`;
      when.append(link);
    } else {
      when.append(`the automation “${r.automation}”`);
    }
    parts.push(when);
    if (m.onRefresh) {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'btn btn-ghost btn-sm dashboard-refresh';
      button.textContent = m.refreshing ? 'Refreshing…' : 'Refresh now';
      button.disabled = Boolean(m.refreshing);
      button.addEventListener('click', () => m.onRefresh?.());
      parts.push(button);
    }
  }
  // A drawing nobody answers for is not run: said under it, with the way
  // out for whoever can edit the page.
  const frame = figure.querySelector<HTMLIFrameElement>(':scope > .dashboard-frame > iframe');
  const why = frame ? m.held?.[drawingName(frame)] : undefined;
  if (why) {
    const note = document.createElement('p');
    note.className = 'dashboard-held';
    note.setAttribute('role', 'status');
    note.textContent = m.onAdopt
      ? 'Not drawn: whoever published this drawing can no longer read this page. Publishing it as yours runs it again, as your code, on this page and the data pages it names.'
      : 'Not drawn: whoever published this drawing can no longer read this page. Someone who can edit the page can publish it as their own.';
    parts.push(note);
    if (m.onAdopt) {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'btn btn-sm dashboard-adopt';
      button.textContent = m.adopting ? 'Publishing…' : 'Publish it as mine';
      button.disabled = Boolean(m.adopting);
      const name = frame ? drawingName(frame) : '';
      button.addEventListener('click', () => m.onAdopt?.(name));
      parts.push(button);
    }
  }
  // What the page links to under Data that this drawing was not published
  // to draw, said to its publisher with where each link leads: a link is
  // anyone's to write, and naming it is theirs. The address is shown, not
  // only the title, since a title is whatever its page was called.
  for (const source of (frame && m.onName ? m.unnamed?.[drawingName(frame)] : undefined) ?? []) {
    const note = document.createElement('p');
    note.className = 'dashboard-unnamed';
    const name = document.createElement('code');
    name.textContent = source.name;
    if (!source.id) {
      note.append('The page links to ', name, ', which is not there or which you cannot read. This drawing is not given it.');
      parts.push(note);
      continue;
    }
    // The address first, as the thing to go by: a title is whatever the
    // page's owner called it.
    const where = document.createElement('code');
    where.textContent = source.address ?? '';
    if (source.was_named) {
      // A name they chose, now pointed somewhere else: the thing to notice.
      note.append('You named ', name, ' for ');
      if (source.was) {
        const before = document.createElement('code');
        before.textContent = source.was;
        note.append(before);
      } else {
        note.append('another page');
      }
      note.append('. The link now leads to a different page: ', where, `, titled “${source.title ?? ''}”. `);
    } else {
      note.append('This drawing was not published to draw ', name, '. The link leads to ', where, `, titled “${source.title ?? ''}”. `);
    }
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'btn btn-sm dashboard-name';
    button.textContent = m.naming ? 'Naming…' : 'Draw it';
    button.disabled = Boolean(m.naming);
    button.setAttribute('aria-label', `Draw ${source.name}`);
    const drawing = frame ? drawingName(frame) : '';
    button.addEventListener('click', () => m.onName?.(drawing, source));
    note.append(button);
    parts.push(note);
  }
  const failure = m.refreshError
    ? `Refresh now did not go through: ${m.refreshError}`
    : r?.last_failure
      ? `The last refresh, ${relativeTime(r.last_failure.at)}, failed${r.last_failure.error ? `: ${r.last_failure.error}` : '.'}`
      : '';
  if (failure) {
    const note = document.createElement('p');
    note.className = 'dashboard-failed';
    note.setAttribute('role', 'status');
    note.textContent = failure;
    parts.push(note);
  }
  line.replaceChildren(...parts);
}
