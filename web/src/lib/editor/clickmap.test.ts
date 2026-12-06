import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { ensureSyntaxTree } from '@codemirror/language';
import { EditorState } from '@codemirror/state';
import { GFM } from '@lezer/markdown';
import { describe, expect, it } from 'vitest';
import type { TextAnchor } from './anchor';
import { project, resolveAnchor, visibleStart } from './clickmap';

function state(doc: string): EditorState {
  const s = EditorState.create({ doc, extensions: [markdown({ base: commonmarkLanguage, extensions: [GFM] })] });
  ensureSyntaxTree(s, s.doc.length, 5000);
  // ensureSyntaxTree finishes the parse, but the state keeps the tree it was
  // made with, as far as ~20 ms of parsing got (less on a busy machine): an
  // empty transaction hands on the finished one, as the editor's next would.
  return s.update({}).state;
}

/** A click as anchor.ts records one, in a block that is the whole text:
 *  `seen` is what the reader sees, `|` where they clicked. */
function click(seen: string, block: { from: number; to: number } | null = null): TextAnchor {
  const [beforeRaw, afterRaw] = seen.split('|');
  const before = beforeRaw.replace(/\s+/g, '');
  const after = afterRaw.replace(/\s+/g, '');
  return {
    block,
    before: before.slice(-32),
    after: after.slice(0, 32),
    ratio: before.length / (before.length + after.length),
    joined: /\S$/.test(beforeRaw),
    top: 0,
  };
}

/** The markdown with `|` where the cursor lands. */
function landing(doc: string, seen: string): string {
  const s = state(doc);
  const at = resolveAnchor(s, click(seen, { from: 0, to: doc.length }));
  return doc.slice(0, at) + '|' + doc.slice(at);
}

describe('project', () => {
  it('sees what a reader sees, without the marks', () => {
    const doc = '# Title\n\nSome **bold** and [a link](x.md "t") with `code`, \\*not\\* em.\n\n- [ ] task\n> quote';
    expect(project(state(doc), 0, doc.length).text).toBe('TitleSomeboldandalinkwithcode,*not*em.taskquote');
  });

  it('decodes entities and knows where each character ends', () => {
    const doc = 'Tom &amp; Jerry';
    const p = project(state(doc), 0, doc.length);
    expect(p.text).toBe('Tom&Jerry');
    const amp = p.text.indexOf('&');
    expect(doc.slice(p.pos[amp], p.end[amp])).toBe('&amp;');
  });
});

describe('resolveAnchor', () => {
  it('lands on the character the reader clicked, inside the markup', () => {
    expect(landing('Some **bold** words.', 'Some bo|ld words.')).toBe('Some **bo|ld** words.');
    expect(landing('Some **bold** words.', 'Some bold| words.')).toBe('Some **bold|** words.');
    expect(landing('Some **bold** words.', 'Some |bold words.')).toBe('Some **|bold** words.');
    expect(landing('Read [the plan](../p.md) now.', 'Read the pl|an now.')).toBe('Read [the pl|an](../p.md) now.');
  });

  it('skips a heading’s, a list’s and a quote’s markers', () => {
    expect(landing('## A section', 'A sec|tion')).toBe('## A sec|tion');
    expect(landing('- [x] Done it', 'Done| it')).toBe('- [x] Done| it');
    expect(landing('> To be quoted', '|To be quoted')).toBe('> |To be quoted');
  });

  it('takes the occurrence nearest where the click was, for a repeated phrase', () => {
    const doc = 'one two three one two three';
    expect(landing(doc, 'one two three one tw|o three')).toBe('one two three one tw|o three');
    expect(landing(doc, 'one tw|o three one two three')).toBe('one tw|o three one two three');
  });

  it('finds a click with whitespace laid out differently from the markdown', () => {
    const doc = 'A paragraph wrapped\nby hand, across\nthree lines.';
    expect(landing(doc, 'A paragraph wrapped by hand, ac|ross three lines.')).toBe('A paragraph wrapped\nby hand, ac|ross\nthree lines.');
  });

  it('never lands inside an entity', () => {
    expect(landing('Tom &amp; Jerry', 'Tom &| Jerry')).toBe('Tom &amp;| Jerry');
  });

  it('falls back to how far through the text the click was', () => {
    const doc = 'Nothing here matches.';
    const s = state(doc);
    const at = resolveAnchor(s, { block: null, before: 'zzz', after: 'qqq', ratio: 0.5, joined: false, top: 0 });
    expect(at).toBeGreaterThan(5);
    expect(at).toBeLessThan(15);
  });
});

describe('visibleStart', () => {
  it('starts after a heading’s, a list’s or a quote’s marker', () => {
    expect(visibleStart(state('# Title\n\nBody'))).toBe(2);
    expect(visibleStart(state('- item'))).toBe(2);
    expect(visibleStart(state('> quote'))).toBe(2);
    expect(visibleStart(state('Plain'))).toBe(0);
    expect(visibleStart(state(''))).toBe(0);
  });
});
