import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { ensureSyntaxTree, syntaxTree } from '@codemirror/language';
import { EditorState } from '@codemirror/state';
import { GFM } from '@lezer/markdown';
import { describe, expect, it } from 'vitest';
import { decorateBlocks, frontBlock, frontValues, keyPosition, startPast, titleBlock } from './blocks';
import { propertyRows } from '../properties';
import { Frontmatter, frontmatterAware, opensWithFrontmatter } from './frontmatter';
import { decorate } from './livePreview';

/** A state as the editor makes one (codemirror.ts). */
function state(doc: string): EditorState {
  const language = frontmatterAware(doc, (front) => markdown({ base: commonmarkLanguage, extensions: front ? [GFM, Frontmatter] : [GFM] }));
  const s = EditorState.create({ doc, extensions: [language] });
  ensureSyntaxTree(s, s.doc.length, 5000);
  // ensureSyntaxTree finishes the parse, but the state keeps the tree it was
  // made with, as far as ~20 ms of parsing got (less on a busy machine): an
  // empty transaction hands on the finished one, as the editor's next would.
  return s.update({}).state;
}

/** The top-level blocks, by name and the text they cover. */
function blocks(s: EditorState): string[] {
  const tree = ensureSyntaxTree(s, s.doc.length, 5000) ?? syntaxTree(s);
  const out: string[] = [];
  for (let n = tree.topNode.firstChild; n; n = n.nextSibling) out.push(`${n.name} ${JSON.stringify(s.sliceDoc(n.from, n.to))}`);
  return out;
}

/** Each line's classes from live preview, nothing being written. */
function lineClasses(doc: string): string[] {
  const s = state(doc);
  const lines: string[] = Array.from({ length: s.doc.lines }, () => '');
  for (const r of decorate(s, syntaxTree(s), [{ from: 0, to: s.doc.length }], [])) {
    const cls = (r.value.spec as { class?: string }).class;
    if (r.from === r.to && cls) lines[s.doc.lineAt(r.from).number - 1] = cls;
  }
  return lines;
}

describe('frontmatter in the editor', () => {
  it('is one block at the very top: the lines are not a rule and a heading', () => {
    expect(blocks(state('---\nowner: ops\n---\n\n# Runbook\n'))).toEqual([
      'Frontmatter "---\\nowner: ops\\n---"',
      'ATXHeading1 "# Runbook"',
    ]);
    // Its own --- lines are marked, for the parser to colour in source.
    const tree = syntaxTree(state('---\na: 1\n---\nText'));
    expect(tree.topNode.firstChild?.getChildren('FrontmatterMark').length).toBe(2);
  });

  it('is only what a save takes off: at the top, with a line to close it', () => {
    expect(opensWithFrontmatter('---\nowner: ops\n---\nText')).toBe(true);
    expect(opensWithFrontmatter('---\r\nowner: ops\r\n---  \r\n')).toBe(true);
    expect(opensWithFrontmatter('---\nText under a rule')).toBe(false);
    expect(opensWithFrontmatter('Text\n---\na: 1\n---')).toBe(false);
    expect(opensWithFrontmatter('----\na: 1\n----')).toBe(false);
    expect(blocks(state('---\nA rule, then text.\n'))).toEqual(['HorizontalRule "---"', 'Paragraph "A rule, then text."']);
    expect(blocks(state('Text\n\n---\nowner: ops\n---\n'))[0]).toBe('Paragraph "Text"');
    expect(blocks(state('---\n---\nText'))[0]).toBe('Frontmatter "---\\n---"');
  });

  it('is found as it is typed, however long it has grown', () => {
    // Typed from nothing at the top of a page that has text.
    let s = state('# Runbook\n\nSteps.\n');
    for (const insert of ['---', '\n', 'owner: ops', '\n', '---', '\n']) {
      s = s.update({ changes: { from: s.doc.toString().indexOf('# Runbook'), insert } }).state;
    }
    expect(blocks(s)[0]).toBe('Frontmatter "---\\nowner: ops\\n---"');

    // A long block whose closing line goes in last, far below the top.
    const keys = Array.from({ length: 40 }, (_, i) => `key${i}: value ${i}`).join('\n');
    s = state(`---\n${keys}\n\n# Runbook\n`);
    expect(blocks(s)[0]).toBe('HorizontalRule "---"');
    s = s.update({ changes: { from: 4 + keys.length + 1, insert: '---\n' } }).state;
    expect(blocks(s)[0]).toMatch(/^Frontmatter /);
    // And its closing line taken out again.
    s = s.update({ changes: { from: 4 + keys.length + 1, to: 4 + keys.length + 5 } }).state;
    expect(blocks(s)[0]).toBe('HorizontalRule "---"');
  });

  it('is shown as it is written, its fences faint', () => {
    const lines = lineClasses('---\nowner: ops\n\nteam: it\n---\n\nText.\n');
    expect(lines.slice(0, 5)).toEqual([
      'cm-md-front cm-md-front-fence',
      'cm-md-front',
      'cm-md-front',
      'cm-md-front',
      'cm-md-front cm-md-front-fence cm-md-front-last',
    ]);
  });

  it('stays shown above a title heading that is left out, and the cursor starts past both', () => {
    const doc = '---\nowner: ops\n---\n\n# Runbook\n\nSteps.\n';
    const s = state(doc);
    // The blank line between is the frontmatter's; the heading's starts at it.
    expect(titleBlock(s, syntaxTree(s), 'Runbook')).toEqual({ from: doc.indexOf('# Runbook'), to: doc.indexOf('Steps.') - 1 });
    expect(startPast(s, 'Runbook')).toBe(doc.indexOf('Steps.'));
    // With no title heading to leave out, past the frontmatter and the blank lines after it.
    const plain = '---\nowner: ops\n---\n\n\nSteps.\n';
    expect(startPast(state(plain), 'Runbook')).toBe(plain.indexOf('Steps.'));
    expect(startPast(state('---\nowner: ops\n---\nSteps.\n'), 'Runbook')).toBe('---\nowner: ops\n---\n'.length);
  });
});

describe('frontmatter drawn as properties in the editor', () => {
  const drawn = (doc: string, points: number[] = []) => {
    const s = state(doc);
    return decorateBlocks(s, syntaxTree(s), '', points)
      .filter((r) => (r.value.spec as { widget?: object }).widget?.constructor.name === 'FrontmatterWidget')
      .map((r) => doc.slice(r.from, r.to));
  };

  it('covers the block and the blank lines after it, but not the last line of a page', () => {
    const doc = '---\nowner: ops\n---\n\n\nSteps.\n';
    expect(drawn(doc)).toEqual(['---\nowner: ops\n---\n\n']);
    expect(frontBlock(state(doc), syntaxTree(state(doc)))?.yaml).toBe('owner: ops');
    // Nothing after it: the blank line stays, to type on.
    expect(drawn('---\nowner: ops\n---\n')).toEqual(['---\nowner: ops\n---']);
    expect(drawn('---\n---\nText')).toEqual(['---\n---']);
  });

  it('turns back into its YAML while the cursor is in it', () => {
    const doc = '---\nowner: ops\n---\n\nSteps.\n';
    expect(drawn(doc, [doc.indexOf('Steps.')])).toHaveLength(1);
    expect(drawn(doc, [doc.indexOf('ops')])).toEqual([]);
    expect(drawn(doc, [doc.indexOf('Steps.') - 1])).toEqual([]);
  });

  it('stays as written when its YAML does not read', () => {
    expect(drawn('---\nowner: [ops\n---\n\nSteps.\n')).toEqual([]);
    expect(drawn('---\n- a list\n---\n\nSteps.\n')).toEqual([]);
  });

  it('reads a block as the server writes one into the rows reading shows', () => {
    // As internal/markdown.HeaderBlock writes it, beside the JSON it keeps.
    const yaml = [
      '"on": "yes"', 'active: true', 'aliases: [x, "y"]', 'code: "007"', 'company: "[Evex](../evex.md)"',
      'count: 3', 'email: ana@example.com', 'nested:', '  city: Tbilisi', 'when: 2026-01-02',
    ].join('\n');
    const kept = {
      on: 'yes', active: true, aliases: ['x', 'y'], code: '007', company: '[Evex](../evex.md)',
      count: 3, email: 'ana@example.com', nested: { city: 'Tbilisi' }, when: '2026-01-02',
    };
    expect(frontValues(yaml)).toEqual(kept);
    expect(propertyRows(frontValues(yaml)!, 'wiki', 'wiki:people/ana')).toEqual(propertyRows(kept, 'wiki', 'wiki:people/ana'));
    expect(frontValues('')).toEqual({});
  });

  it('puts the cursor at a clicked key’s value', () => {
    const doc = '---\n"on": "yes"\nowner: ops\n---\n\nSteps.\n';
    const s = state(doc);
    expect(keyPosition(s, 0, 'owner')).toBe(doc.indexOf('ops'));
    expect(keyPosition(s, 0, 'on')).toBe(doc.indexOf('"yes"'));
    expect(keyPosition(s, 0, 'missing')).toBe(4);
  });
});

describe('a block that unfolds to more than was written', () => {
  // Each line holds ten uses of the line before: nine lines are gigabytes.
  const bomb = (lines: number) => {
    const out = ['a: &a [x, x, x, x, x, x, x, x, x, x]'];
    for (let i = 1; i < lines; i++) {
      const [prev, name] = [String.fromCharCode(96 + i), String.fromCharCode(97 + i)];
      out.push(`${name}: &${name} [${Array(10).fill(`*${prev}`).join(', ')}]`);
    }
    return out.join('\n') + '\n';
  };

  it('stays as written, and is not drawn', () => {
    const start = performance.now();
    expect(frontValues(bomb(9))).toBeNull();
    expect(frontValues(bomb(4))).toBeNull();
    // One long value used a thousand times is as much, with no nesting at all.
    expect(frontValues(`a: &a "${'x'.repeat(20_000)}"\nb: [${Array(1000).fill('*a').join(', ')}]\n`)).toBeNull();
    expect(performance.now() - start).toBeLessThan(5000);
  });

  it('draws what is only large, or deep, or uses a value twice', () => {
    const rows = Array.from({ length: 2000 }, (_, i) => `  - id: ${i}\n    tags: [a, b, {c: ${i}}]`).join('\n');
    expect((frontValues(`rows:\n${rows}\n`)!.rows as unknown[]).length).toBe(2000);
    expect(frontValues('a: {b: {c: {d: [1, [2, [3]]]}}}\n')).toEqual({ a: { b: { c: { d: [1, [2, [3]]] } } } });
    expect(frontValues('owner: &o ops\nreviewer: *o\n')).toEqual({ owner: 'ops', reviewer: 'ops' });
    expect(frontValues('title: "Q&A with *everyone*"\n')).toEqual({ title: 'Q&A with *everyone*' });
  });
});

