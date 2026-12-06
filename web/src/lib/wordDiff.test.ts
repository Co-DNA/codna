import { describe, expect, it } from 'vitest';
import { diffWords, tokens, wordDiff } from './wordDiff';

const text = (pieces: { kind: string; text: string }[]) =>
  pieces.map((p) => (p.kind === 'same' ? p.text : p.kind === 'del' ? `[-${p.text}-]` : `{+${p.text}+}`)).join('');

describe('the word diff', () => {
  it('splits words, spaces and marks, in any script', () => {
    expect(tokens('Step 2.')).toEqual(['Step', ' ', '2', '.']);
    expect(tokens("don't first-day")).toEqual(["don't", ' ', 'first-day']);
    expect(tokens('ნაბიჯი ორი')).toEqual(['ნაბიჯი', ' ', 'ორი']);
  });

  it('marks a replaced phrase as one phrase out and one in', () => {
    const got = diffWords('Within the first three months, refund.', 'Within the first 90 days, refund.');
    expect(text(got)).toBe('Within the first [-three months-]{+90 days+}, refund.');
  });

  it('marks what was only added, or only taken out', () => {
    expect(text(diffWords('Step one.', 'Step one, done carefully.'))).toBe('Step one{+, done carefully+}.');
    expect(text(diffWords('Ask early, please.', 'Ask early.'))).toBe('Ask early[-, please-].');
    expect(text(diffWords('', 'New.'))).toBe('{+New.+}');
  });

  it('reads a unified diff as the paragraphs it changes, under their heading', () => {
    const unified = [
      '@@ -1,5 +1,5 @@',
      ' # Refunds',
      ' ',
      ' ## Annual plans',
      ' ',
      '-Within the first three months, refund the unused months.',
      '+Within the first 90 days, refund the unused months.',
      ' ',
    ].join('\n');
    const blocks = wordDiff(unified);
    expect(blocks).toHaveLength(1);
    expect(blocks[0].heading).toBe('Annual plans');
    expect(text(blocks[0].pieces)).toBe('Within the first [-three months-]{+90 days+}, refund the unused months.');
  });

  it('keeps a new paragraph whole, and drops the blank lines around it', () => {
    const blocks = wordDiff(['@@ -1,2 +1,4 @@', ' One.', '+', '+Two.', ' '].join('\n'));
    expect(blocks.map((b) => text(b.pieces))).toEqual(['{+Two.+}']);
    expect(blocks[0].heading).toBeUndefined();
  });

  it('names no heading for a change to a heading', () => {
    const blocks = wordDiff(['@@ -1 +1 @@', '-## Old name', '+## New name'].join('\n'));
    expect(blocks[0].heading).toBeUndefined();
    expect(text(blocks[0].pieces)).toBe('## [-Old-]{+New+} name');
  });

  it('reads lines starting with --- or +++ inside a hunk as the page’s own', () => {
    // A rule taken out, a "-- comment" taken out, and an "++i;" put in: only
    // the two lines before the first @@ are the diff's header.
    const unified = [
      '--- before',
      '+++ after',
      '@@ -1,5 +1,4 @@',
      ' Intro.',
      '----',
      ' ',
      '--- do not run in production',
      '+++i;',
      ' Outro.',
    ].join('\n');
    expect(wordDiff(unified).map((b) => b.pieces)).toEqual([
      [{ kind: 'del', text: '---' }],
      [{ kind: 'del', text: '-- do not run in production' }, { kind: 'add', text: '++i;' }],
    ]);
    // A removed rule on its own, with no header at all.
    expect(wordDiff(['@@ -1,3 +1,2 @@', ' Intro.', '----', ' Outro.'].join('\n')).map((b) => b.pieces)).toEqual([
      [{ kind: 'del', text: '---' }],
    ]);
  });

  it('still leaves out the header before the first hunk', () => {
    const blocks = wordDiff(['--- before', '+++ after', '@@ -1 +1 @@', '-Old.', '+New.'].join('\n'));
    expect(blocks.map((b) => text(b.pieces))).toEqual(['[-Old-]{+New+}.']);
  });
});
