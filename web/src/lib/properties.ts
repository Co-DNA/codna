import { renderMarkdown } from './markdown';

/* A page's frontmatter, shown above its text as the page's properties
 * (docs/adr/0049): while it is read, and in the editor until the cursor goes
 * into the block, so opening the editor moves nothing. Page info lists every
 * key as it is kept. */

/** What an import writes beside an imported note's own keys, saying where it
 *  came from (internal/importer, and ingest's ingested_at). */
const IMPORT_KEYS = new Set(['imported_from', 'source_id', 'original_filename', 'archive', 'import_id', 'ingested_at']);

/** The properties a page shows, in the frontmatter's order, with empty
 *  values left out. A raw page shows only an imported note's own keys: the
 *  rest of raw's frontmatter is what CoDNA wrote down about a file or a
 *  recording it took in, which Page info lists and a recording's panel
 *  draws. */
export function shownProperties(front: Record<string, unknown> | undefined, space: string): [string, unknown][] {
  if (!front) return [];
  let entries = Object.entries(front);
  if (space === 'raw') {
    if (!('imported_from' in front)) return [];
    entries = entries.filter(([key]) => !IMPORT_KEYS.has(key));
  }
  return entries.filter(([, value]) => !isEmpty(value));
}

function isEmpty(value: unknown): boolean {
  if (value === null || value === undefined) return true;
  if (typeof value === 'string') return value.trim() === '';
  if (Array.isArray(value)) return value.every(isEmpty);
  if (typeof value === 'object') return Object.keys(value).length === 0;
  return false;
}

/** A value as the page shows it: html when it has markup to draw, else text. */
export type ShownValue = { html: string } | { text: string };

/** What a value is, which says how it is drawn and which icon its key has. */
export type PropertyKind = 'text' | 'link' | 'url' | 'email' | 'date' | 'number' | 'check' | 'list' | 'object';

export interface PropertyRow {
  /** The key as written in the block. */
  key: string;
  /** The key as a label: job_title is "Job title". */
  label: string;
  kind: PropertyKind;
  /** Every kind but a list, drawn as one line. */
  value: ShownValue;
  /** A list's items, each drawn as one line. */
  items?: ShownValue[];
  /** A check's state. */
  checked?: boolean;
  /** A date as written, beside the date the reader's way. */
  written?: string;
}

/** The rows a page shows for its frontmatter. */
export function propertyRows(front: Record<string, unknown> | undefined, space: string, address: string): PropertyRow[] {
  return shownProperties(front, space).map(([key, value]) => row(key, value, address));
}

function row(key: string, value: unknown, address: string): PropertyRow {
  const label = labelOf(key);
  if (typeof value === 'boolean') return { key, label, kind: 'check', checked: value, value: { text: value ? 'Yes' : 'No' } };
  if (typeof value === 'number') return { key, label, kind: 'number', value: { text: String(value) } };
  if (typeof value === 'string') {
    const date = dateOf(value);
    if (date) return { key, label, kind: 'date', value: { text: date }, written: value.trim() };
    const kind = stringKind(value);
    const shown = drawn(value, kind, address);
    if (kind !== 'text') return { key, label, kind, value: shown };
    return { key, label, kind: 'html' in shown && shown.html.includes('<a ') ? 'link' : 'text', value: shown };
  }
  if (Array.isArray(value) && value.every(isScalar)) {
    const items = value.filter((v) => !isEmpty(v)).map((v) => showValue(v, address));
    // A list of pages, as a relation is: links one after another.
    if (items.every((item) => 'html' in item && item.html.startsWith('<a '))) {
      return { key, label, kind: 'link', value: { html: items.map((item) => (item as { html: string }).html).join(', ') } };
    }
    return { key, label, kind: 'list', items, value: showValue(value, address) };
  }
  return { key, label, kind: 'object', value: { text: JSON.stringify(value) } };
}

/** One value as a page shows it. A string is read as one line of markdown,
 *  as the page's text is, so a link goes to its page and an address or email
 *  becomes a link; a list is its items one after another; true and false are
 *  Yes and No; anything else is written out. Page info draws values so. */
export function showValue(value: unknown, address: string): ShownValue {
  if (Array.isArray(value) && value.every(isScalar)) {
    const items = value.filter((v) => !isEmpty(v)).map((v) => showValue(v, address));
    if (items.every((item) => 'text' in item)) return { text: items.map((item) => (item as { text: string }).text).join(', ') };
    return { html: items.map((item) => ('html' in item ? item.html : escapeHtml(item.text))).join(', ') };
  }
  if (typeof value === 'string') return drawn(value, stringKind(value), address);
  if (typeof value === 'boolean') return { text: value ? 'Yes' : 'No' };
  if (typeof value === 'number') return { text: String(value) };
  return { text: JSON.stringify(value) };
}

function isScalar(value: unknown): boolean {
  return value === null || ['string', 'number', 'boolean'].includes(typeof value);
}

// The domain is labels with no dot in them, joined by dots: a pattern that
// let a dot be in a label or between them would try every way of splitting a
// long value, and a page's frontmatter could hold one that froze the tab.
const EMAIL = /^[^\s@<>()[\]]+@[^\s@<>()[\].]+(?:\.[^\s@<>()[\].]+)+$/;
/** An address is at most 254 characters (RFC 5321); a longer value is text. */
const MAX_EMAIL = 254;
const URL_ALONE = /^https?:\/\/[^\s<>]+$/i;

/** An email or a web address standing alone; anything else is text, which
 *  may have links in it. */
function stringKind(value: string): 'email' | 'url' | 'text' {
  const text = value.trim();
  if (text.length <= MAX_EMAIL && EMAIL.test(text)) return 'email';
  if (URL_ALONE.test(text)) return 'url';
  return 'text';
}

/** A string drawn as its kind is: an email and a web address as links (the
 *  address without its https://), anything else as a line of markdown. */
function drawn(value: string, kind: 'email' | 'url' | 'text', address: string): ShownValue {
  const text = value.trim();
  if (kind === 'email') return { html: `<a href="mailto:${escapeHtml(text)}">${escapeHtml(text)}</a>` };
  if (kind === 'url') {
    const shown = text.replace(/^https?:\/\//i, '').replace(/\/$/, '');
    return { html: `<a href="${escapeHtml(text)}" target="_blank" rel="noopener noreferrer">${escapeHtml(shown)}</a>` };
  }
  return inline(value, address);
}

/** A string drawn as one paragraph of markdown, or as text when it has no
 *  markup, or when it would be more than a paragraph (a value of "# 1" is not
 *  a heading here). */
function inline(text: string, address: string): ShownValue {
  const host = document.createElement('template');
  host.innerHTML = renderMarkdown(text, address).html;
  let nodes = Array.from(host.content.childNodes).filter((n) => n.nodeType !== Node.TEXT_NODE || n.textContent?.trim());
  if (nodes.length === 1 && nodes[0].nodeName === 'P') nodes = Array.from(nodes[0].childNodes);
  const elements = nodes.filter((n): n is Element => n.nodeType === Node.ELEMENT_NODE);
  if (elements.length === 0 || elements.some((el) => !INLINE.has(el.nodeName))) return { text };
  const out = document.createElement('template');
  out.content.append(...nodes);
  return { html: out.innerHTML.trim() };
}

/** What may stand in a line: anything else (a heading, a list, a figure) is
 *  more than a value is. */
const INLINE = new Set(['A', 'CODE', 'EM', 'STRONG', 'DEL', 'S', 'SPAN', 'BR', 'MARK', 'SUB', 'SUP', 'KBD']);

const SHOUTED = new Set(['id', 'url', 'uri', 'api', 'ip', 'json', 'html', 'pdf', 'csv', 'sla', 'ceo', 'cto', 'cfo', 'faq']);

/** A key as a label: its words apart and the first capitalised, so
 *  job_title, job-title and jobTitle are all "Job title". A key with spaces
 *  in it is a label already, and is shown as written; so is a word cased on
 *  purpose (CoDNA, ID). */
export function labelOf(key: string): string {
  if (/\s/.test(key.trim())) return key.trim();
  // camelCase is split only in a key with no other separator: CoDNA_access
  // keeps its CoDNA.
  const words = (/[_.-]/.test(key) ? key : key.replace(/([a-z0-9])([A-Z])/g, '$1 $2'))
    .split(/[\s_.-]+/)
    .filter(Boolean)
    .map((w, i) => {
      if (SHOUTED.has(w.toLowerCase())) return w.toUpperCase();
      if (i > 0 && /^[A-Z][a-z]+$/.test(w)) return w.toLowerCase();
      return i === 0 ? w.charAt(0).toUpperCase() + w.slice(1) : w;
    });
  return words.length ? words.join(' ') : key;
}

const DAY = /^(\d{4})-(\d{2})-(\d{2})$/;
const MOMENT = /^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2})?$/;

/** A date or a moment written as ISO 8601, the reader's way: "17 Nov 2026",
 *  and its time when it has one. Null for anything else. */
export function dateOf(value: string, locale?: string): string | null {
  const text = value.trim();
  const day = DAY.exec(text);
  if (day) {
    const d = new Date(Number(day[1]), Number(day[2]) - 1, Number(day[3]));
    if (d.getMonth() !== Number(day[2]) - 1) return null;
    return d.toLocaleDateString(locale, { day: 'numeric', month: 'short', year: 'numeric' });
  }
  if (MOMENT.test(text)) {
    const d = new Date(text.replace(' ', 'T'));
    if (Number.isNaN(d.getTime())) return null;
    return d.toLocaleString(locale, { day: 'numeric', month: 'short', year: 'numeric', hour: 'numeric', minute: '2-digit' });
  }
  return null;
}

function escapeHtml(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}
