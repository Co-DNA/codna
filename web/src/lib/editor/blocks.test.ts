import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { ensureSyntaxTree, syntaxTree } from '@codemirror/language';
import { EditorState, type Range } from '@codemirror/state';
import type { Decoration } from '@codemirror/view';
import { GFM } from '@lezer/markdown';
import { describe, expect, it } from 'vitest';
import { decorateBlocks, softBreaks, startPast, titleBlock } from './blocks';
import { decorate } from './livePreview';

function state(doc: string): EditorState {
  const s = EditorState.create({ doc, extensions: [markdown({ base: commonmarkLanguage, extensions: [GFM] })] });
  ensureSyntaxTree(s, s.doc.length, 5000);
  // ensureSyntaxTree finishes the parse, but the state keeps the tree it was
  // made with, as far as ~20 ms of parsing got (less on a busy machine): an
  // empty transaction hands on the finished one, as the editor's next would.
  return s.update({}).state;
}

const blocks = (doc: string, title = '', points: number[] = []): Range<Decoration>[] => {
  const s = state(doc);
  return decorateBlocks(s, syntaxTree(s), title, points);
};

// Internals of CodeMirror's decorations, read for the test only.
const isBlock = (r: Range<Decoration>) => (r.value as unknown as { block?: boolean }).block === true;
const widgetName = (r: Range<Decoration>) =>
  (r.value.spec as { widget?: { constructor: { name: string } } }).widget?.constructor.name ?? '';

/** The text as the block layer shows it: hidden blocks gone, a drawn table
 *  as [table], a drawn diagram as [diagram], a joined line break as a
 *  space. */
function shown(doc: string, title = '', points: number[] = []): string {
  const ranges = blocks(doc, title, points).sort((a, b) => a.from - b.from);
  let out = '';
  let at = 0;
  for (const r of ranges) {
    const name = widgetName(r);
    out += doc.slice(at, r.from) + (name === 'TableWidget' ? '[table]' : name === 'DiagramWidget' ? '[diagram]' : name === 'Space' ? ' ' : '');
    at = r.to;
  }
  return out + doc.slice(at);
}

describe('live preview blocks', () => {
  it('leaves out an opening heading that repeats the title, with the blank lines after it', () => {
    const doc = '# Team rituals\n\nWeekly demo.\n';
    expect(shown(doc, 'Team rituals')).toBe('\nWeekly demo.\n');
    // Compared as an address is: punctuation and case do not matter.
    expect(shown('# CoDNA: Overview\n\nText.', 'codna overview')).toBe('\nText.');
    // A heading that says more, a different title, or no title: shown.
    expect(shown(doc, 'Rituals')).toBe(doc);
    expect(shown(doc)).toBe(doc);
    // Nothing after it: an empty page would leave nowhere to type.
    expect(titleBlock(state('# Team rituals\n'), syntaxTree(state('# Team rituals\n')), 'Team rituals')).toBeNull();
    // With the cursor in it, it shows, so it can be edited.
    expect(shown(doc, 'Team rituals', [3])).toBe(doc);
  });

  it('starts the cursor past a hidden title heading', () => {
    const s = state('# Team rituals\n\nWeekly demo.\n');
    expect(startPast(s, 'Team rituals')).toBe('# Team rituals\n\n'.length);
    expect(startPast(s, 'Something else')).toBe(0);
  });

  it('draws a table until the cursor is in it', () => {
    const doc = 'Before.\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nAfter.\n';
    expect(shown(doc)).toBe('Before.\n\n[table]\n\nAfter.\n');
    expect(shown(doc, '', [doc.indexOf('| 1')])).toBe(doc);
    expect(blocks(doc).filter(isBlock)).toHaveLength(1);
  });

  it('draws a mermaid block until the cursor is in it, and keeps the drawing under its text then', () => {
    const doc = 'Before.\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\n```js\nlet a;\n```\n\nAfter.\n';
    expect(shown(doc)).toBe('Before.\n\n[diagram]\n\n```js\nlet a;\n```\n\nAfter.\n');
    const drawn = blocks(doc).find((r) => widgetName(r) === 'DiagramWidget')!;
    expect(isBlock(drawn)).toBe(true);
    expect(doc.slice(drawn.from, drawn.to)).toBe('```mermaid\nflowchart LR\n  A --> B\n```');
    expect((drawn.value.spec.widget as { source: string }).source).toBe('flowchart LR\n  A --> B');

    // The cursor in it: its text, and the drawing after its last line.
    const inside = blocks(doc, '', [doc.indexOf('A -->')]).filter((r) => widgetName(r) === 'DiagramWidget');
    expect(inside).toHaveLength(1);
    const end = doc.indexOf('```\n\n```js') + 3;
    expect([inside[0].from, inside[0].to]).toEqual([end, end]);
    expect((inside[0].value.spec.widget as { editing: boolean }).editing).toBe(true);
    expect(shown(doc, '', [doc.indexOf('A -->')])).toBe(`${doc.slice(0, end)}[diagram]${doc.slice(end)}`);
  });

  it('leaves a mermaid block in a list item as its text', () => {
    const doc = '- An item\n\n  ```mermaid\n  pie\n  ```\n';
    expect(shown(doc)).toBe(doc);
  });

  it('joins a paragraph’s soft line breaks, and keeps hard ones', () => {
    const doc = 'One line\nand the next,\n  indented.\n\nHard  \nbreak, and\\\nanother.\n';
    expect(shown(doc)).toBe('One line and the next, indented.\n\nHard  \nbreak, and\\\nanother.\n');
  });

  it('joins lines of a list item, but not of a quote, code or a table', () => {
    const doc = '- an item\n  wrapped\n- next\n\n> quoted\n> lines\n\n```\ncode\nlines\n```\n';
    expect(shown(doc)).toBe('- an item wrapped\n- next\n\n> quoted\n> lines\n\n```\ncode\nlines\n```\n');
  });

  it('finds where the soft breaks are, trailing spaces and indentation included', () => {
    const s = state('a \n   b\n');
    expect(softBreaks(s, syntaxTree(s))).toEqual([{ from: 1, to: 6 }]);
  });

  // Every page of the docs, ADRs included, parsed in full: about six seconds
  // on a laptop and over a minute on a busy CI runner, where the default 5 s
  // would fail a run that found nothing wrong.
  it('never overlaps the inline preview’s hidden ranges, across the docs', () => {
    const docs = join(process.cwd(), '..', 'docs');
    const files = [
      ...readdirSync(docs).filter((f) => f.endsWith('.md')).map((f) => join(docs, f)),
      ...readdirSync(join(docs, 'adr')).filter((f) => f.endsWith('.md')).map((f) => join(docs, 'adr', f)),
    ];
    for (const file of files) {
      const doc = readFileSync(file, 'utf8').replace(/\r\n?/g, '\n');
      const s = state(doc);
      const tree = syntaxTree(s);
      const title = (doc.match(/^# (.*)$/m) ?? [])[1] ?? '';
      for (const points of [[], [Math.floor(doc.length / 2)]]) {
        const outer = decorateBlocks(s, tree, title, points).filter((r) => r.from < r.to);
        const inner = decorate(s, tree, [{ from: 0, to: s.doc.length }], points).filter((r) => r.from < r.to && (r.value as unknown as { isReplace?: boolean }).isReplace);
        for (const a of outer) {
          for (const b of inner) {
            const nested = (b.from >= a.from && b.to <= a.to) || (a.from >= b.from && a.to <= b.to);
            const apart = b.to <= a.from || b.from >= a.to;
            expect(nested || apart, `${file}: ${a.from}-${a.to} crosses ${b.from}-${b.to}`).toBe(true);
          }
        }
        // And the block layer's own ranges never overlap one another.
        const sorted = [...outer].sort((x, y) => x.from - y.from);
        for (let i = 1; i < sorted.length; i++) expect(sorted[i].from).toBeGreaterThanOrEqual(sorted[i - 1].to);
      }
    }
  }, 180_000);
});
