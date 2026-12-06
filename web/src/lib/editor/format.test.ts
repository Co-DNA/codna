import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { ensureSyntaxTree } from '@codemirror/language';
import { EditorSelection, EditorState, type StateCommand } from '@codemirror/state';
import { GFM } from '@lezer/markdown';
import { describe, expect, it } from 'vitest';
import { indentListItem, outdentListItem, setHeading, toggleInline, toggleInlineCode } from './format';

/** Text with the selection written in: [ and ] around it, or | for a cursor. */
function state(marked: string): EditorState {
  let anchor = marked.indexOf('[');
  let head: number;
  let doc: string;
  if (anchor >= 0) {
    head = marked.indexOf(']') - 1;
    doc = marked.replace('[', '').replace(']', '');
  } else {
    anchor = head = marked.indexOf('|');
    doc = marked.replace('|', '');
  }
  const s = EditorState.create({
    doc,
    selection: EditorSelection.range(anchor, head),
    extensions: [markdown({ base: commonmarkLanguage, extensions: [GFM] })],
  });
  ensureSyntaxTree(s, s.doc.length, 5000);
  // ensureSyntaxTree finishes the parse, but the state keeps the tree it was
  // made with, as far as ~20 ms of parsing got (less on a busy machine): an
  // empty transaction hands on the finished one, as the editor's next would.
  return s.update({}).state;
}

function show(s: EditorState): string {
  const r = s.selection.main;
  const doc = s.doc.toString();
  return r.empty ? doc.slice(0, r.head) + '|' + doc.slice(r.head) : doc.slice(0, r.from) + '[' + doc.slice(r.from, r.to) + ']' + doc.slice(r.to);
}

function run(command: StateCommand, marked: string): { out: string; handled: boolean } {
  let s = state(marked);
  const handled = command({ state: s, dispatch: (tr) => (s = tr.state) });
  return { out: show(s), handled };
}
const apply = (command: StateCommand, marked: string) => run(command, marked).out;

const bold = toggleInline('StrongEmphasis');
const italic = toggleInline('Emphasis');
const strike = toggleInline('Strikethrough');

describe('toggleInline', () => {
  it('wraps the selection, keeping it selected', () => {
    expect(apply(bold, 'Make [this] bold.')).toBe('Make **[this]** bold.');
    expect(apply(italic, 'Make [this] slanted.')).toBe('Make *[this]* slanted.');
    expect(apply(strike, 'Strike [this] out.')).toBe('Strike ~~[this]~~ out.');
  });

  it('round-trips byte for byte', () => {
    const once = apply(bold, 'Make [this] bold.');
    expect(once).toBe('Make **[this]** bold.');
    expect(apply(bold, once)).toBe('Make [this] bold.');
  });

  it('leaves surrounding spaces outside the marks', () => {
    expect(apply(bold, 'Make[ this ]bold.')).toBe('Make **[this]** bold.');
  });

  it('takes the word at the cursor, or opens a pair to type in', () => {
    expect(apply(bold, 'Make th|is bold.')).toBe('Make **[this]** bold.');
    expect(apply(bold, 'Here: | ')).toBe('Here: **|** ');
  });

  it('unbolds a cursor inside bold', () => {
    expect(apply(bold, 'Some **bo|ld** text.')).toBe('Some bo|ld text.');
  });

  it('unbolds part of a bold span: the start, the end, or the middle', () => {
    expect(apply(bold, 'A **[bo]ld** word.')).toBe('A [bo]**ld** word.');
    expect(apply(bold, 'A **bo[ld]** word.')).toBe('A **bo**[ld] word.');
    expect(apply(bold, 'A **b[ol]d** word.')).toBe('A **b**[ol]**d** word.');
  });

  it('merges bold it overlaps, never nesting it', () => {
    expect(apply(bold, '[One **two**] three.')).toBe('**[One two]** three.');
    expect(apply(bold, '**One t[wo** three].')).toBe('**One t[wo three]**.');
  });

  it('does nothing inside code, but takes the key', () => {
    expect(run(bold, 'Some `co[d]e` here.')).toEqual({ out: 'Some `co[d]e` here.', handled: true });
  });
});

describe('toggleInlineCode', () => {
  it('wraps, with a fence longer than any backticks inside', () => {
    expect(apply(toggleInlineCode, 'Run [make test] now.')).toBe('Run `[make test]` now.');
    expect(apply(toggleInlineCode, 'Type [a`b] here.')).toBe('Type ``[a`b]`` here.');
    expect(apply(toggleInlineCode, 'Type [`x] here.')).toBe('Type `` [`x] `` here.');
  });

  it('unwraps a cursor inside code', () => {
    expect(apply(toggleInlineCode, 'Run `make| test` now.')).toBe('Run make| test now.');
  });
});

describe('setHeading', () => {
  it('makes a line a heading, changes its level, and toggles it off', () => {
    expect(apply(setHeading(2), 'A tit|le')).toBe('## A tit|le');
    expect(apply(setHeading(1), '## A tit|le')).toBe('# A tit|le');
    expect(apply(setHeading(2), '## A tit|le')).toBe('A tit|le');
    expect(apply(setHeading(0), '### A tit|le')).toBe('A tit|le');
  });

  it('keeps a quote’s marker in front, and leaves list items and code alone', () => {
    expect(apply(setHeading(3), '> Quo|ted')).toBe('> ### Quo|ted');
    expect(apply(setHeading(2), '- an ite|m')).toBe('- an ite|m');
  });
});

describe('list indentation', () => {
  it('moves an item, with what it holds, under the one above', () => {
    expect(apply(indentListItem, '- one\n- tw|o\n  - nested\n- three')).toBe('- one\n  - tw|o\n    - nested\n- three');
    expect(apply(indentListItem, '1. one\n2. tw|o')).toBe('1. one\n   2. tw|o');
  });

  it('cannot move the first item, but keeps Tab in the list', () => {
    expect(run(indentListItem, '- o|ne\n- two')).toEqual({ out: '- o|ne\n- two', handled: true });
  });

  it('lets Tab leave the editor outside a list', () => {
    expect(run(indentListItem, 'Just te|xt.').handled).toBe(false);
  });

  it('moves an item back out a level', () => {
    expect(apply(outdentListItem, '- one\n  - tw|o\n- three')).toBe('- one\n- tw|o\n- three');
    expect(run(outdentListItem, '- o|ne').out).toBe('- o|ne');
  });
});
