import { suggesterWords } from '$lib/review';
import type { Revision } from '$lib/types';

/** How the Activity panel says who made a version, and what they did. A
 *  version is an AI's when an agent account wrote it, when it was made by
 *  accepting a suggested change an AI tool made (not one an automation's
 *  script made, docs/adr/0035), or when a person's AI tool saved it as them
 *  over MCP (via mcp:…, docs/adr/0033). */

export function isAiVersion(rev: Revision): boolean {
  // A change an automation's script suggested is not an AI's (docs/adr/0035).
  if (rev.suggestion?.suggested_by.automation) return false;
  return Boolean(rev.suggestion || rev.author?.agent || rev.via?.startsWith('mcp'));
}

/** Who made it: "Dana's Claude", "Dana's AI tool", "Support digest, an
 *  agent account,", "You", "Nino Beridze", or "CoDNA" for what CoDNA did
 *  itself. */
export function versionWho(rev: Revision, me?: string): string {
  if (rev.suggestion) return suggesterWords(rev.suggestion, me);
  if (rev.author?.agent) return `${rev.author.name}, an agent account,`;
  if (rev.author && rev.via?.startsWith('mcp')) {
    return suggesterWords({ suggested_by: { id: rev.author.id, name: rev.author.name, tool: rev.tool } }, me);
  }
  if (rev.author) return me && rev.author.id === me ? 'You' : rev.author.name;
  return rev.author_id ? 'Someone' : 'CoDNA';
}

const VERBS: Record<string, string> = {
  create: 'created it',
  content: 'edited it',
  rename: 'renamed it',
  move: 'moved it',
  tags: 'changed its tags',
  status: 'changed its status',
  delete: 'deleted it',
  restore: 'restored it',
};

export function versionVerb(rev: Revision): string {
  return VERBS[rev.change_kind] ?? rev.change_kind;
}

/** Who accepted a suggested change into this version: its author. */
export function acceptedBy(rev: Revision, me?: string): string {
  if (!rev.author) return 'Someone accepted it.';
  return `${me && rev.author.id === me ? 'You' : rev.author.name} accepted it.`;
}
