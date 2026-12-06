import type { AnswerDelivery, Question, QuestionOption } from './types';

// Words for questions put to people (adr/0045): who asked, what about, when
// it is due, and how it ended, as a row and the question's page say them.

const same = (a?: string, b?: string) => Boolean(a && b && a.toLowerCase() === b.toLowerCase());

/** Who asked, in a sentence that goes on "asked …": a person, through their
 *  AI tool when CoDNA knows it ("Dana's Claude"), a person's automation, or
 *  an agent account. The reader is "You". */
export function askerWords(q: Pick<Question, 'asked_by' | 'automation' | 'via'>, meEmail?: string): string {
  const by = q.asked_by;
  const name = by.name || by.email || 'Someone no longer here';
  if (by.agent) return `${name}, an agent account,`;
  const me = same(by.email, meEmail);
  if (q.automation) return me ? `Your automation ${q.automation}` : `${name}'s automation ${q.automation}`;
  const tool = q.via.startsWith('mcp:') ? q.via.slice(4) : q.via === 'mcp' ? 'AI tool' : '';
  if (tool) return me ? `Your ${tool}` : `${name}'s ${tool}`;
  return me ? 'You' : name;
}

/** The first line of a question's text, without its markdown, for a row. */
export function firstLine(text: string, max = 120): string {
  const line = text.split('\n').map((l) => l.trim()).find(Boolean) ?? '';
  const plain = line
    .replace(/^#+\s*/, '')
    .replace(/^[-*>]\s+/, '')
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[*_`]/g, '');
  return plain.length > max ? `${plain.slice(0, max - 1).trimEnd()}…` : plain;
}

/** Whom it was put to, as words: "nino@acme.ge and the group support-leads". */
export function toWords(to: string[]): string {
  const words = to.map((t) => (t.startsWith('group:') ? `the group ${t.slice('group:'.length)}` : t));
  if (words.length <= 1) return words.join('');
  return `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`;
}

const relative = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' });

/** When it is due, from now: "due in 3 hours", "due tomorrow"; "" when it
 *  has no due time. One whose time has passed waits for the sweep. */
export function dueWords(due: string | null, now = new Date()): string {
  if (!due) return '';
  const seconds = Math.round((new Date(due).getTime() - now.getTime()) / 1000);
  if (seconds <= 0) return 'past its time';
  if (seconds < 3600) return `due ${relative.format(Math.max(1, Math.round(seconds / 60)), 'minute')}`;
  if (seconds < 86400) return `due ${relative.format(Math.round(seconds / 3600), 'hour')}`;
  return `due ${relative.format(Math.round(seconds / 86400), 'day')}`;
}

/** How a question stands, in one sentence. */
export function endedWords(q: Pick<Question, 'status' | 'answer' | 'withdrawn_by'>, meEmail?: string): string {
  switch (q.status) {
    case 'answered': {
      const a = q.answer;
      if (!a) return 'It was answered';
      const who = same(a.by.email, meEmail) ? 'You' : a.by.name || a.by.email || 'Someone no longer here';
      return `${who} answered “${a.label}”`;
    }
    case 'expired':
      return 'It expired unanswered';
    case 'withdrawn':
      return q.withdrawn_by ? `${q.withdrawn_by} withdrew it` : 'It was withdrawn';
    default:
      return 'It waits for an answer';
  }
}

/** Why the answer cannot be sent yet, or "" when it can. */
export function answerProblem(option: QuestionOption | undefined, comment: string): string {
  if (!option) return 'Pick an answer.';
  if (option.comment && !comment.trim()) return `“${option.label}” needs a comment: say why.`;
  return '';
}

/** Whether a question lets an answer correct its draft. */
export function draftEditable(q: Pick<Question, 'draft' | 'answers' | 'may_answer'>): boolean {
  return q.may_answer && q.draft !== null && q.answers.some((o) => o.changes);
}

/** The question page's title: "A question from Dana's Claude", or "Your
 *  question" to whoever asked it. */
export function titleFor(q: Pick<Question, 'asked_by' | 'automation' | 'via'>, meEmail?: string): string {
  const who = askerWords(q, meEmail).replace(/,$/, '');
  if (who === 'You') return 'Your question';
  if (who.startsWith('Your ')) return `A question from your ${who.slice('Your '.length)}`;
  return `A question from ${who}`;
}

/** How an agent's answer was posted to its connection (docs/adr/0045), in
 *  a few words; "" when it was not to be posted. */
export function postWords(d: AnswerDelivery | null): string {
  if (!d) return '';
  switch (d.status) {
    case 'delivered':
      return `posted to ${d.connection}`;
    case 'failed':
      return `not posted to ${d.connection}: ${d.error || 'it failed'}`;
    default:
      return d.attempts > 0
        ? `posting to ${d.connection}, tried ${d.attempts} ${d.attempts === 1 ? 'time' : 'times'}${d.error ? `: ${d.error}` : ''}`
        : `posting to ${d.connection}`;
  }
}
