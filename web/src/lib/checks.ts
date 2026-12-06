import { shortDate } from './time';
import type { CheckMark, CheckPowers, Doc, DocCheck } from './types';

/* A wiki page's check (docs/adr/0056), in words: the line under its title,
 * its marks, and what a reader may do with it. */

/** Who made a mark, as a reader reads it: "Nino", "Nino through Claude",
 *  "Dana's automation weekly-review", "agent:docs-bot". */
export function markedBy(m: CheckMark): string {
  const tool = m.by.tool && !m.by.automation ? ` through ${m.by.tool}` : '';
  return `${m.by.name}${tool}`;
}

/** The day a mark was made, as the reader writes dates. */
function day(iso: string): string {
  return shortDate(iso);
}

/** The day a check runs to, in the zone of whoever made it (UTC when it came
 *  with none), so it reads as the day they gave wherever it is read: a check
 *  until 31 May made in Tbilisi is not 1 June to a reader in Tokyo, nor to
 *  one in Tbilisi when it came through the API in UTC. */
function untilDay(iso: string, zone: string | undefined): string {
  try {
    return shortDate(iso, zone || 'UTC');
  } catch {
    return shortDate(iso, 'UTC'); // a zone this browser does not know
  }
}

/** The zone the person checking is in, which a date they pick is a day in;
 *  undefined (UTC) when the browser cannot say. */
export function browserZone(): string | undefined {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return zone && zone !== 'Etc/Unknown' ? zone : undefined;
}

/** The line under a page's title, or null for an unchecked page, which
 *  shows nothing. */
export function checkLine(c: DocCheck | undefined): string | null {
  if (!c || c.state === 'unchecked') return null;
  if (c.state === 'outdated' && c.outdated) {
    return `Marked outdated by ${markedBy(c.outdated)} on ${day(c.outdated.at)}: ${c.outdated.reason ?? ''}`;
  }
  const b = c.checked;
  if (!b) return null;
  if (c.state === 'expired') {
    const ran = c.until ? untilDay(c.until, c.until_zone) : day(b.at);
    return `Check ran out on ${ran}; checked by ${markedBy(b)} on ${day(b.at)}`;
  }
  const until = c.until ? `, until ${untilDay(c.until, c.until_zone)}` : ', with no end';
  return `Checked by ${markedBy(b)} on ${day(b.at)}${until}`;
}

/** One mark in the page's list of them, newest first. */
export function markLine(m: CheckMark): string {
  const who = markedBy(m);
  switch (m.kind) {
    case 'checked':
      return `${who} checked it${m.until ? ` until ${untilDay(m.until, m.until_zone)}` : ', with no end'} (v${m.version})`;
    case 'unchecked':
      return `${who} took the check off`;
    case 'outdated':
      return `${who} marked it outdated: ${m.reason ?? ''}`;
    case 'cleared':
      return `${who} took the outdated mark off`;
  }
}

/** What the person signed in may do to a page's check: worked out from the
 *  page as the server would, for the menu, never instead of asking it. */
export function checkPowers(doc: Doc, me: string | undefined, isAgent = false): CheckPowers {
  const none = { check: false, outdate: false, clear: false };
  if (doc.space !== 'wiki' || isAgent) return none;
  const c = doc.check;
  const editor = doc.access.can_write;
  let clear = false;
  if (c?.state === 'outdated') {
    const mine = Boolean(me && c.outdated?.by.id === me && !c.outdated?.by.automation);
    clear = mine || editor;
  } else if (c?.state === 'checked' || c?.state === 'expired') {
    clear = editor;
  }
  return { check: editor, outdate: true, clear };
}

/** The periods a check is offered for, the first one picked. */
export const CHECK_PERIODS = [
  { value: '90d', label: '90 days' },
  { value: '30d', label: '30 days' },
  { value: '180d', label: '180 days' },
  { value: 'date', label: 'Until a date' },
  { value: 'none', label: 'No end' },
] as const;

export const MAX_REASON_BYTES = 2048;

/** A date input's bounds: tomorrow to two years ahead, as the server takes,
 *  by the days where the person picking is, which the date is sent as. */
export function dateBounds(now = new Date()): { min: string; max: string } {
  const iso = (d: Date) =>
    `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  const ahead = (days: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate() + days);
  return { min: iso(ahead(1)), max: iso(ahead(730)) };
}
