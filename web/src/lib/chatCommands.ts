// The chat's commands (docs/adr/0070): typed with / at the start of a
// message, they work the conversations as the model's own tools do. This
// file reads what was typed; chat.svelte.ts carries a command out.

/** A command the person can type. */
export interface ChatCommand {
  name: string;
  /** What follows its name, as a hint: "brief", "name". */
  args?: string;
  what: string;
}

/** What the chat is in, for which commands make sense now. */
export interface CommandSituation {
  /** A conversation is shown that was sent to already. */
  inConversation: boolean;
  /** It has sub-sessions. */
  hasSubs: boolean;
  /** It, or one of its sub-sessions, is working. */
  working: boolean;
}

const ALL: (ChatCommand & { when?: (s: CommandSituation) => boolean })[] = [
  { name: 'new', args: 'message', what: 'Start a new conversation, the one shown stays open' },
  { name: 'spawn', args: '[--mode write|ask|suggest|read] brief', what: 'Start a sub-session that works by itself', when: (s) => s.inConversation },
  { name: 'fork', what: 'Copy this conversation into a new one, to try another way from here', when: (s) => s.inConversation },
  { name: 'sessions', what: 'Show Activity: every conversation and where it stands' },
  { name: 'open', args: 'name', what: 'Show a sub-session or conversation', when: (s) => s.inConversation },
  { name: 'send', args: 'name message', what: 'Write to a sub-session without leaving this one', when: (s) => s.hasSubs },
  { name: 'wait', args: '[name … | all]', what: 'Wait for sub-sessions, then go on with their reports', when: (s) => s.hasSubs },
  { name: 'report', args: 'name', what: "Bring a sub-session's report into this conversation", when: (s) => s.hasSubs },
  { name: 'stop', args: '[name | all]', what: 'Stop this answer, a sub-session, or all of them', when: (s) => s.working || s.hasSubs },
];

/** The commands that match `query` (what follows the /): a name that starts
 *  with it first, then one that holds it. */
export function commandsFor(query: string, s: CommandSituation): ChatCommand[] {
  const q = query.toLowerCase();
  const fit = ALL.filter((c) => !c.when || c.when(s)).map(({ when: _, ...c }) => c);
  return [...fit.filter((c) => c.name.startsWith(q)), ...fit.filter((c) => !c.name.startsWith(q) && c.name.includes(q))];
}

/** "/sp" while the command's name is still being typed: the list to show. */
export function commandQuery(draft: string): string | null {
  const m = /^\/([a-z]*)$/i.exec(draft);
  return m ? m[1] : null;
}

/** A message that is a command: its name and what follows it. A name no
 *  command has is not a command, and goes as a message. */
export function parseCommand(text: string): { name: string; rest: string } | null {
  const m = /^\/([a-z]+)(?:\s+([\s\S]*))?$/i.exec(text.trim());
  if (!m) return null;
  const name = m[1].toLowerCase();
  if (!ALL.some((c) => c.name === name)) return null;
  return { name, rest: (m[2] ?? '').trim() };
}

export const MODES = ['write', 'ask', 'suggest', 'read'] as const;

/** /spawn's words: an optional --mode, then the brief. */
export function parseSpawn(rest: string): { mode?: string; brief: string } | { error: string } {
  const m = /^--mode(?:=|\s+)(\S+)\s*([\s\S]*)$/.exec(rest);
  if (!m) return rest ? { brief: rest } : { error: 'Say what the sub-session should do: /spawn check page A against the policy' };
  const mode = m[1].toLowerCase();
  if (!(MODES as readonly string[]).includes(mode)) return { error: `The mode is write, ask, suggest or read, not ${m[1]}.` };
  return m[2].trim() ? { mode, brief: m[2].trim() } : { error: 'Say what the sub-session should do after the mode.' };
}

/** Finds a sub-session or conversation by what the person typed: its name,
 *  or the start of its name or title, case aside. */
export function findByName<T extends { name?: string; title: string }>(all: T[], typed: string): T | undefined {
  const t = typed.trim().toLowerCase();
  if (!t) return undefined;
  return all.find((x) => x.name?.toLowerCase() === t)
    ?? all.find((x) => x.name?.toLowerCase().startsWith(t))
    ?? all.find((x) => x.title.toLowerCase().startsWith(t));
}
