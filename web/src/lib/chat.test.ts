import { describe, expect, it } from 'vitest';
import {
  answerAsPage, answerTitle, answering, budgetLeft, budgetShare, exchanges, isChange, modelName, parseEvents, stepsOf, tookFor,
  turnEndingAt, waitingTools, withTool,
} from './chat';
import type { ChatItem, ChatTool } from './types';

describe('parseEvents', () => {
  it('splits complete events off what is still arriving', () => {
    const { events, rest } = parseEvents(
      ': open\n\nevent: text\ndata: {"type":"text","text":"Hel"}\n\nevent: text\ndata: {"type":"text","text":"lo"}\n\nevent: done\ndata: {"ty',
    );
    expect(events).toEqual([{ type: 'text', text: 'Hel' }, { type: 'text', text: 'lo' }]);
    expect(rest).toBe('event: done\ndata: {"ty');
  });
  it('skips heartbeats and broken events', () => {
    expect(parseEvents(':\n\ndata: {nope\n\ndata: {"type":"waiting"}\n\n').events).toEqual([{ type: 'waiting' }]);
  });
});

describe('withTool', () => {
  it('adds a call, then changes its state', () => {
    let item: ChatItem = { role: 'assistant', text: '', at: '' };
    item = withTool(item, { id: 'a', name: 'search', sentence: 'Search for “leave”', state: 'running' });
    item = withTool(item, { id: 'a', name: 'search', sentence: 'Search for “leave”', state: 'done' });
    expect(item.tools).toEqual([{ id: 'a', name: 'search', sentence: 'Search for “leave”', state: 'done' }]);
    expect(waitingTools([withTool(item, { id: 'b', name: 'create_document', sentence: 'x', state: 'waiting', asks: true })]).map((t) => t.id)).toEqual(['b']);
  });
  it('keeps a call that waited as one the person was asked about', () => {
    let item: ChatItem = { role: 'assistant', text: '', at: '' };
    item = withTool(item, { id: 'b', name: 'share_document', sentence: 'Share', state: 'waiting', asks: true });
    // The server's event for the call once it runs says asks: false.
    item = withTool(item, { id: 'b', name: 'share_document', sentence: 'Share', state: 'done', asks: false });
    expect(item.tools?.[0]).toMatchObject({ state: 'done', asks: true });
  });
});

describe('the thread', () => {
  const at = '2026-11-17T10:00:00Z';
  const tool = (id: string, more: Partial<ChatTool> = {}): ChatTool => ({ id, name: 'get_document', sentence: `Read ${id}`, state: 'done', ...more });
  const items: ChatItem[] = [
    { role: 'user', text: 'Fix the leave days', at },
    { role: 'assistant', text: 'Reading it.', at, tools: [tool('r1'), tool('r2', { state: 'refused' })] },
    { role: 'assistant', text: 'I can change that.', at, tools: [tool('e1', { name: 'edit_document', state: 'waiting', asks: true })] },
    { role: 'user', text: 'And share it', at },
    { role: 'assistant', text: 'Shared.', at, tools: [tool('s1', { name: 'share_document' }), tool('r3')] },
    { role: 'user', text: 'Thanks', at },
  ];

  it('is cut where the person wrote', () => {
    expect(exchanges(items)).toEqual([{ asked: 0, from: 1, to: 3 }, { asked: 3, from: 4, to: 5 }, { asked: 5, from: 6, to: 6 }]);
    expect(exchanges([])).toEqual([]);
    // Should the chat ever write first, its items are still shown.
    expect(exchanges(items.slice(1, 3))).toEqual([{ asked: -1, from: 0, to: 2 }]);
  });

  it('tells a change the person was asked about from a step of looking up', () => {
    expect(isChange(tool('a'))).toBe(false);
    expect(isChange(tool('a', { state: 'refused' }))).toBe(false);
    expect(isChange(tool('a', { state: 'waiting', asks: true }))).toBe(true);
    expect(isChange(tool('a', { state: 'declined' }))).toBe(true);
    expect(isChange(tool('a', { changed: true }))).toBe(true);
    // Done, a share reads like a read: only what waited here is known.
    expect(isChange(tool('s1'), { s1: true })).toBe(true);
  });

  it('puts what it looked up in the trace, and no change', () => {
    const [first, second] = exchanges(items);
    expect(stepsOf(items, first).map((t) => t.id)).toEqual(['r1', 'r2']);
    expect(stepsOf(items, second).map((t) => t.id)).toEqual(['s1', 'r3']);
    expect(stepsOf(items, second, { s1: true }).map((t) => t.id)).toEqual(['r3']);
  });

  it('is working until it writes with no call after', () => {
    expect(answering([{ role: 'user', text: 'Hi', at }])).toBe(false);
    expect(answering([{ role: 'assistant', text: '', at, tools: [] }])).toBe(false);
    expect(answering([{ role: 'assistant', text: 'Reading it.', at, tools: [tool('r1', { state: 'running' })] }])).toBe(false);
    expect(answering([{ role: 'assistant', text: 'It is 24 days.', at, tools: [] }])).toBe(true);
  });

  it('says how long it worked', () => {
    expect(tookFor(200)).toBe('1s');
    expect(tookFor(12_400)).toBe('12s');
    expect(tookFor(65_000)).toBe('1m 5s');
  });
});

describe('words', () => {
  it('says how much of the budget is gone', () => {
    expect(budgetShare({ cents: 100, spent_micros: 500_000, own: false, month: '' })).toBe(0.5);
    expect(budgetShare({ cents: 0, spent_micros: 0, own: false, month: '' })).toBe(1);
  });
  it('says what is left of it, counting what was spent as the budget does', () => {
    expect(budgetLeft({ cents: 2000, spent_micros: 3_200_001, own: false, month: '' })).toBe(1679);
    expect(budgetLeft({ cents: 100, spent_micros: 2_000_000, own: false, month: '' })).toBe(0);
  });
  it('names models as people say them', () => {
    expect(modelName('anthropic/claude-sonnet-5-5')).toBe('Claude Sonnet 5.5');
    expect(modelName('gemini/gemini-3.8-flash')).toBe('Gemini 3.8 Flash');
    expect(modelName('anthropic/claude-opus-5-5')).toBe('Claude Opus 5.5');
  });
});

describe('what an answer used', () => {
  const at = '2026-11-17T10:00:00Z';
  const policy = { document_id: 'p1', address: 'wiki:hr/leave-policy', title: 'Leave policy', version: 3 };
  const report = { document_id: 'r1', address: 'raw:2026/11/q3-report', title: 'Q3 report' };
  const items: ChatItem[] = [
    { role: 'user', text: 'Does the report agree with the policy?', at },
    { role: 'assistant', text: 'Reading them.', at, tools: [
      { id: 't1', name: 'get_document', sentence: 'Read', state: 'done', page: policy },
      { id: 't2', name: 'get_document', sentence: 'Read', state: 'done', page: report },
      { id: 't3', name: 'get_document', sentence: 'Read', state: 'refused' },
    ] },
    { role: 'assistant', text: 'It agrees: see [the policy](../wiki/hr/leave-policy.md).', at, tools: [
      { id: 't4', name: 'get_document', sentence: 'Read', state: 'done', page: policy },
    ] },
    { role: 'user', text: 'Fix the policy', at },
    { role: 'assistant', text: 'Fixed.', at, tools: [
      { id: 't5', name: 'get_document', sentence: 'Read', state: 'done', page: policy },
      { id: 't6', name: 'edit_document', sentence: 'Change', state: 'done', changed: true, page: { ...policy, version: 4 } },
    ] },
  ];

  it('is told once, at the end of the turn', () => {
    expect(turnEndingAt(items, 0)).toBeNull();
    expect(turnEndingAt(items, 1)).toBeNull();
    const turn = turnEndingAt(items, 2)!;
    expect(turn.question).toBe('Does the report agree with the policy?');
    expect(turn.answer).toBe('It agrees: see [the policy](../wiki/hr/leave-policy.md).');
    expect(turn.read.map((p) => p.title)).toEqual(['Leave policy', 'Q3 report']);
    expect(turn.changed).toEqual([]);
  });

  it('counts a page read and then changed as changed', () => {
    const turn = turnEndingAt(items, 4)!;
    expect(turn.read).toEqual([]);
    expect(turn.changed.map((p) => p.version)).toEqual([4]);
  });

  it('keeps an answer as a page with its links and sources', () => {
    const turn = turnEndingAt(items, 2)!;
    expect(answerTitle(turn)).toBe('Does the report agree with the policy?');
    expect(answerTitle({ ...turn, answer: '# Leave, checked\n\nFine.' })).toBe('Leave, checked');
    expect(answerTitle({ ...turn, question: 'Summarise this page', about: 'Leave policy' })).toBe('Summarise this page: Leave policy');
    expect(answerTitle({ ...turn, question: 'Who approves leave?', about: 'Leave policy' })).toBe('Who approves leave?');
    expect(answerAsPage(turn, { space: 'output', path: 'hr', slug: 'check' })).toBe(
      'It agrees: see [the policy](../../wiki/hr/leave-policy.md).\n\n## Sources\n\n' +
      '- [Leave policy](../../wiki/hr/leave-policy.md)\n- [Q3 report](../../raw/2026/11/q3-report.md)\n',
    );
  });
});
