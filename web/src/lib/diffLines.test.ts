import { describe, expect, it } from 'vitest';
import { createTwoFilesPatch } from 'diff';
import { diffLines } from './diffLines';

const kinds = (unified: string) => diffLines(unified).map((l) => `${l.kind} ${l.text}`);

describe('the lines of a unified diff', () => {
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
    expect(kinds(unified)).toEqual([
      'head --- before',
      'head +++ after',
      'hunk @@ -1,5 +1,4 @@',
      'same  Intro.',
      'del ----',
      'same  ',
      'del --- do not run in production',
      'add +++i;',
      'same  Outro.',
    ]);
  });

  it('colours the lines of the conflict panel’s patch', () => {
    // What ConflictPanel shows: theirs has a rule and a "-- comment" that
    // mine lacks, and mine adds "++i;".
    const theirs = 'Intro.\n\n---\n\n-- do not run in production\nOutro.\n';
    const mine = 'Intro.\n\n\n++i;\nOutro.\n';
    const lines = diffLines(createTwoFilesPatch('v3 (theirs)', 'mine', theirs, mine, '', '', { context: 3 }));
    const kindOf = (text: string) => lines.find((l) => l.text === text)?.kind;
    expect(kindOf('----')).toBe('del');
    expect(kindOf('--- do not run in production')).toBe('del');
    expect(kindOf('+++i;')).toBe('add');
    // The patch's own header stays a header.
    expect(lines.filter((l) => l.kind === 'head').map((l) => l.text.split('\t')[0])).toEqual([
      '===================================================================',
      '--- v3 (theirs)',
      '+++ mine',
    ]);
  });

  it('treats a later hunk the same as the first', () => {
    const unified = ['--- a', '+++ b', '@@ -1 +1 @@', '-Old.', '+New.', '@@ -9 +9 @@', '----', '++++'].join('\n');
    expect(diffLines(unified).map((l) => l.kind)).toEqual(['head', 'head', 'hunk', 'del', 'add', 'hunk', 'del', 'add']);
  });
});
