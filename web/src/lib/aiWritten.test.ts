import { describe, expect, it } from 'vitest';
import { proseBlocks, strandRuns } from './aiWritten';
import { renderMarkdown } from './markdown';
import type { AiWritten } from './types';

const written = (version: number, lines: { text: string; replaced?: boolean }[]): AiWritten => ({
  version, suggested_by: { name: 'Dana' }, reason: 'Why.', lines,
});

// The blocks of a page as the renderer marks them: each one's source range.
function blocksOf(content: string): { from: number; to: number }[] {
  const out: { from: number; to: number }[] = [];
  let at = 0;
  for (const part of content.split('\n\n')) {
    out.push({ from: at, to: at + part.length });
    at += part.length + 2;
  }
  return out;
}

describe('the strand margin', () => {
  const page = '# Refunds\n\nWithin the first 90 days, refund.\n\nMost requests come early.\n\nAsk in #support.';

  it('lights the blocks an accepted suggestion wrote, as one run', () => {
    const w = written(3, [{ text: 'Within the first 90 days, refund.', replaced: true }, { text: 'Most requests come early.' }]);
    const runs = strandRuns(page, blocksOf(page), [w]);
    expect(runs).toEqual([{ first: 1, last: 2, written: w, changed: true }]);
  });

  it('stops lighting a block once a person has edited it', () => {
    const w = written(3, [{ text: 'Most requests come early.' }]);
    const edited = page.replace('Most requests come early.', 'Most requests come in the first month.');
    expect(strandRuns(edited, blocksOf(edited), [w])).toEqual([]);
  });

  it('keeps runs from different suggestions apart, and gives a line to the latest', () => {
    const older = written(2, [{ text: 'Within the first 90 days, refund.' }, { text: 'Ask in #support.' }]);
    const newer = written(4, [{ text: 'Most requests come early.' }, { text: 'Ask in #support.' }]);
    const runs = strandRuns(page, blocksOf(page), [older, newer]);
    expect(runs.map((r) => [r.first, r.last, r.written.version])).toEqual([[1, 1, 2], [2, 3, 4]]);
    expect(runs[1].changed).toBe(false);
  });

  it('lights a block only when every line of it is the AI’s', () => {
    const list = '- Ask first.\n- Then refund.';
    const w = written(5, [{ text: '- Ask first.' }]);
    expect(strandRuns(list, [{ from: 0, to: list.length }], [w])).toEqual([]);
    const both = written(5, [{ text: '- Ask first.' }, { text: '- Then refund.' }]);
    expect(strandRuns(list, [{ from: 0, to: list.length }], [both])).toHaveLength(1);
  });

  it('never lights a rule or a fence alone', () => {
    const rule = '---';
    expect(strandRuns(rule, [{ from: 0, to: 3 }], [written(2, [{ text: '---' }])])).toEqual([]);
  });

  it('ends a run at a block with no place in the markdown', () => {
    const w = written(3, [{ text: 'Within the first 90 days, refund.' }, { text: 'Most requests come early.' }]);
    const [title, a, b] = blocksOf(page);
    expect(strandRuns(page, [title, a, null, b], [w]).map((r) => [r.first, r.last])).toEqual([[1, 1], [3, 3]]);
  });

  it('lights a code block whose lines an AI rewrote, though the fences were there before', () => {
    const code = '```sh\ncurl -s localhost\n```';
    const w = written(4, [{ text: 'curl -s localhost', replaced: true }]);
    expect(strandRuns(code, [{ from: 0, to: code.length }], [w])).toEqual([{ first: 0, last: 0, written: w, changed: true }]);
  });
});

describe('the reading view’s blocks, for the margin', () => {
  // happy-dom's sanitiser drops the first block's tag, which a browser
  // keeps, so the page opens with a paragraph the AI did not write and
  // runs are named by their blocks' text.
  const md = [
    'Lead.', '',
    'Para one.', '',
    '| Who | What |', '|-----|------|', '| Ana | Ops |', '',
    'Para two.', '',
    '```js', 'let a = 1;', '```', '',
    '<div>raw</div>', '',
    'Para three.', '',
  ].join('\n');
  const blocks = () => {
    const el = document.createElement('div');
    el.innerHTML = renderMarkdown(md, 'wiki:e2e/blocks').html;
    return proseBlocks(el);
  };
  const named = (runs: { first: number; last: number }[]) => {
    const all = blocks();
    const text = (i: number) => (all[i].el.matches('.code, .table-scroll') ? all[i].el.className : all[i].el.textContent!.trim());
    return runs.map((r) => [text(r.first), text(r.last)]);
  };

  it('gives a table and a code block the place of the markdown in their frame, and raw HTML none', () => {
    const got = blocks().slice(-6);
    expect(got.map((b) => b.el.tagName + (b.el.className ? `.${b.el.className}` : ''))).toEqual(['P', 'DIV.table-scroll', 'P', 'DIV.code', 'DIV', 'P']);
    expect(got.map((b) => (b.at ? md.slice(b.at.from, b.at.to).trim() : null))).toEqual([
      'Para one.', '| Who | What |\n|-----|------|\n| Ana | Ops |', 'Para two.', '```js\nlet a = 1;\n```', null, 'Para three.',
    ]);
  });

  it('keeps apart the paragraphs an AI wrote either side of a person’s table or code', () => {
    const w = written(5, [{ text: 'Para one.' }, { text: 'Para two.' }, { text: 'Para three.' }]);
    expect(named(strandRuns(md, blocks().map((b) => b.at), [w]))).toEqual([
      ['Para one.', 'Para one.'], ['Para two.', 'Para two.'], ['Para three.', 'Para three.'],
    ]);
  });

  it('lights a table and a code block an AI wrote, in their frames', () => {
    const lines = md.split('\n').filter((l) => l && l !== 'Lead.' && !l.startsWith('<div>')).map((text) => ({ text }));
    // All of it the AI's but the raw HTML, which ends the run.
    expect(named(strandRuns(md, blocks().map((b) => b.at), [written(6, lines)]))).toEqual([
      ['Para one.', 'code'], ['Para three.', 'Para three.'],
    ]);
  });
});
