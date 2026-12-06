import { describe, expect, it } from 'vitest';
import { renderMarkdown } from './markdown';
import { cellText, compareCells, mountSheets, numericColumn, PAGE_ROWS, readSheet, visibleRows } from './sheet';

const fence = (name: string, value: unknown) => '```json ' + name + '\n' + JSON.stringify(value) + '\n```\n';

describe('readSheet', () => {
  it('reads rows, with every key in the order it first appears', () => {
    const sheet = readSheet(JSON.stringify([{ a: 1, b: 'x' }, { c: true, a: 2 }]));
    expect(sheet).toEqual({ columns: ['a', 'b', 'c'], rows: [[1, 'x', null], [2, null, true]] });
  });

  it('is not a sheet when a value is not a string, number, boolean or null', () => {
    expect(readSheet(JSON.stringify([{ a: [1] }]))).toBeNull();
    expect(readSheet(JSON.stringify([{ a: { b: 1 } }]))).toBeNull();
  });

  it('is not a sheet when it is not an array of objects', () => {
    for (const value of ['[]', '{"a":1}', '[1,2]', '[[1]]', '[null]', 'not json', '"x"']) {
      expect(readSheet(value), value).toBeNull();
    }
  });

  it('is not a sheet past the most columns', () => {
    const wide = Object.fromEntries(Array.from({ length: 501 }, (_, i) => [`c${i}`, i]));
    expect(readSheet(JSON.stringify([wide]))).toBeNull();
  });
});

describe('cells', () => {
  it('reads null as empty and numbers as written', () => {
    expect(cellText(null)).toBe('');
    expect(cellText(false)).toBe('false');
    expect(cellText(0.1)).toBe('0.1');
  });

  it('sorts numbers as numbers, text as people read it, empty last', () => {
    expect([10, 2, null, 1].sort(compareCells)).toEqual([1, 2, 10, null]);
    expect(['item 10', 'item 2', '', 'Item 1'].sort(compareCells)).toEqual(['Item 1', 'item 2', 'item 10', '']);
  });

  it('knows a column of numbers', () => {
    const sheet = readSheet(JSON.stringify([{ n: 1, t: 'a' }, { n: null, t: 2 }]))!;
    expect(numericColumn(sheet, 0)).toBe(true);
    expect(numericColumn(sheet, 1)).toBe(false);
  });
});

describe('visibleRows', () => {
  const sheet = readSheet(JSON.stringify([
    { name: 'Tbilisi', people: 1200 },
    { name: 'Batumi', people: null },
    { name: 'Kutaisi', people: 130 },
  ]))!;

  it('keeps the page order without a sort or a filter', () => {
    expect(visibleRows(sheet, '', null)).toEqual([0, 1, 2]);
  });

  it('filters on any cell, in any case', () => {
    expect(visibleRows(sheet, 'bAt', null)).toEqual([1]);
    expect(visibleRows(sheet, '130', null)).toEqual([2]);
  });

  it('sorts either way with empty cells last', () => {
    expect(visibleRows(sheet, '', { column: 1, descending: false })).toEqual([2, 0, 1]);
    expect(visibleRows(sheet, '', { column: 1, descending: true })).toEqual([0, 2, 1]);
  });
});

describe('rendering', () => {
  it('draws a dataset of rows as a sheet, and others as JSON', () => {
    const body = '# Figures\n\n## Data\n\n' + fence('regions', [{ a: 1 }]) + '\n### notes\n\n' + fence('settings', { a: 1 });
    const out = renderMarkdown(body, 'output:figures');
    expect(out.sheets).toBe(1);
    const doc = new DOMParser().parseFromString(out.html, 'text/html');
    const figure = doc.querySelector('figure.sheet')!;
    expect(figure.getAttribute('data-sheet')).toBe('regions');
    expect(figure.querySelector('.sheet-size')!.textContent).toBe('1 row · 1 column');
    expect(figure.querySelector('pre.sheet-json')!.textContent).toContain('"a":1');
    expect(doc.querySelectorAll('.code pre').length).toBe(1); // settings, as a code block
  });

  it('puts datasets of rows next to each other under one set of tabs', () => {
    const body = '## Data\n\n' + fence('q1', [{ a: 1 }]) + '\n' + fence('q2', [{ a: 2 }]) + '\nBetween.\n\n' + fence('q3', [{ a: 3 }]);
    const doc = new DOMParser().parseFromString(renderMarkdown(body, 'output:figures').html, 'text/html');
    const groups = Array.from(doc.querySelectorAll('.sheets'));
    expect(groups.map((g) => Array.from(g.querySelectorAll('figure.sheet'), (f) => f.getAttribute('data-sheet')))).toEqual([['q1', 'q2'], ['q3']]);
  });

  it('keeps the text of a cell as text', () => {
    const out = renderMarkdown('## Data\n\n' + fence('x', [{ a: '<img src=x onerror=alert(1)>' }]), 'output:x');
    expect(out.html).not.toContain('<img');
  });
});

describe('mountSheets', () => {
  function mounted(rows: unknown[], extra = '') {
    const root = document.createElement('div');
    root.innerHTML = renderMarkdown('## Data\n\n' + fence('people', rows) + extra, 'output:x').html;
    document.body.replaceChildren(root);
    mountSheets(root);
    return root;
  }
  const cells = (root: HTMLElement) => Array.from(root.querySelectorAll('figure:not([hidden]) tbody tr'), (tr) => Array.from(tr.children, (td) => td.textContent));

  it('builds a grid that sorts and filters', () => {
    const root = mounted([{ name: 'b', n: 2 }, { name: 'a', n: 10 }, { name: 'c', n: null }]);
    expect(root.querySelector('pre.sheet-json')!.hasAttribute('hidden')).toBe(true);
    expect(cells(root)).toEqual([['b', '2'], ['a', '10'], ['c', '']]);
    const [byName, byN] = Array.from(root.querySelectorAll<HTMLButtonElement>('.sheet-sort'));
    byName.click();
    expect(cells(root).map((r) => r[0])).toEqual(['a', 'b', 'c']);
    byN.click();
    byN.click();
    expect(cells(root).map((r) => r[0])).toEqual(['a', 'b', 'c']);
    expect(root.querySelector('th[aria-sort]')!.getAttribute('aria-sort')).toBe('descending');
    const filter = root.querySelector<HTMLInputElement>('.sheet-filter')!;
    filter.value = 'C';
    filter.dispatchEvent(new Event('input'));
    expect(cells(root)).toEqual([['c', '']]);
    expect(root.querySelector('.sheet-size')!.textContent).toBe('1 of 3 rows · 2 columns');
  });

  it('shows rows a page at a time', () => {
    const root = mounted(Array.from({ length: PAGE_ROWS + 5 }, (_, i) => ({ i })));
    expect(cells(root).length).toBe(PAGE_ROWS);
    const more = root.querySelector<HTMLButtonElement>('.sheet-more')!;
    expect(more.textContent).toBe('Show 5 more of 5');
    more.click();
    expect(cells(root).length).toBe(PAGE_ROWS + 5);
    expect(more.hidden).toBe(true);
  });

  it('puts sheets side by side under tabs, and is built once', () => {
    const root = mounted([{ a: 1 }], '\n' + fence('other', [{ b: 2 }]));
    mountSheets(root);
    const tabs = Array.from(root.querySelectorAll<HTMLButtonElement>('[role="tab"]'));
    expect(tabs.map((t) => t.textContent)).toEqual(['people', 'other']);
    expect(root.querySelectorAll('.sheet-tabs').length).toBe(1);
    expect(root.querySelectorAll('.sheet-filter').length).toBe(2);
    expect(cells(root)).toEqual([['1']]);
    tabs[1].click();
    expect(cells(root)).toEqual([['2']]);
    expect(tabs[1].getAttribute('aria-selected')).toBe('true');
  });

  it('shows the JSON when asked', () => {
    const root = mounted([{ a: 1 }]);
    root.querySelector<HTMLButtonElement>('.sheet-json-toggle')!.click();
    expect(root.querySelector('pre.sheet-json')!.hasAttribute('hidden')).toBe(false);
    expect(root.querySelector<HTMLElement>('.sheet-scroll')!.hidden).toBe(true);
  });
});
