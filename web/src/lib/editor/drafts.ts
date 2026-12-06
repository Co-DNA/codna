import { session } from '$lib/session.svelte';
import type { DocumentStatus, Space } from '$lib/types';

/** Drafts on this device. Autosave writes one while you type; a draft is
 *  offered back the next time the document opens. Keyed by person and
 *  document, and carrying the version it was written against, so a draft
 *  never silently enters an editor for a document that has since moved on --
 *  nor anyone else's: two people on one browser who can both open a document
 *  must not see each other's unsaved text. */
export interface DocDraft {
  version: number;
  title: string;
  content: string;
  tags: string[];
  status: DocumentStatus;
  summary: string;
  savedAt: string;
}

export interface NewDraft {
  space: Space;
  path: string;
  title: string;
  slug: string;
  tags: string[];
  content: string;
  savedAt: string;
}

const LIMIT = 1 << 20; // a draft over a megabyte is not one to keep quietly

function read<T>(key: string): T | null {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : null;
  } catch {
    return null;
  }
}

function write(key: string, value: unknown) {
  try {
    const raw = JSON.stringify(value);
    if (raw.length > LIMIT) return;
    localStorage.setItem(key, raw);
  } catch {
    // Quota or private mode: the draft lives in memory only.
  }
}

function drop(key: string) {
  try {
    localStorage.removeItem(key);
  } catch {
    // Nothing to do.
  }
}

/** Whose drafts these are. Read on every call, so a sign-in as someone else
 *  in the same tab switches drafts with the person. */
function owner(): string {
  forgetUnscoped();
  return session.user?.id ?? 'nobody';
}

const draftKey = (id: string) => `codna:draft:${owner()}:${id}`;
const stashKey = (id: string) => `codna:stash:${owner()}:${id}`;
const newKey = () => `codna:draft:${owner()}:new`;

/** Drafts written before they were kept per person ("codna:draft:<doc>")
 *  cannot be told apart by whose they are, so they are let go once rather
 *  than offered to whoever opens the document next. */
let swept = false;
function forgetUnscoped() {
  if (swept) return;
  swept = true;
  try {
    for (const key of Object.keys(localStorage)) {
      if (/^codna:(draft|stash):[^:]+$/.test(key)) localStorage.removeItem(key);
    }
  } catch {
    // No storage: nothing was kept, so nothing to forget.
  }
}

export const drafts = {
  load: (id: string) => read<DocDraft>(draftKey(id)),
  save: (id: string, d: DocDraft) => write(draftKey(id), d),
  clear: (id: string) => drop(draftKey(id)),

  /** What "reload theirs" keeps: your text, set aside rather than lost. */
  loadStash: (id: string) => read<DocDraft>(stashKey(id)),
  stash: (id: string, d: DocDraft) => write(stashKey(id), d),
  clearStash: (id: string) => drop(stashKey(id)),

  loadNew: () => read<NewDraft>(newKey()),
  saveNew: (d: NewDraft) => write(newKey(), d),
  clearNew: () => drop(newKey()),
};
