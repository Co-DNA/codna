import { describe, expect, it } from 'vitest';
import { mergeEdit, mergeText, type EditFields, type TextChange } from './merge';

/** The changes applied to the text they are about, last first so the
 *  offsets of the earlier ones still hold. */
function apply(text: string, changes: TextChange[]): string {
  for (const c of [...changes].reverse()) text = text.slice(0, c.from) + c.insert + text.slice(c.to);
  return text;
}

/** Merges, and checks that the changes turn this person's text into the
 *  merged one: what the editor applies has to be what is saved. */
function merged(base: string, mine: string, theirs: string): string {
  const r = mergeText(base, mine, theirs);
  if (!r.ok) throw new Error(`conflict in ${r.conflicts} place(s)`);
  expect(apply(mine.replace(/\r\n?/g, '\n'), r.changes)).toBe(r.text);
  return r.text;
}

const page = ['# Runbook', '', 'First, check the logs.', '', 'Then restart the service.', '', 'Last, tell the team.', ''].join('\n');

describe('merging two edits of a page', () => {
  it('keeps both when they changed different paragraphs', () => {
    const mine = page.replace('check the logs', 'check the error logs');
    const theirs = page.replace('tell the team', 'tell the on-call team');
    expect(merged(page, mine, theirs)).toBe(
      page.replace('check the logs', 'check the error logs').replace('tell the team', 'tell the on-call team'),
    );
  });

  it('places their change in my text, not as one sweep over everything between', () => {
    const mine = page.replace('restart the service', 'restart the web service');
    const theirs = page.replace('# Runbook', '# Runbook for ops').replace('tell the team', 'tell everyone');
    const r = mergeText(page, mine, theirs);
    expect(r.ok && r.changes.map((c) => c.insert)).toEqual(['# Runbook for ops\n', 'Last, tell everyone.\n']);
  });

  it('keeps both when they changed different words of one paragraph', () => {
    const base = 'The service restarts at night and the logs rotate weekly.\n';
    const mine = 'The service restarts at midnight and the logs rotate weekly.\n';
    const theirs = 'The service restarts at night and the logs rotate daily.\n';
    expect(merged(base, mine, theirs)).toBe('The service restarts at midnight and the logs rotate daily.\n');
  });

  it('keeps both when they changed neighbouring lines', () => {
    const base = '- one\n- two\n- three\n';
    expect(merged(base, '- one\n- 2\n- three\n', '- one\n- two\n- 3\n')).toBe('- one\n- 2\n- 3\n');
  });

  it('merges Georgian word by word too', () => {
    const base = 'სერვისი ღამით გადაიტვირთება და ჟურნალი კვირაში ერთხელ.\n';
    const mine = 'სერვისი შუაღამით გადაიტვირთება და ჟურნალი კვირაში ერთხელ.\n';
    const theirs = 'სერვისი ღამით გადაიტვირთება და ჟურნალი დღეში ერთხელ.\n';
    expect(merged(base, mine, theirs)).toBe('სერვისი შუაღამით გადაიტვირთება და ჟურნალი დღეში ერთხელ.\n');
  });

  it('is a conflict when they changed the same word differently', () => {
    const r = mergeText(page, page.replace('restart', 'reboot'), page.replace('restart', 'stop'));
    expect(r).toEqual({ ok: false, conflicts: 1 });
  });

  it('is a conflict when one deleted a paragraph the other changed', () => {
    const r = mergeText(page, page.replace('Then restart the service.\n\n', ''), page.replace('restart', 'reboot'));
    expect(r.ok).toBe(false);
  });

  it('is a conflict when both added something in the same place, unless it is the same', () => {
    expect(mergeText(page, page + 'Mine.\n', page + 'Theirs.\n').ok).toBe(false);
    expect(merged(page, page + 'Same.\n', page + 'Same.\n')).toBe(page + 'Same.\n');
  });

  it('counts each place that could not be merged', () => {
    const mine = page.replace('check', 'read').replace('tell', 'email');
    const theirs = page.replace('check', 'grep').replace('tell', 'call');
    expect(mergeText(page, mine, theirs)).toEqual({ ok: false, conflicts: 2 });
  });

  it('takes theirs as it is when I changed nothing, as changes to my text', () => {
    const theirs = page.replace('Then', 'Next');
    expect(merged(page, page, theirs)).toBe(theirs);
  });

  it('changes nothing of mine when they changed nothing, or made my very change', () => {
    const mine = page.replace('Then', 'Next');
    expect(mergeText(page, mine, page)).toEqual({ ok: true, text: mine, changes: [] });
    expect(mergeText(page, mine, mine)).toEqual({ ok: true, text: mine, changes: [] });
  });

  it('merges a page written with Windows line endings as the editor holds it', () => {
    const crlf = page.replace(/\n/g, '\r\n');
    const mine = page.replace('check the logs', 'check the error logs'); // the editor's "\n"
    const theirs = crlf.replace('tell the team', 'tell the on-call team');
    expect(merged(crlf, mine, theirs)).toBe(mine.replace('tell the team', 'tell the on-call team'));
  });

  it('copes with empty pages and a last line without its newline', () => {
    expect(merged('', 'Mine', '')).toBe('Mine');
    expect(merged('', '', 'Theirs')).toBe('Theirs');
    expect(merged('a\nb', 'A\nb', 'a\nB')).toBe('A\nB');
  });
});

describe('merging a whole edit', () => {
  const base: EditFields = { title: 'Runbook', content: page, tags: ['ops', 'old'], status: 'active' };

  it('takes each field from whichever side changed it, and tags as a set', () => {
    const mine = { ...base, content: page.replace('Then', 'Next'), tags: ['ops', 'old', 'mine'] };
    const theirs = { ...base, title: 'Ops runbook', tags: ['ops', 'theirs'], status: 'draft' as const };
    const r = mergeEdit(base, mine, theirs);
    expect(r.ok && r.fields).toEqual({
      title: 'Ops runbook', content: page.replace('Then', 'Next'), tags: ['ops', 'mine', 'theirs'], status: 'draft',
    });
  });

  it('says which fields could not be merged', () => {
    const mine = { ...base, title: 'Mine', status: 'archived' as const, content: page.replace('restart', 'reboot') };
    const theirs = { ...base, title: 'Theirs', status: 'archived' as const, content: page.replace('restart', 'stop') };
    expect(mergeEdit(base, mine, theirs)).toEqual({ ok: false, title: true, status: false, content: 1 });
  });
});
