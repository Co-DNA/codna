import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { ensureSyntaxTree, syntaxTree } from '@codemirror/language';
import { EditorState, type Range } from '@codemirror/state';
import type { Decoration } from '@codemirror/view';
import { GFM } from '@lezer/markdown';
import { describe, expect, it } from 'vitest';
import { decorate } from './livePreview';

function state(doc: string): EditorState {
  const s = EditorState.create({ doc, extensions: [markdown({ base: commonmarkLanguage, extensions: [GFM] })] });
  ensureSyntaxTree(s, s.doc.length, 5000);
  // ensureSyntaxTree finishes the parse, but the state keeps the tree it was
  // made with, as far as ~20 ms of parsing got (less on a busy machine): an
  // empty transaction hands on the finished one, as the editor's next would.
  return s.update({}).state;
}

function decos(doc: string, points: number[]): Range<Decoration>[] {
  const s = state(doc);
  return decorate(s, syntaxTree(s), [{ from: 0, to: s.doc.length }], points);
}

// Internals of CodeMirror's decorations, read for the test only.
const isReplace = (r: Range<Decoration>) => r.from < r.to && (r.value as unknown as { isReplace?: boolean }).isReplace === true;
const widgetText = (r: Range<Decoration>) => {
  const w = (r.value.spec as { widget?: { constructor: { name: string }; checked?: boolean } }).widget;
  if (!w) return '';
  if ('checked' in w) return w.checked ? '☑' : '☐';
  if ('kind' in w) return `[${(w as { kind: string }).kind}]`;
  return w.constructor.name === 'Bullet' ? '•' : '—';
};

/** The text as live preview shows it: hidden ranges gone, widgets as a
 *  character (• a bullet, ☐ ☑ a task, — a rule). */
function shown(doc: string, points: number[] = []): string {
  const hidden = decos(doc, points).filter(isReplace).sort((a, b) => a.from - b.from);
  let out = '';
  let at = 0;
  for (const r of hidden) {
    out += doc.slice(at, r.from) + widgetText(r);
    at = r.to;
  }
  return out + doc.slice(at);
}

function lineClasses(doc: string, points: number[] = []): string[] {
  const s = state(doc);
  const byLine = new Map<number, string>();
  for (const r of decos(doc, points)) {
    const cls = (r.value.spec as { class?: string }).class;
    if (r.from === r.to && cls && !isReplace(r)) byLine.set(s.doc.lineAt(r.from).number, cls);
  }
  return Array.from({ length: s.doc.lines }, (_, i) => byLine.get(i + 1) ?? '');
}

describe('live preview', () => {
  it('hides inline marks away from the cursor and shows them at it', () => {
    const doc = 'Some **bold**, *em*, ~~gone~~ and `code` here.';
    expect(shown(doc)).toBe('Some bold, em, gone and code here.');
    const inBold = doc.indexOf('bold');
    expect(shown(doc, [inBold])).toBe('Some **bold**, em, gone and code here.');
    // Touching the span's edge counts: typing right after it is seen to be outside.
    expect(shown(doc, [doc.indexOf('**,') + 2])).toBe('Some **bold**, em, gone and code here.');
  });

  it('shows a link as its words, and its address only from inside', () => {
    const doc = 'See [the plan](../plans/q4.md "Q4") now.';
    expect(shown(doc)).toBe('See the plan now.');
    expect(shown(doc, [doc.indexOf('plan')])).toBe(doc);
    // Just after the link, typing goes on as prose: the address stays hidden.
    expect(shown(doc, [doc.indexOf(' now')])).toBe('See the plan now.');
    // A link with nowhere to go is the text a reader sees.
    expect(shown('A [shortcut] stays.')).toBe('A [shortcut] stays.');
  });

  it('hides heading and quote marks except on the cursor’s line', () => {
    const doc = '# Title\n\n## Section ##\n\n> Quoted\n> on.\n';
    expect(shown(doc)).toBe('Title\n\nSection\n\nQuoted\non.\n');
    expect(shown(doc, [doc.indexOf('Section')])).toBe('Title\n\n## Section ##\n\nQuoted\non.\n');
    expect(lineClasses(doc).slice(0, 3)).toEqual(['cm-md-h cm-md-h1', 'cm-md-blank', 'cm-md-h cm-md-h2']);
    expect(lineClasses(doc)[4]).toBe('cm-md-quote');
  });

  it('draws bullets and checkboxes, and shows the markdown only from the marker', () => {
    const doc = '- one\n  - nested\n- [ ] todo\n- [x] done\n\n1. first\n';
    expect(shown(doc)).toBe('•one\n•nested\n•☐ todo\n•☑ done\n\n1. first\n');
    // In the item's text: the bullet stays drawn.
    expect(shown(doc, [doc.indexOf('one') + 1])).toBe(shown(doc));
    // At the marker: the markdown shows.
    expect(shown(doc, [0])).toBe('- one\n•nested\n•☐ todo\n•☑ done\n\n1. first\n');
    expect(lineClasses(doc)[1]).toContain('cm-md-li-2');
  });

  it('leaves code, tables and HTML as written', () => {
    const doc = '```js\nlet **x** = 1;\n```\n\n| a | **b** |\n|---|---|\n| 1 | 2 |\n\n<div>*raw*</div>\n';
    expect(shown(doc)).toBe(doc);
    expect(lineClasses(doc).slice(0, 3)).toEqual([
      'cm-md-code cm-md-code-first cm-md-fence',
      'cm-md-code',
      'cm-md-code cm-md-code-last cm-md-fence',
    ]);
    expect(lineClasses(doc)[4]).toBe('cm-md-table cm-md-table-head');
  });

  it('draws a rule, and shows its dashes on its line', () => {
    expect(shown('Above\n\n---\n\nBelow')).toBe('Above\n\n—\n\nBelow');
    expect(shown('Above\n\n---\n\nBelow', [8])).toBe('Above\n\n---\n\nBelow');
  });

  it('marks the gaps between blocks, but not a blank line in code or HTML', () => {
    expect(lineClasses('One.\n\nTwo.')).toEqual(['', 'cm-md-blank', '']);
    // A quote's ">" alone is the gap between its paragraphs.
    expect(lineClasses('> One.\n>\n> Two.')[1]).toBe('cm-md-quote cm-md-blank');
    expect(lineClasses('```\nlet a;\n\nlet b;\n```')[2]).not.toContain('cm-md-blank');
    // A comment runs to its end, blank lines and all; a <div> would end at one.
    expect(lineClasses('<!--\nA note.\n\nMore.\n-->\n')[2]).toBe('cm-md-html');
  });

  it('draws a callout as reading does: its kind on every line, its label for the marker', () => {
    const doc = '> [!WARNING]\n> Back up first.\n>\n> Then upgrade.';
    const classes = lineClasses(doc);
    expect(classes[0]).toBe('cm-md-callout cm-md-callout-warning cm-md-callout-first');
    expect(classes[1]).toBe('cm-md-callout cm-md-callout-warning');
    expect(classes[2]).toBe('cm-md-callout cm-md-callout-warning cm-md-blank');
    expect(classes[3]).toBe('cm-md-callout cm-md-callout-warning cm-md-callout-last');
    expect(classes.join(' ')).not.toContain('cm-md-quote');
    expect(shown(doc)).toBe('[warning]\nBack up first.\n\nThen upgrade.');
    // On the marker's line, the markdown shows, so it can be edited.
    expect(shown(doc, [3]).split('\n')[0]).toBe('> [!WARNING]');
    // As markdown.ts: only a top-level quote, and only a marker alone on its line.
    expect(lineClasses('> > [!NOTE]\n> > Nested.')[0]).not.toContain('cm-md-callout');
    expect(lineClasses('> [!NOTE] Not alone.')[0]).toBe('cm-md-quote');
    expect(lineClasses('> [!note]\n> Any case.')[0]).toContain('cm-md-callout-note');
  });

  it('hides the backslash of an escape', () => {
    expect(shown('Not \\*emphasis\\*.')).toBe('Not *emphasis*.');
  });

  // Every page of the docs, ADRs included, parsed in full: about six seconds
  // on a laptop and over a minute on a busy CI runner, where the default 5 s
  // would fail a run that found nothing wrong.
  it('never hides across a line break, never overlaps, never throws, across the docs', () => {
    const docs = join(process.cwd(), '..', 'docs');
    const files = [
      ...readdirSync(docs).filter((f) => f.endsWith('.md')).map((f) => join(docs, f)),
      ...readdirSync(join(docs, 'adr')).filter((f) => f.endsWith('.md')).map((f) => join(docs, 'adr', f)),
    ];
    for (const file of files) {
      const doc = readFileSync(file, 'utf8').replace(/\r\n?/g, '\n');
      const s = state(doc);
      for (const points of [[], [0], [Math.floor(doc.length / 3)], [Math.floor(doc.length / 2), doc.length]]) {
        const hidden = decos(doc, points).filter(isReplace).sort((a, b) => a.from - b.from);
        for (let i = 0; i < hidden.length; i++) {
          const r = hidden[i];
          expect(s.doc.lineAt(r.from).to, `${file}: a hidden range crosses a line break`).toBeGreaterThanOrEqual(r.to);
          if (i > 0) expect(r.from, `${file}: hidden ranges overlap`).toBeGreaterThanOrEqual(hidden[i - 1].to);
        }
      }
    }
  }, 180_000);
});
