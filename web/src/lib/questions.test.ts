import { describe, expect, it } from 'vitest';
import { answerProblem, askerWords, draftEditable, dueWords, endedWords, firstLine, postWords, titleFor, toWords } from './questions';
import type { Question } from './types';

const asked = (over: Partial<Question> = {}): Pick<Question, 'asked_by' | 'automation' | 'via'> => ({
  asked_by: { name: 'Dana', email: 'dana@acme.ge', agent: '' },
  automation: '',
  via: 'web',
  ...over,
});

describe('askerWords', () => {
  it('names a person, their tool, their automation, or an agent account', () => {
    expect(askerWords(asked())).toBe('Dana');
    expect(askerWords(asked({ via: 'mcp:Claude' }))).toBe("Dana's Claude");
    expect(askerWords(asked({ via: 'mcp' }))).toBe("Dana's AI tool");
    expect(askerWords(asked({ automation: 'refunds', via: 'automation:refunds' }))).toBe("Dana's automation refunds");
    expect(askerWords(asked({ asked_by: { name: 'Support Bot', email: '', agent: 'bot' } }))).toBe(
      'Support Bot, an agent account,',
    );
  });
  it('says you to the person who asked', () => {
    expect(askerWords(asked(), 'DANA@acme.ge')).toBe('You');
    expect(askerWords(asked({ via: 'mcp:Claude' }), 'dana@acme.ge')).toBe('Your Claude');
    expect(askerWords(asked({ automation: 'refunds' }), 'dana@acme.ge')).toBe('Your automation refunds');
  });
});

describe('firstLine', () => {
  it('is the first line with text, without its markdown', () => {
    expect(firstLine('\n## A customer was **charged twice**\n\nMore.')).toBe('A customer was charged twice');
    expect(firstLine('See [the policy](/wiki/refunds.md) first')).toBe('See the policy first');
    expect(firstLine('x'.repeat(200), 10)).toBe(`${'x'.repeat(9)}…`);
  });
});

describe('toWords', () => {
  it('names people and groups', () => {
    expect(toWords(['nino@acme.ge'])).toBe('nino@acme.ge');
    expect(toWords(['nino@acme.ge', 'group:support-leads'])).toBe('nino@acme.ge and the group support-leads');
    expect(toWords(['a@x', 'b@x', 'c@x'])).toBe('a@x, b@x and c@x');
  });
});

describe('dueWords', () => {
  const now = new Date('2026-11-12T12:00:00Z');
  it('says when it is due from now', () => {
    expect(dueWords(null, now)).toBe('');
    expect(dueWords('2026-11-12T11:00:00Z', now)).toBe('past its time');
    expect(dueWords('2026-11-12T12:20:00Z', now)).toMatch(/^due in 20 minutes$/);
    expect(dueWords('2026-11-12T15:00:00Z', now)).toMatch(/^due in 3 hours$/);
    expect(dueWords('2026-11-15T12:00:00Z', now)).toMatch(/^due in 3 days$/);
  });
});

describe('endedWords', () => {
  const answer = { label: 'Send it', by: { name: 'Nino', email: 'nino@acme.ge' }, at: '', comment: '', draft: null, changed: false };
  it('says how it stands', () => {
    expect(endedWords({ status: 'waiting' })).toBe('It waits for an answer');
    expect(endedWords({ status: 'answered', answer })).toBe('Nino answered “Send it”');
    expect(endedWords({ status: 'answered', answer }, 'nino@acme.ge')).toBe('You answered “Send it”');
    expect(endedWords({ status: 'expired' })).toBe('It expired unanswered');
    expect(endedWords({ status: 'withdrawn', withdrawn_by: 'Dana' })).toBe('Dana withdrew it');
  });
});

describe('answerProblem and draftEditable', () => {
  const send = { label: 'Send it', comment: false, changes: true };
  const no = { label: "Don't send", comment: true, changes: false };
  it('wants an answer, and a comment where the answer needs one', () => {
    expect(answerProblem(undefined, '')).toBe('Pick an answer.');
    expect(answerProblem(no, '  ')).toBe('“Don\'t send” needs a comment: say why.');
    expect(answerProblem(no, 'Wrong customer')).toBe('');
    expect(answerProblem(send, '')).toBe('');
  });
  it('lets the draft be corrected only where an answer carries it', () => {
    expect(draftEditable({ draft: 'Dear', answers: [send, no], may_answer: true })).toBe(true);
    expect(draftEditable({ draft: 'Dear', answers: [no], may_answer: true })).toBe(false);
    expect(draftEditable({ draft: null, answers: [send], may_answer: true })).toBe(false);
    expect(draftEditable({ draft: 'Dear', answers: [send], may_answer: false })).toBe(false);
  });
});

describe('titleFor', () => {
  it('names who asked, or says it is yours', () => {
    expect(titleFor(asked({ via: 'mcp:Claude' }))).toBe("A question from Dana's Claude");
    expect(titleFor(asked({ asked_by: { name: 'Support Bot', email: '', agent: 'bot' } }))).toBe(
      'A question from Support Bot, an agent account',
    );
    expect(titleFor(asked(), 'dana@acme.ge')).toBe('Your question');
    expect(titleFor(asked({ automation: 'refunds' }), 'dana@acme.ge')).toBe('A question from your automation refunds');
  });
});

describe('postWords', () => {
  it('says how an answer reached the agent', () => {
    expect(postWords(null)).toBe('');
    expect(postWords({ status: 'delivered', connection: 'refund-hook', attempts: 1, at: null })).toBe('posted to refund-hook');
    expect(postWords({ status: 'failed', connection: 'refund-hook', attempts: 0, error: 'its connection is switched off', at: null })).toBe(
      'not posted to refund-hook: its connection is switched off',
    );
    expect(postWords({ status: 'queued', connection: 'refund-hook', attempts: 0, at: null })).toBe('posting to refund-hook');
    expect(postWords({ status: 'queued', connection: 'refund-hook', attempts: 2, error: 'it answered 502', at: null })).toBe(
      'posting to refund-hook, tried 2 times: it answered 502',
    );
  });
});
