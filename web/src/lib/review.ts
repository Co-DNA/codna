import type { EditSuggestion, SuggestedEdit } from '$lib/types';

/** How a suggestion's maker is named in a review row. Every suggestion is
 *  made by an AI: a person's own AI tool (Claude, ChatGPT, a routine), which
 *  acts as that person, or an agent account. The tool is named when CoDNA
 *  knows it (docs/adr/0033): "Dana's Claude"; else "Dana's AI tool". */
export function suggesterWords(s: Pick<EditSuggestion, 'suggested_by'>, me?: string): string {
  const by = s.suggested_by;
  if (by.agent) return `${by.name}, an agent account,`;
  if (by.automation) return me && by.id === me ? `Your automation ${by.automation}` : `${by.name}'s automation ${by.automation}`;
  // An improvement someone ran (docs/adr/0053) suggests as them.
  if (by.tool === 'Improve') return me && by.id === me ? 'Your Improve run' : `${by.name}'s Improve run`;
  const tool = by.tool && by.tool !== 'an AI tool' ? by.tool : 'AI tool';
  if (me && by.id === me) return `Your ${tool}`;
  return `${by.name}'s ${tool}`;
}

const clip = (text: string, max = 48) => (text.length > max ? `${text.slice(0, max - 1).trimEnd()}…` : text);
const q = (text: string) => JSON.stringify(clip(text));

/** The call that made the suggestion, as a line under its review: the tool,
 *  the page, and the first edit by the text it names. Short on purpose; the
 *  diff above it is the whole change. */
export function toolCall(s: {
  document: { address: string };
  edits?: SuggestedEdit[];
  title?: string;
  tags?: string[];
}): string {
  const args = [`document: ${JSON.stringify(s.document.address)}`];
  const edits = s.edits ?? [];
  if (edits.length) {
    const e = edits[0];
    const named = e.old !== undefined ? ['old', e.old] : e.anchor !== undefined ? ['anchor', e.anchor] : e.section !== undefined ? ['section', e.section] : null;
    const first = `{ op: ${JSON.stringify(e.op)}${named ? `, ${named[0]}: ${q(named[1])}` : ''} }`;
    const more = edits.length > 1 ? `, and ${edits.length - 1} more` : '';
    args.push(`edits: [${first}${more}]`);
  }
  if (s.title !== undefined) args.push(`title: ${q(s.title)}`);
  if (s.tags !== undefined) args.push(`tags: ${q(s.tags.join(', '))}`);
  return `suggest_edit({ ${args.join(', ')} })`;
}
