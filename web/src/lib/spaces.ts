import { parseAddress, SPACES } from './address';
import type { Space } from './types';

/** The three spaces, said one way everywhere.
 *
 * The names are the ones agents and addresses use (wiki:, raw:, output:), so a
 * person and their agent share one vocabulary; what changes from page to page
 * is only how much of the description there is room for. Before this lived in
 * one place, the sidebar, the home page, browse, the new-document form and
 * the upload page each described the spaces in their own words. */
export interface SpaceInfo {
  label: string;
  /** A few words, for a sidebar row or a select option. */
  hint: string;
  /** A sentence or two, for the top of a page. */
  description: string;
}

/** The order people read them in: what we know first. */
export const SPACE_ORDER: readonly Space[] = ['wiki', 'raw', 'output'];

export const SPACE_INFO: Record<Space, SpaceInfo> = {
  wiki: {
    label: 'Wiki',
    hint: 'What we know',
    description: 'Curated pages that answer questions. Write here, and link to the sources in Raw.',
  },
  raw: {
    label: 'Raw',
    hint: 'Source material',
    description: 'Files and text exactly as they arrived. Never edited: read it and cite it.',
  },
  output: {
    label: 'Output',
    hint: 'Made for a task',
    description: 'Reports and drafts made for one job, usually by an agent. Safe to delete.',
  },
};

export const spaceLabel = (space: string): string =>
  (SPACES as readonly string[]).includes(space) ? SPACE_INFO[space as Space].label : space;

/* --- Folder names, as people read them ------------------------------------
 *
 * A folder is named by the slug in its path, "customer-success", because
 * that is what an address says and what an agent types. People read it as
 * words: "Customer success". Only what is shown changes; links, addresses and
 * the folder fields of New and Move keep the path as it is. */

// Abbreviations a folder is likely to be named for, said in capitals.
const ABBREVIATIONS = new Set([
  'adr', 'ai', 'api', 'cli', 'crm', 'csv', 'e2e', 'erp', 'faq', 'hr', 'json', 'kpi', 'mcp', 'ml',
  'okr', 'pdf', 'qa', 'rfc', 'sdk', 'seo', 'sla', 'sql', 'sso', 'ui', 'url', 'ux',
]);
// Scripts that have capitals. Georgian, among others, is left as written:
// upper-casing it gives Mtavruli, which is not how a name starts.
const CASED = /^[\p{Script=Latin}\p{Script=Cyrillic}\p{Script=Greek}]/u;

/** A word's first letter, as a capital where its script has capitals:
 *  initials for an avatar. Georgian keeps its letter as written. */
export function initialOf(word: string): string {
  const first = Array.from(word)[0] ?? '';
  return CASED.test(first) ? first.toUpperCase() : first;
}
const MONTHS = [
  'January', 'February', 'March', 'April', 'May', 'June',
  'July', 'August', 'September', 'October', 'November', 'December',
];

/** One path segment as words: "customer-success" is "Customer success",
 *  "api-docs" "API docs", "2026-q4" "2026 Q4". */
export function folderWords(segment: string): string {
  const words = segment
    .split('-')
    .filter(Boolean)
    .map((w) => (ABBREVIATIONS.has(w) || /^q[1-4]$/.test(w) ? w.toUpperCase() : w));
  const text = words.join(' ');
  return CASED.test(text) ? text[0].toUpperCase() + text.slice(1) : text;
}

/** Raw files are filed by when they arrived, raw:2026/10/...: the year, then
 *  the month as a number. */
const rawMonth = (space: string, segments: string[]) =>
  space === 'raw' && segments.length >= 2 && /^\d{4}$/.test(segments[0]) && /^(0[1-9]|1[0-2])$/.test(segments[1]);

/** The name of the folder at `path`, its last segment, as words; in Raw, a
 *  month folder is the month's name. */
export function folderName(space: string, path: string): string {
  const segments = path.split('/').filter(Boolean);
  if (segments.length === 0) return '';
  if (segments.length === 2 && rawMonth(space, segments)) return MONTHS[Number(segments[1]) - 1];
  return folderWords(segments[segments.length - 1]);
}

/** A whole path as words, on one line: "Engineering › Onboarding". In Raw,
 *  "October 2026" for 2026/10. */
export function placeName(space: string, path: string): string {
  const segments = path.split('/').filter(Boolean);
  if (rawMonth(space, segments)) {
    return [`${MONTHS[Number(segments[1]) - 1]} ${segments[0]}`, ...segments.slice(2).map(folderWords)].join(' › ');
  }
  return segments.map((_, i) => folderName(space, segments.slice(0, i + 1).join('/'))).join(' › ');
}

/** The folders a document sits in, as a person reads them ("Engineering ›
 *  Onboarding"), for a row that already shows the space as a badge. Empty
 *  for a document at the top of its space. */
export function placeOf(address: string): string {
  const a = parseAddress(address);
  return a ? placeName(a.space, a.path) : '';
}

/** The folders a document sits in below `base`, a folder it is inside: for
 *  wiki:engineering/runbooks/incidents/sev1 within "engineering", "Runbooks ›
 *  Incidents". Empty for a document directly in `base`; the whole place for
 *  one outside it. */
export function placeWithin(address: string, base: string): string {
  const a = parseAddress(address);
  if (!a) return '';
  const folders = a.path.split('/').filter(Boolean);
  const above = base.split('/').filter(Boolean);
  if (above.length === 0 || !above.every((name, i) => folders[i] === name)) return placeName(a.space, a.path);
  return folders
    .slice(above.length)
    .map((_, j) => folderName(a.space, folders.slice(0, above.length + j + 1).join('/')))
    .join(' › ');
}

/** Where a document lives, as a person reads it: "Wiki › Engineering ›
 *  Onboarding" for wiki:engineering/onboarding/laptop. The document's own
 *  name is left off; it is shown beside this, as its title. */
export function crumbsOf(address: string): string {
  const a = parseAddress(address);
  if (!a) return address;
  const folders = a.path.split('/').filter(Boolean);
  return [SPACE_INFO[a.space].label, ...folders.map((_, i) => folderName(a.space, folders.slice(0, i + 1).join('/')))].join(' › ');
}
