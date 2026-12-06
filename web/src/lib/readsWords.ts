import type { DocumentReads, PageFeedback, ReadsByTool } from '$lib/types';

/* The Reads tab's words (docs/adr/0033): what read a page, by tool. */

/** "once", "twice", "31 times". */
export function times(n: number): string {
  return n === 1 ? 'once' : n === 2 ? 'twice' : `${n} times`;
}

/** "for 1 person", "for 3 people". */
export function forPeople(n: number): string {
  return `for ${n} ${n === 1 ? 'person' : 'people'}`;
}

/** "Claude read it 31 times, for 3 people". */
export function toolRead(r: ReadsByTool): string {
  return `${toolName(r.tool)} read it ${times(r.reads)}, ${forPeople(r.people)}`;
}

/** A tool as a sentence starts with it: "An AI tool" for one that never
 *  said what it is. */
export function toolName(tool: string): string {
  return tool === 'an AI tool' ? 'An AI tool' : tool;
}

/** Whether anything read the page in the last 30 days. */
export function anyReads(r: DocumentReads): boolean {
  return r.month.length > 0 || r.agents.length > 0 || r.mine.length > 0;
}

/* What AI tools said of a page (docs/adr/0057). */

/** "Claude: helped 8 times, fell short twice, for 4 people". */
export function toolSaid(t: PageFeedback['by_tool'][number]): string {
  const parts = [];
  if (t.helped) parts.push(`helped ${times(t.helped)}`);
  if (t.fell_short) parts.push(`fell short ${times(t.fell_short)}`);
  return `${toolName(t.tool)}: ${parts.join(', ')}, ${forPeople(t.people)}`;
}

/** "Docs Bot: helped once". */
export function agentSaid(a: PageFeedback['agents'][number]): string {
  const parts = [];
  if (a.helped) parts.push(`helped ${times(a.helped)}`);
  if (a.fell_short) parts.push(`fell short ${times(a.fell_short)}`);
  return `${a.name}: ${parts.join(', ')}`;
}

/** Whether any AI tool said anything of the page in the last 30 days. */
export function anySaid(f: PageFeedback | undefined): boolean {
  return Boolean(f && (f.by_tool.length || f.agents.length || f.mine.length));
}
