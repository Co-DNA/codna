import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { ensureSyntaxTree } from '@codemirror/language';
import { EditorState } from '@codemirror/state';
import { GFM } from '@lezer/markdown';
import { describe, expect, it } from 'vitest';
import { minimalChange } from './diff';
import { inLiteral } from './syntax';

function state(doc: string): EditorState {
  const s = EditorState.create({ doc, extensions: [markdown({ base: commonmarkLanguage, extensions: [GFM] })] });
  ensureSyntaxTree(s, s.doc.length, 1000);
  // ensureSyntaxTree finishes the parse, but the state keeps the tree it was
  // made with, as far as ~20 ms of parsing got (less on a busy machine): an
  // empty transaction hands on the finished one, as the editor's next would.
  return s.update({}).state;
}

/** The position just after the first occurrence of `marker`. */
const after = (doc: string, marker: string) => doc.indexOf(marker) + marker.length;

describe('inLiteral', () => {
  it('knows code, HTML and addresses from prose', () => {
    const doc = 'Plain [ text.\n\nSome `code [` here.\n\n```toml\n[[bin\n```\n\n<div>[</div>\n\nSee <https://x.test/[a>.\n';
    const s = state(doc);
    expect(inLiteral(s, after(doc, 'Plain ['))).toBe(false);
    expect(inLiteral(s, after(doc, '`code ['))).toBe(true);
    expect(inLiteral(s, after(doc, '[[bin'))).toBe(true);
    expect(inLiteral(s, after(doc, '<div>['))).toBe(true);
    expect(inLiteral(s, after(doc, 'x.test/['))).toBe(true);
  });
});

describe('minimalChange', () => {
  it('is nothing for the same text', () => {
    expect(minimalChange('same', 'same')).toBeNull();
  });

  it('changes only the part that differs', () => {
    expect(minimalChange('The cat sat.', 'The black cat sat.')).toEqual({ from: 4, to: 4, insert: 'black ' });
    expect(minimalChange('Remove this word.', 'Remove word.')).toEqual({ from: 7, to: 12, insert: '' });
    expect(minimalChange('abc', 'xyz')).toEqual({ from: 0, to: 3, insert: 'xyz' });
  });

  it('applied to the old text, always gives the new', () => {
    const pairs = [
      ['', 'new'], ['old', ''], ['aaaa', 'aa'], ['aa', 'aaaa'], ['abab', 'ab'],
      ['line one\nline two\n', 'line one\nline 2\n'], ['ცოდნა', 'ცოდნა და მეტი'], ['😀x', '😃x'],
    ];
    for (const [prev, next] of pairs) {
      const c = minimalChange(prev, next)!;
      expect(prev.slice(0, c.from) + c.insert + prev.slice(c.to)).toBe(next);
    }
  });
});
