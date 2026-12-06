/* Sheets (docs/adr/0044): a dataset that is rows -- an array of objects whose
 * values are strings, numbers, booleans or null -- is drawn as a grid. The
 * page keeps the JSON; an AI tool reads and writes it like any dataset, and
 * every change is in the page's history. Only its look is a table.
 *
 * markdown.ts puts each dataset of rows in a figure with its JSON inside, so
 * a page that is never mounted still shows the numbers. mountSheets builds
 * the grid from that JSON: sorting, filtering and how many rows show are the
 * reader's own and are not kept. */

export type Cell = string | number | boolean | null;

export interface Sheet {
  columns: string[];
  rows: Cell[][];
}

/** Most columns drawn as a grid; a wider dataset is shown as JSON. */
export const MAX_COLUMNS = 500;
/** Rows drawn at first, and added by each "Show more". */
export const PAGE_ROWS = 200;

/** The sheet a dataset's JSON holds, or null when it is not rows: an array of
 *  at least one object, every value a string, number, boolean or null. The
 *  columns are every key, in the order they first appear; a row without one
 *  has an empty cell there. */
export function readSheet(text: string): Sheet | null {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return null;
  }
  if (!Array.isArray(value) || value.length === 0) return null;
  const index = new Map<string, number>();
  for (const row of value) {
    if (!row || typeof row !== 'object' || Array.isArray(row)) return null;
    for (const [key, cell] of Object.entries(row)) {
      if (cell !== null && typeof cell === 'object') return null;
      if (!index.has(key)) {
        if (index.size === MAX_COLUMNS) return null;
        index.set(key, index.size);
      }
    }
  }
  const columns = Array.from(index.keys());
  const rows = value.map((row: Record<string, Cell>) => columns.map((key) => (key in row ? row[key] : null)));
  return { columns, rows };
}

/** "12 rows · 4 columns". */
export function sheetSize(sheet: Sheet): string {
  const rows = sheet.rows.length === 1 ? '1 row' : `${sheet.rows.length} rows`;
  const columns = sheet.columns.length === 1 ? '1 column' : `${sheet.columns.length} columns`;
  return `${rows} · ${columns}`;
}

/** The figure a dataset of rows is shown in, before it is mounted: its name,
 *  its size and its JSON. markdown.ts makes it. */
export function sheetFigure(doc: Document, name: string, sheet: Sheet, pre: Element): HTMLElement {
  const figure = doc.createElement('figure');
  figure.className = 'sheet';
  figure.dataset.sheet = name;
  const bar = doc.createElement('figcaption');
  bar.className = 'sheet-bar';
  const label = doc.createElement('code');
  label.className = 'sheet-name';
  label.textContent = name;
  const size = doc.createElement('span');
  size.className = 'sheet-size';
  size.textContent = sheetSize(sheet);
  bar.append(label, size);
  pre.classList.add('sheet-json');
  figure.append(bar, pre);
  return figure;
}

/** How a cell reads in the grid: empty for null, and numbers as the JSON has
 *  them, so 0.1 is not shown as 0.10000000000000001 or rounded. */
export function cellText(cell: Cell): string {
  if (cell === null) return '';
  if (typeof cell === 'boolean') return cell ? 'true' : 'false';
  return String(cell);
}

/** Whether a column holds only numbers (and empty cells), so it is aligned
 *  right and sorted as numbers. */
export function numericColumn(sheet: Sheet, column: number): boolean {
  let any = false;
  for (const row of sheet.rows) {
    const cell = row[column];
    if (cell === null) continue;
    if (typeof cell !== 'number') return false;
    any = true;
  }
  return any;
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** Compares two cells for sorting: numbers as numbers, text as people read
 *  it (item 2 before item 10), and empty cells last whichever way. */
export function compareCells(a: Cell, b: Cell): number {
  if (a === null || a === '') return b === null || b === '' ? 0 : 1;
  if (b === null || b === '') return -1;
  if (typeof a === 'number' && typeof b === 'number') return a - b;
  return collator.compare(cellText(a), cellText(b));
}

export type Order = { column: number; descending: boolean } | null;

/** The indexes of the rows to show, in the order to show them: those with a
 *  cell containing `filter` (any case), sorted by `order`, ties in the order
 *  the page has them. */
export function visibleRows(sheet: Sheet, filter: string, order: Order): number[] {
  const needle = filter.trim().toLocaleLowerCase();
  let shown = sheet.rows.map((_, i) => i);
  if (needle) shown = shown.filter((i) => sheet.rows[i].some((cell) => cellText(cell).toLocaleLowerCase().includes(needle)));
  if (order) {
    const { column, descending } = order;
    shown.sort((x, y) => {
      const a = sheet.rows[x][column];
      const b = sheet.rows[y][column];
      // Empty cells stay last when the order is turned round.
      const empty = (c: Cell) => c === null || c === '';
      if (empty(a) || empty(b)) return compareCells(a, b) || x - y;
      return (descending ? -compareCells(a, b) : compareCells(a, b)) || x - y;
    });
  }
  return shown;
}

/** Builds the grid of every sheet under `root` not built yet, and puts
 *  datasets that sit together under tabs. Safe to call again after the page
 *  is drawn again. */
export function mountSheets(root: HTMLElement) {
  for (const group of Array.from(root.querySelectorAll<HTMLElement>('.sheets:not([data-mounted])'))) {
    group.dataset.mounted = '';
    mountTabs(group);
  }
  for (const figure of Array.from(root.querySelectorAll<HTMLElement>('figure.sheet:not([data-mounted])'))) {
    const pre = figure.querySelector<HTMLElement>(':scope > pre.sheet-json');
    const sheet = pre ? readSheet(pre.textContent ?? '') : null;
    if (!pre || !sheet) continue;
    figure.dataset.mounted = '';
    mountGrid(figure, pre, sheet);
  }
}

function mountTabs(group: HTMLElement) {
  const figures = Array.from(group.querySelectorAll<HTMLElement>(':scope > figure.sheet'));
  if (figures.length < 2) return;
  const list = document.createElement('div');
  list.className = 'sheet-tabs';
  list.setAttribute('role', 'tablist');
  const tabs = figures.map((figure, i) => {
    const tab = document.createElement('button');
    tab.type = 'button';
    tab.className = 'sheet-tab';
    tab.setAttribute('role', 'tab');
    tab.id = `sheet-tab-${figure.dataset.sheet}-${i}`;
    tab.textContent = figure.dataset.sheet ?? `Sheet ${i + 1}`;
    figure.setAttribute('role', 'tabpanel');
    figure.setAttribute('aria-labelledby', tab.id);
    return tab;
  });
  const select = (chosen: number, focus = false) => {
    tabs.forEach((tab, i) => {
      const on = i === chosen;
      tab.setAttribute('aria-selected', String(on));
      tab.tabIndex = on ? 0 : -1;
      figures[i].hidden = !on;
    });
    if (focus) tabs[chosen].focus();
  };
  tabs.forEach((tab, i) => {
    tab.addEventListener('click', () => select(i));
    tab.addEventListener('keydown', (e) => {
      const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
      if (step) {
        e.preventDefault();
        select((i + step + tabs.length) % tabs.length, true);
      } else if (e.key === 'Home' || e.key === 'End') {
        e.preventDefault();
        select(e.key === 'Home' ? 0 : tabs.length - 1, true);
      }
    });
  });
  list.append(...tabs);
  group.prepend(list);
  select(0);
}

function mountGrid(figure: HTMLElement, pre: HTMLElement, sheet: Sheet) {
  const bar = figure.querySelector<HTMLElement>(':scope > .sheet-bar')!;
  const size = bar.querySelector<HTMLElement>('.sheet-size')!;
  const numeric = sheet.columns.map((_, c) => numericColumn(sheet, c));

  const tools = document.createElement('span');
  tools.className = 'sheet-tools';
  const filter = document.createElement('input');
  filter.type = 'search';
  filter.className = 'sheet-filter';
  filter.placeholder = 'Filter rows';
  filter.setAttribute('aria-label', `Filter the rows of ${figure.dataset.sheet}`);
  const json = document.createElement('button');
  json.type = 'button';
  json.className = 'btn small sheet-json-toggle';
  json.textContent = 'JSON';
  json.setAttribute('aria-pressed', 'false');
  tools.append(filter, json);
  bar.append(tools);

  const scroll = document.createElement('div');
  scroll.className = 'sheet-scroll';
  scroll.tabIndex = 0;
  scroll.setAttribute('aria-label', `${figure.dataset.sheet}, ${sheetSize(sheet)}`);
  const table = document.createElement('table');
  const head = document.createElement('thead');
  const headRow = document.createElement('tr');
  const sorters = sheet.columns.map((column, c) => {
    const th = document.createElement('th');
    th.scope = 'col';
    if (numeric[c]) th.className = 'num';
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'sheet-sort';
    button.textContent = column;
    button.title = `Sort by ${column}`;
    th.append(button);
    headRow.append(th);
    return { th, button };
  });
  head.append(headRow);
  const body = document.createElement('tbody');
  table.append(head, body);
  scroll.append(table);
  const more = document.createElement('button');
  more.type = 'button';
  more.className = 'btn small btn-outline sheet-more';
  pre.hidden = true;
  figure.append(scroll, more);

  let order: Order = null;
  let limit = PAGE_ROWS;
  let shown: number[] = [];

  const draw = () => {
    shown = visibleRows(sheet, filter.value, order);
    const rows = document.createDocumentFragment();
    for (const index of shown.slice(0, limit)) {
      const tr = document.createElement('tr');
      sheet.rows[index].forEach((cell, c) => {
        const td = document.createElement('td');
        if (numeric[c]) td.className = 'num';
        td.textContent = cellText(cell);
        tr.append(td);
      });
      rows.append(tr);
    }
    body.replaceChildren(rows);
    if (shown.length === 0) {
      const tr = document.createElement('tr');
      const td = document.createElement('td');
      td.colSpan = sheet.columns.length;
      td.className = 'sheet-empty';
      td.textContent = 'No row has that.';
      tr.append(td);
      body.append(tr);
    }
    const rest = shown.length - limit;
    more.hidden = rest <= 0;
    more.textContent = `Show ${Math.min(rest, PAGE_ROWS)} more of ${rest}`;
    size.textContent = filter.value.trim()
      ? `${shown.length} of ${sheet.rows.length} rows · ${sheet.columns.length === 1 ? '1 column' : `${sheet.columns.length} columns`}`
      : sheetSize(sheet);
    sorters.forEach(({ th }, c) => {
      if (order?.column === c) th.setAttribute('aria-sort', order.descending ? 'descending' : 'ascending');
      else th.removeAttribute('aria-sort');
    });
  };

  sorters.forEach(({ button }, c) => {
    button.addEventListener('click', () => {
      // Up, then down, then as the page has them.
      order = order?.column !== c ? { column: c, descending: false } : order.descending ? null : { column: c, descending: true };
      draw();
    });
  });
  filter.addEventListener('input', () => {
    limit = PAGE_ROWS;
    draw();
  });
  more.addEventListener('click', () => {
    limit += PAGE_ROWS;
    draw();
  });
  json.addEventListener('click', () => {
    const showing = pre.hidden;
    pre.hidden = !showing;
    scroll.hidden = showing;
    filter.hidden = showing;
    json.setAttribute('aria-pressed', String(showing));
    more.hidden = showing || shown.length <= limit;
  });
  draw();
}
