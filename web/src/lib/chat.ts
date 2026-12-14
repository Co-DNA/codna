// A person's chat (docs/adr/0050): reading what sending a message streams
// back, and the words the Chat page uses.

import { rebaseLinks, relativeHref, parseAddress, type Address } from './address';
import type { ChatBudget, ChatEvent, ChatItem, ChatPageRef, ChatTool } from './types';

/** Splits server-sent events out of what has arrived so far, returning the
 *  events complete and what is left of one still arriving. A line starting
 *  with a colon is the server keeping the stream open. */
export function parseEvents(buffer: string): { events: ChatEvent[]; rest: string } {
  const events: ChatEvent[] = [];
  const chunks = buffer.replace(/\r\n?/g, '\n').split('\n\n');
  const rest = chunks.pop() ?? '';
  for (const chunk of chunks) {
    let data = '';
    for (const line of chunk.split('\n')) {
      if (line.startsWith('data:')) data += line.slice(5).replace(/^ /, '');
    }
    if (!data) continue;
    try {
      events.push(JSON.parse(data) as ChatEvent);
    } catch {
      // A broken event is skipped; the page reloads the conversation when
      // the answer ends anyway.
    }
  }
  return { events, rest };
}

/** Reads a streamed answer to its end, handing each event over as it comes. */
export async function readEvents(response: Response, onEvent: (e: ChatEvent) => void): Promise<void> {
  if (!response.body) return;
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  for (;;) {
    const { done, value } = await reader.read();
    if (value) buffer += decoder.decode(value, { stream: true });
    const { events, rest } = parseEvents(done ? buffer + '\n\n' : buffer);
    buffer = rest;
    for (const e of events) onEvent(e);
    if (done) return;
  }
}

/** Applies a tool event to the turn being written: a new call is added, a
 *  known one changes state. */
export function withTool(item: ChatItem, tool: ChatTool): ChatItem {
  const tools = [...(item.tools ?? [])];
  const at = tools.findIndex((t) => t.id === tool.id);
  if (at >= 0) {
    // A call that waited stays one the person was asked about once they
    // have said yes: the event that runs it no longer says so.
    const asked = tools[at].asks;
    tools[at] = { ...tools[at], ...tool };
    if (asked) tools[at].asks = true;
  } else tools.push(tool);
  return { ...item, tools };
}

/** The calls that wait for the person to decide. */
export const waitingTools = (items: ChatItem[]): ChatTool[] =>
  items.flatMap((i) => (i.tools ?? []).filter((t) => t.state === 'waiting'));

/** Whether a call is a change the person was asked about, not a step of
 *  looking things up: one that waits, one they said no to, one that changed
 *  a page, or one known to have waited (`asked`, by id, which the chat keeps
 *  while the app is open: once done, the server tells a change to a page
 *  apart from a read, and nothing else). */
export const isChange = (t: ChatTool, asked: Record<string, true> = {}): boolean =>
  t.state === 'waiting' || t.state === 'declined' || Boolean(t.asks || t.changed || t.preview || asked[t.id]);

/** One message of the person's and what the chat did about it, as the thread
 *  draws them together: where the message is (-1 if the chat wrote first),
 *  and the chat's items after it, from `from` up to `to`. */
export interface Exchange {
  asked: number;
  from: number;
  to: number;
}

/** The conversation, cut where the person wrote. */
export function exchanges(items: ChatItem[]): Exchange[] {
  const out: Exchange[] = [];
  items.forEach((item, i) => {
    if (item.role === 'user') out.push({ asked: i, from: i + 1, to: i + 1 });
    else if (out.length === 0) out.push({ asked: -1, from: i, to: i + 1 });
    else out[out.length - 1].to = i + 1;
  });
  return out;
}

/** The calls of an exchange that are its work trace: everything it looked
 *  up, in order, and no change it asked about. */
export const stepsOf = (items: ChatItem[], e: Exchange, asked: Record<string, true> = {}): ChatTool[] =>
  items.slice(e.from, e.to).flatMap((i) => (i.tools ?? []).filter((t) => !isChange(t, asked)));

/** Whether the chat has begun to answer: its latest item is text with no
 *  call after it. Until then, while it runs, it is working. */
export function answering(items: ChatItem[]): boolean {
  const last = items[items.length - 1];
  return last?.role === 'assistant' && !last.tools?.length && last.text !== '';
}

/** How long something took, as the trace says it: "12s", "1m 5s". */
export function tookFor(ms: number): string {
  const s = Math.max(1, Math.round(ms / 1000));
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`;
}

/** What is left of a person's month, in cents, never less than none. */
export const budgetLeft = (b: ChatBudget): number => Math.max(0, b.cents - Math.ceil(b.spent_micros / 10_000));

/** What a person has left of their month, as a share of their budget. */
export function budgetShare(b: ChatBudget): number {
  if (b.cents <= 0) return 1;
  return Math.min(1, b.spent_micros / (b.cents * 10_000));
}

/** A model's name as people say it: "anthropic/claude-sonnet-5-5" is
 *  "Claude Sonnet 5.5", "gemini/gemini-3.8-flash" is "Gemini 3.8 Flash". */
export function modelName(ref: string): string {
  // own:anthropic/claude-opus-5-5 runs on the person's own key (adr/0072).
  if (ref.startsWith('own:')) return `${modelName(ref.slice(4))} · your key`;
  const id = ref.split('/').pop() ?? ref;
  return id
    .split('-')
    .map((w, i, all) => {
      // claude-sonnet-5-5: the trailing numbers are one version, 5.5.
      if (/^\d+$/.test(w) && /^\d+$/.test(all[i + 1] ?? '')) return w + '.';
      return /^\d/.test(w) ? w : w.charAt(0).toUpperCase() + w.slice(1);
    })
    .join(' ')
    .replace(/\. /g, '.');
}

/** Where the chat's answers are written from: their relative links are
 *  read as if from output:chat, as the thread renders them. */
export const ANSWER_BASE: Address = { space: 'output', path: '', slug: 'chat' };

/** One question and what the chat did about it, as the thread shows it under
 *  the answer: the answer itself, the pages it read and the pages it
 *  changed. */
export interface Turn {
  question: string;
  /** The page the person was on as they asked, by its title. */
  about?: string;
  answer: string;
  read: ChatPageRef[];
  changed: ChatPageRef[];
}

/** The turn items[i] ends, if it ends one: the chat's last item before the
 *  person wrote again. A page read and then changed counts as changed. */
export function turnEndingAt(items: ChatItem[], i: number): Turn | null {
  const item = items[i];
  if (!item || item.role !== 'assistant' || items[i + 1]?.role === 'assistant') return null;
  let start = i;
  while (start > 0 && items[start - 1].role === 'assistant') start--;
  const read = new Map<string, ChatPageRef>();
  const changed = new Map<string, ChatPageRef>();
  for (const it of items.slice(start, i + 1)) {
    for (const t of it.tools ?? []) {
      if (t.state !== 'done' || !t.page?.document_id) continue;
      (t.changed ? changed : read).set(t.page.document_id, t.page);
    }
  }
  for (const id of changed.keys()) read.delete(id);
  return {
    question: items[start - 1]?.role === 'user' ? items[start - 1].text : '',
    about: items[start - 1]?.role === 'user' ? items[start - 1].context?.title || undefined : undefined,
    answer: item.text.trim(),
    read: [...read.values()],
    changed: [...changed.values()],
  };
}

/** A title for an answer kept as a page: its own first heading, or else the
 *  question it answers, cut short; a question about "this" page says which. */
export function answerTitle(turn: Turn): string {
  const heading = turn.answer.match(/^#{1,3}\s+(.+?)\s*#*\s*$/m)?.[1];
  let question = turn.question.split('\n')[0].trim();
  if (question && turn.about && /\b(this|it|here)\b/i.test(question)) question = `${question.replace(/[\s?.!…]+$/, '')}: ${turn.about}`;
  const raw = (heading || question || 'Chat answer').trim();
  return raw.length > 80 ? raw.slice(0, 79).trimEnd() + '…' : raw;
}

/** An answer as a page of its own at `at`: its links rebased to reach the
 *  same pages from there, and the pages it read listed as its sources. */
export function answerAsPage(turn: Turn, at: Address): string {
  let body = rebaseLinks(turn.answer, ANSWER_BASE, at);
  const sources = turn.read
    .map((p) => {
      const target = p.address ? parseAddress(p.address) : null;
      return target ? `- [${(p.title || p.address!).replace(/[[\]]/g, (c) => `\\${c}`)}](${relativeHref(at, target)})` : null;
    })
    .filter(Boolean);
  if (sources.length) body += `\n\n## Sources\n\n${sources.join('\n')}`;
  return body + '\n';
}
