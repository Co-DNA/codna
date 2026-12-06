import { diffArrays } from 'diff';
import type { DocumentStatus } from '$lib/types';

/** Someone else saved a page while this person was writing it: what each of
 *  them changed, both measured from the version the edit began from, put
 *  together. Where they changed different things, both changes are kept;
 *  where they changed the same thing differently, nothing is guessed and the
 *  merge says so -- the person chooses, in the conflict panel.
 *
 *  Line by line first, as most edits are. Two changes to the same or
 *  neighbouring lines -- one long paragraph is one line in markdown -- are
 *  tried again word by word, so two people fixing different sentences of a
 *  paragraph do not stop each other. Changes that touch, with nothing
 *  unchanged between them, are a conflict: which order they belong in is
 *  not the merge's to decide.
 *
 *  Pure, and loaded only when there is something to merge, as the editor is
 *  (editor/load.ts): jsdiff is not for the reading path. */

/** Replaces [from, to) of the text it is about with `insert`. */
export interface TextChange {
  from: number;
  to: number;
  insert: string;
}

/** The merged text, and the changes that turn this person's text into it --
 *  theirs, placed in it -- for the editor to apply where they belong, so the
 *  cursor stays where it was. Or how many places could not be merged. */
export type TextMerge = { ok: true; text: string; changes: TextChange[] } | { ok: false; conflicts: number };

/** Tokens past which a word-by-word merge is not tried: a stretch that long
 *  changed on both sides is a conflict however it is cut. */
const MAX_WORDS = 20_000;
/** How long one diff may take before the merge gives up and calls it a
 *  conflict, in milliseconds. */
const DIFF_TIMEOUT_MS = 1_000;

const lines = (text: string) => text.match(/[^\n]*\n|[^\n]+/g) ?? [];
/** Words, spaces, and each mark of punctuation on its own. */
const words = (text: string) => text.match(/\s+|[\p{L}\p{M}\p{N}_]+|[^\s\p{L}\p{M}\p{N}_]/gu) ?? [];

/** Merges `mine` and `theirs`, both written from `base`. Line endings are
 *  merged as the editor writes them, "\n". */
export function mergeText(base: string, mine: string, theirs: string): TextMerge {
  const [b, m, t] = [base, mine, theirs].map((s) => s.replace(/\r\n?/g, '\n'));
  if (t === b || t === m) return { ok: true, text: m, changes: [] };
  return mergeTokens(lines(b), lines(m), lines(t), (rb, rm, rt) => {
    const [wb, wm, wt] = [words(rb), words(rm), words(rt)];
    if (Math.max(wb.length, wm.length, wt.length) > MAX_WORDS) return { ok: false, conflicts: 1 };
    return mergeTokens(wb, wm, wt);
  });
}

/** base[start, end) became `tokens`. */
interface Hunk {
  start: number;
  end: number;
  tokens: string[];
}

/** What turns `base` into `other`, as hunks in order, each with at least one
 *  unchanged token before the next. Null when the diff took too long. */
function hunks(base: string[], other: string[]): Hunk[] | null {
  const parts = diffArrays(base, other, { timeout: DIFF_TIMEOUT_MS });
  if (!parts) return null;
  const out: Hunk[] = [];
  let pos = 0;
  let open: Hunk | null = null;
  for (const part of parts) {
    if (!part.added && !part.removed) {
      pos += part.count;
      open = null;
      continue;
    }
    if (!open) {
      open = { start: pos, end: pos, tokens: [] };
      out.push(open);
    }
    if (part.removed) {
      pos += part.count;
      open.end = pos;
    } else {
      open.tokens.push(...part.value);
    }
  }
  return out;
}

/** base[start, end) with `changed` -- hunks inside it, in order -- applied. */
function applied(base: string[], start: number, end: number, changed: Hunk[]): string {
  let out = '';
  let pos = start;
  for (const h of changed) {
    out += base.slice(pos, h.start).join('') + h.tokens.join('');
    pos = h.end;
  }
  return out + base.slice(pos, end).join('');
}

type Inner = (base: string, mine: string, theirs: string) => TextMerge;

function mergeTokens(base: string[], mine: string[], theirs: string[], inner?: Inner): TextMerge {
  const ours = hunks(base, mine);
  const others = hunks(base, theirs);
  if (!ours || !others) return { ok: false, conflicts: 1 };

  let text = '';
  const changes: TextChange[] = [];
  let conflicts = 0;
  let pos = 0; // in base, tokens
  let at = 0; // in mine, characters
  let i = 0;
  let j = 0;
  while (i < ours.length || j < others.length) {
    // A region: the first hunk not yet taken, and every hunk of either side
    // that overlaps or touches what the region covers so far.
    const a: Hunk[] = [];
    const b: Hunk[] = [];
    const fromOurs = j >= others.length || (i < ours.length && ours[i].start <= others[j].start);
    const first = fromOurs ? ours[i++] : others[j++];
    (fromOurs ? a : b).push(first);
    const start = first.start;
    let end = first.end;
    for (;;) {
      if (i < ours.length && ours[i].start <= end) {
        end = Math.max(end, ours[i].end);
        a.push(ours[i++]);
      } else if (j < others.length && others[j].start <= end) {
        end = Math.max(end, others[j].end);
        b.push(others[j++]);
      } else {
        break;
      }
    }

    const unchanged = base.slice(pos, start).join('');
    text += unchanged;
    at += unchanged.length;
    const mineHere = applied(base, start, end, a);
    const theirsHere = applied(base, start, end, b);
    if (b.length === 0 || mineHere === theirsHere) {
      text += mineHere;
    } else if (a.length === 0) {
      // Only theirs changed it, so here this person's text is still the base.
      changes.push({ from: at, to: at + mineHere.length, insert: theirsHere });
      text += theirsHere;
    } else {
      const merged = inner?.(base.slice(start, end).join(''), mineHere, theirsHere);
      if (merged?.ok) {
        text += merged.text;
        for (const c of merged.changes) changes.push({ from: c.from + at, to: c.to + at, insert: c.insert });
      } else {
        conflicts += merged ? merged.conflicts : 1;
      }
    }
    at += mineHere.length;
    pos = end;
  }
  text += base.slice(pos).join('');
  return conflicts > 0 ? { ok: false, conflicts } : { ok: true, text, changes };
}

/** What an edit holds besides the note saved with it. */
export interface EditFields {
  title: string;
  content: string;
  tags: string[];
  status: DocumentStatus;
}

/** The whole edit merged: the fields to carry on with, and the changes to
 *  the body as the editor should apply them. Or which fields could not be. */
export type EditMerge =
  | { ok: true; fields: EditFields; changes: TextChange[] }
  | { ok: false; title: boolean; status: boolean; content: number };

/** Merges a whole edit: the body as text, the title and status as values
 *  either side may have changed, and the tags as a set, so a tag one side
 *  added and another the other side removed are both done. */
export function mergeEdit(base: EditFields, mine: EditFields, theirs: EditFields): EditMerge {
  const content = mergeText(base.content, mine.content, theirs.content);
  const title = pick(base.title, mine.title, theirs.title);
  const status = pick(base.status, mine.status, theirs.status);
  if (!content.ok || title === CONFLICT || status === CONFLICT) {
    return { ok: false, title: title === CONFLICT, status: status === CONFLICT, content: content.ok ? 0 : content.conflicts };
  }
  const added = theirs.tags.filter((t) => !base.tags.includes(t));
  const removed = new Set(base.tags.filter((t) => !theirs.tags.includes(t)));
  const tags = [...mine.tags.filter((t) => !removed.has(t)), ...added.filter((t) => !mine.tags.includes(t))];
  return { ok: true, fields: { title, content: content.text, tags, status }, changes: content.changes };
}

const CONFLICT = Symbol('conflict');

function pick<T>(base: T, mine: T, theirs: T): T | typeof CONFLICT {
  if (mine === base) return theirs;
  if (theirs === base || theirs === mine) return mine;
  return CONFLICT;
}
