import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { ensureSyntaxTree } from '@codemirror/language';
import { EditorSelection, EditorState, type TransactionSpec } from '@codemirror/state';
import type { EditorView } from '@codemirror/view';
import { GFM } from '@lezer/markdown';
import { describe, expect, it } from 'vitest';
import { rank, slashMenu } from './slash';

/** Text with the cursor at |, after a "/query" ending there. */
function view(marked: string, onLink?: () => void, onImage?: () => void) {
  const at = marked.indexOf('|');
  let state = EditorState.create({
    doc: marked.replace('|', ''),
    selection: EditorSelection.cursor(at),
    extensions: [markdown({ base: commonmarkLanguage, extensions: [GFM] }), slashMenu({ onLink, onImage })],
  });
  ensureSyntaxTree(state, state.doc.length, 5000);
  const fake = {
    get state() { return state; },
    dispatch(spec: TransactionSpec) { state = state.update(spec).state; },
  };
  return fake as unknown as EditorView & { state: EditorState };
}

function choose(marked: string, label: string, onLink?: () => void, onImage?: () => void): string {
  const v = view(marked, onLink, onImage);
  const to = v.state.selection.main.head;
  const from = v.state.sliceDoc(0, to).lastIndexOf('/');
  const command = rank(v.state.sliceDoc(from + 1, to)).find((c) => c.label === label);
  if (!command) throw new Error(`${label} is not offered`);
  command.apply(v, from, to);
  const r = v.state.selection.main;
  const doc = v.state.doc.toString();
  return r.empty ? doc.slice(0, r.head) + '|' + doc.slice(r.head) : doc.slice(0, r.from) + '[' + doc.slice(r.from, r.to) + ']' + doc.slice(r.to);
}

describe('rank', () => {
  it('offers everything for a bare slash, and narrows as one types', () => {
    expect(rank('').length).toBe(12);
    expect(rank('h2')[0].label).toBe('Heading 2');
    expect(rank('to')[0].label).toBe('To-do');
    expect(rank('div')[0].label).toBe('Divider');
    expect(rank('hr')[0].label).toBe('Divider');
    expect(rank('li').map((c) => c.label)).toEqual(['Link to a page', 'Bulleted list', 'Numbered list', 'Divider']);
    expect(rank('zzz')).toEqual([]);
    for (const q of ['im', 'screenshot', 'pdf', 'photo']) expect(rank(q)[0].label, q).toBe('Image');
  });
});

describe('commands', () => {
  it('turn the line into the block, and take the query away', () => {
    expect(choose('/h2|', 'Heading 2')).toBe('## |');
    expect(choose('Some words /h1|', 'Heading 1')).toBe('# Some words |');
    expect(choose('/todo|', 'To-do')).toBe('- [ ] |');
    expect(choose('/quote|', 'Quote')).toBe('> |');
  });

  it('replace a block’s marker, and keep a quote around it', () => {
    expect(choose('- item /h3|', 'Heading 3')).toBe('### item |');
    expect(choose('> quoted /h2|', 'Heading 2')).toBe('> ## quoted |');
  });

  it('number on from the item above', () => {
    expect(choose('1. one\n/ol|', 'Numbered list')).toBe('1. one\n2. |');
    expect(choose('/ol|', 'Numbered list')).toBe('1. |');
  });

  it('open a code block with the cursor inside it', () => {
    expect(choose('/code|', 'Code block')).toBe('```\n|\n```');
    expect(choose('Words /code|', 'Code block')).toBe('Words \n\n```\n|\n```');
  });

  it('insert a table with its first heading selected', () => {
    expect(choose('/table|', 'Table')).toBe('| [Column 1] | Column 2 |\n| --- | --- |\n|  |  |');
  });

  it('keep a divider from turning the prose above into a heading', () => {
    expect(choose('A paragraph.\n/hr|', 'Divider')).toBe('A paragraph.\n\n---\n|');
    expect(choose('A paragraph.\n\n/hr|', 'Divider')).toBe('A paragraph.\n\n---\n|');
  });

  it('ask for an image where the query was', () => {
    let asked = false;
    expect(choose('Here: /image|', 'Image', undefined, () => (asked = true))).toBe('Here: |');
    expect(asked).toBe(true);
  });

  it('link to a page through the picker', () => {
    let asked = false;
    expect(choose('See /link|', 'Link to a page', () => (asked = true))).toBe('See |');
    expect(asked).toBe(true);
  });
});
