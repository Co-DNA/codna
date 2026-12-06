/** Mirrors internal/domain/address.go for the browser.
 *
 * Kept deliberately small and in step with the Go side: link resolution has to
 * agree, or a link the server recorded as resolved would render as broken here. */

export const SPACES = ['raw', 'wiki', 'output'] as const;
export type Space = (typeof SPACES)[number];

export interface Address {
  space: Space;
  path: string;
  slug: string;
}

export function formatAddress(a: Address): string {
  return a.path ? `${a.space}:${a.path}/${a.slug}` : `${a.space}:${a.slug}`;
}

export function parseAddress(raw: string): Address | null {
  const i = raw.indexOf(':');
  if (i < 0) return null;
  const space = raw.slice(0, i);
  if (!SPACES.includes(space as Space)) return null;

  const segments = raw.slice(i + 1).split('/').filter(Boolean);
  const slug = segments.pop();
  if (!slug) return null;
  return { space: space as Space, path: segments.join('/'), slug };
}

/** The folder a document lives in, which relative links resolve against. */
function dirOf(a: Address): string {
  return a.path ? `${a.space}/${a.path}` : a.space;
}

/** Resolves a markdown href written inside `source` to an address, or null if
 * it does not name a document in CoDNA. */
export function resolveHref(source: Address, href: string): Address | null {
  let h = href.trim();
  if (!h) return null;

  // Fragments and queries are for the reader, not for selecting a document.
  const cut = h.search(/[#?]/);
  if (cut === 0) return null;
  if (cut > 0) h = h.slice(0, cut);

  if (h.startsWith('//') || /^[a-z][a-z0-9+.-]*:/i.test(h)) return null;
  if (!h.toLowerCase().endsWith('.md')) return null;

  const base = h.startsWith('/') ? '' : dirOf(source);
  const parts: string[] = [];
  for (const segment of `${base}/${h.replace(/^\//, '')}`.split('/')) {
    if (!segment || segment === '.') continue;
    if (segment === '..') {
      if (parts.length === 0) return null; // escapes the root
      parts.pop();
      continue;
    }
    parts.push(segment);
  }

  if (parts.length < 2) return null;
  const space = parts[0];
  if (!SPACES.includes(space as Space)) return null;

  const slug = parts[parts.length - 1].replace(/\.md$/i, '');
  return { space: space as Space, path: parts.slice(1, -1).join('/'), slug };
}

/** The in-app route for a document address. */
export function docHref(address: string): string {
  return `/d/${address}`;
}

/** The in-app route for a folder: its own page, or a space's when the path
 *  is empty. */
export function folderHref(space: Space, path = ''): string {
  return path ? `/browse?space=${space}&path=${encodeURIComponent(path)}` : `/browse?space=${space}`;
}

/** A folder's introduction: a page called index or readme directly in it,
 *  the way a repository's README introduces its directory. */
export function isFolderIntro(doc: { slug: string }): boolean {
  return doc.slug === 'index' || doc.slug === 'readme';
}

/** Mirrors domain.Slugify closely enough to preview an address before saving.
 *
 * Non-Latin scripts survive, which matters for a project named ცოდნა: an
 * ASCII-only slugifier would reduce that to nothing. */
export function slugify(input: string): string {
  return input
    .normalize('NFKC')
    .toLowerCase()
    .replace(/['\u2019"`]/g, '')
    .replace(/[^\p{Letter}\p{Number}]+/gu, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 120)
    .replace(/-+$/g, '');
}

/** The href `source` should contain to point at `target`. Mirrors
 *  domain.RelativeHref in internal/domain/address.go, so a link written in
 *  the browser is the link the server would have written: relative, so the
 *  exported file tree still works, and "./" for a neighbour. */
export function relativeHref(source: Address, target: Address): string {
  const from = dirOf(source).split('/').filter(Boolean);
  const to = dirOf(target).split('/').filter(Boolean);
  let common = 0;
  while (common < from.length && common < to.length && from[common] === to[common]) common++;
  const segments = [...from.slice(common).map(() => '..'), ...to.slice(common), `${target.slug}.md`];
  const href = segments.join('/');
  return href.startsWith('.') ? href : `./${href}`;
}

/** Mirrors domain.NormalizePath: each segment slugified, empty ones and ".."
 *  dropped, twelve deep at most. */
export function normalizePath(input: string): string {
  return input
    .split('/')
    .filter((s) => s.trim() && s.trim() !== '..')
    .map(slugify)
    .filter(Boolean)
    .slice(0, 12)
    .join('/');
}

/** Rewrites the relative links in a body written as if it lived at `from` so
 *  they reach the same documents from `to`. Used while a new document's place
 *  is still being chosen: links inserted before a folder change would
 *  otherwise point at the wrong place, since nothing rewrites a document's
 *  own links when it moves. Root-relative and external links, and links that
 *  name no document, are left as they are. */
export function rebaseLinks(body: string, from: Address, to: Address): string {
  if (dirOf(from) === dirOf(to)) return body;
  return body.replace(/\]\(([^)\s]+)(\s+"[^"]*")?\)/g, (whole, href: string, title = '') => {
    if (href.startsWith('/')) return whole;
    const target = resolveHref(from, href);
    if (!target) return whole;
    const fragment = href.match(/[#?].*$/)?.[0] ?? '';
    return `](${relativeHref(to, target)}${fragment}${title})`;
  });
}

/* --- A page's files (docs/adr/0015) ------------------------------------- */

/** One file of one page: the page at wiki:engineering/onboarding keeps its
 *  files in onboarding.files/ beside it. Mirrors internal/domain/files.go. */
export interface FileRef {
  page: Address;
  name: string;
}

const FILES_SUFFIX = '.files';

/** Whether a name can be a file of a page: one path segment that markdown can
 *  write without escaping. */
export function validFileName(name: string): boolean {
  if (!name || name === '.' || name === '..' || name.startsWith('.') || name.length > 255) return false;
  return !/[/\\%()<>\s\x00-\x1f\x7f]/.test(name);
}

/** The file an href written inside `source` names, or null when it names no
 *  page's file: resolved from the page's folder exactly as a link to a page
 *  is (resolveHref). */
export function resolveFileHref(source: Address, href: string): FileRef | null {
  let h = href.trim();
  const cut = h.search(/[#?]/);
  if (cut >= 0) h = h.slice(0, cut);
  try {
    h = decodeURIComponent(h);
  } catch {
    // Not percent-encoded after all; read as written.
  }
  if (!h || h.startsWith('//') || /^[a-z][a-z0-9+.-]*:/i.test(h)) return null;

  const base = h.startsWith('/') ? '' : dirOf(source);
  const parts: string[] = [];
  for (const segment of `${base}/${h.replace(/^\//, '')}`.split('/')) {
    if (!segment || segment === '.') continue;
    if (segment === '..') {
      if (parts.length === 0) return null;
      parts.pop();
      continue;
    }
    parts.push(segment);
  }
  if (parts.length < 3) return null;
  const space = parts[0];
  const dir = parts[parts.length - 2];
  const name = parts[parts.length - 1];
  if (!SPACES.includes(space as Space) || !dir.endsWith(FILES_SUFFIX) || !validFileName(name)) return null;
  const slug = dir.slice(0, -FILES_SUFFIX.length);
  if (!slug) return null;
  return { page: { space: space as Space, path: parts.slice(1, -2).join('/'), slug }, name };
}

/** Where a file is served: its path in an export, under /api/files/, each
 *  segment escaped -- a slug or a name may be in any script. */
export function fileUrl(f: FileRef): string {
  const segments = [f.page.space, ...(f.page.path ? f.page.path.split('/') : []), `${f.page.slug}${FILES_SUFFIX}`, f.name];
  return `/api/files/${segments.map(encodeURIComponent).join('/')}`;
}
