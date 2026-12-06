import type { Doc, Principal } from './types';

/** Whom something is shared with, as people call them. */
export function principalName(p: Principal): string {
  if (p.name) return p.name;
  if (p.type === 'group') {
    const slug = p.label.replace(/^group:/, '');
    return slug === 'everyone' ? 'Everyone' : slug;
  }
  return p.label || 'someone since removed';
}

/** How widely a document is shared, in words, for someone who may share it
 *  (the only people the API tells: `doc.sharing`). Null for everyone else,
 *  to whom a document they can see is by definition shared. */
export function sharingWords(doc: Doc): { kind: 'private' | 'shared' | 'everyone'; text: string; detail: string } | null {
  const s = doc.sharing;
  if (!s) return null;
  if (s.everyone) return { kind: 'everyone', text: 'Everyone', detail: 'Shared with everyone here' };
  if (s.grants === 0) return { kind: 'private', text: 'Only you', detail: 'Nobody else can see it until you share it' };
  return {
    kind: 'shared',
    text: `Shared with ${s.grants}`,
    detail: `Shared with ${s.grants} ${s.grants === 1 ? 'person or group' : 'people or groups'}`,
  };
}

/** An agent account as a share list names it: with who answers for it, the
 *  caller as "you" ("Support digest, agent for Sam Okafor"). Claude and
 *  ChatGPT never get a row of their own: they read as the person using them. */
export function agentTitle(name: string, responsible: { id: string; name: string }[] = [], me?: string): string {
  if (responsible.length === 0) return name;
  if (responsible.length === 1 && responsible[0].id === me) return `${name}, your agent`;
  const names = responsible.map((r) => (r.id === me ? 'you' : r.name));
  const list = names.length === 1 ? names[0] : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
  return `${name}, agent for ${list}`;
}

/** Up to two letters for a round avatar: "Nino Beridze" is NB, an email its
 *  first letter. Decorative: the name beside it is the text. Georgian keeps
 *  its letters: uppercasing them gives Mtavruli, which names never use. */
export function initialsOf(name: string): string {
  const words = name.replace(/@.*/, '').split(/[\s._-]+/).filter(Boolean);
  const letters = words.length > 1 ? [words[0], words[words.length - 1]] : words;
  const up = (c: string) => (/[\u10A0-\u10FF\u1C90-\u1CBF\u2D00-\u2D2F]/.test(c) ? c : c.toUpperCase());
  return letters.map((w) => up(Array.from(w)[0] ?? '')).join('') || '?';
}
