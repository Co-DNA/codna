import { describe, expect, it } from 'vitest';
import { groupId, parentOf, step, typeahead, type Row } from './tree-keys';

/** The sidebar as it might be shown: Wiki open to a folder that is open,
 *  a closed folder beside it, a page at the top of Wiki, and Raw closed. */
const rows: Row[] = [
  { level: 1, expanded: true, name: 'Wiki' }, //           0
  { level: 2, expanded: true, name: 'Engineering' }, //    1
  { level: 3, expanded: false, name: 'Runbooks' }, //      2
  { level: 3, expanded: null, name: 'Onboarding' }, //     3
  { level: 3, expanded: null, name: 'Oncall' }, //         4
  { level: 2, expanded: false, name: 'Customer success' }, // 5
  { level: 2, expanded: null, name: 'Welcome' }, //        6
  { level: 1, expanded: false, name: 'Raw' }, //           7
];

describe('step', () => {
  it('moves down and up one shown row, and stops at either end', () => {
    expect(step(rows, 0, 'ArrowDown')).toEqual({ focus: 1 });
    expect(step(rows, 4, 'ArrowDown')).toEqual({ focus: 5 });
    expect(step(rows, 7, 'ArrowDown')).toBeNull();
    expect(step(rows, 5, 'ArrowUp')).toEqual({ focus: 4 });
    expect(step(rows, 0, 'ArrowUp')).toBeNull();
  });

  it('goes to the first and the last row', () => {
    expect(step(rows, 4, 'Home')).toEqual({ focus: 0 });
    expect(step(rows, 1, 'End')).toEqual({ focus: 7 });
  });

  it('opens a closed folder or space, and steps into an open one', () => {
    expect(step(rows, 2, 'ArrowRight')).toEqual({ open: true });
    expect(step(rows, 7, 'ArrowRight')).toEqual({ open: true });
    expect(step(rows, 0, 'ArrowRight')).toEqual({ focus: 1 });
    expect(step(rows, 1, 'ArrowRight')).toEqual({ focus: 2 });
    // A page has nowhere further in to go.
    expect(step(rows, 3, 'ArrowRight')).toBeNull();
  });

  it('does not step into a folder that is open but shows nothing yet', () => {
    // Opened a moment ago and still loading: the next row is its sibling.
    const loading: Row[] = [
      { level: 1, expanded: true, name: 'Wiki' },
      { level: 2, expanded: true, name: 'Engineering' },
      { level: 2, expanded: null, name: 'Welcome' },
    ];
    expect(step(loading, 1, 'ArrowRight')).toBeNull();
  });

  it('closes an open folder or space, and otherwise goes up to the row it is in', () => {
    expect(step(rows, 1, 'ArrowLeft')).toEqual({ open: false });
    expect(step(rows, 0, 'ArrowLeft')).toEqual({ open: false });
    expect(step(rows, 4, 'ArrowLeft')).toEqual({ focus: 1 });
    expect(step(rows, 2, 'ArrowLeft')).toEqual({ focus: 1 });
    expect(step(rows, 6, 'ArrowLeft')).toEqual({ focus: 0 });
    // A closed space is as far out as the tree goes.
    expect(step(rows, 7, 'ArrowLeft')).toBeNull();
  });

  it('opens or closes a folder with Space, and opens a page', () => {
    expect(step(rows, 2, ' ')).toEqual({ open: true });
    expect(step(rows, 1, ' ')).toEqual({ open: false });
    expect(step(rows, 3, ' ')).toEqual({ follow: true });
  });

  it('leaves every other key alone', () => {
    expect(step(rows, 0, 'Enter')).toBeNull();
    expect(step(rows, 0, 'Tab')).toBeNull();
    expect(step(rows, 0, 'a')).toBeNull();
    expect(step([], 0, 'ArrowDown')).toBeNull();
  });
});

describe('parentOf', () => {
  it('is the nearest row above that sits further out', () => {
    expect(parentOf(rows, 4)).toBe(1);
    expect(parentOf(rows, 5)).toBe(0);
    expect(parentOf(rows, 1)).toBe(0);
    expect(parentOf(rows, 7)).toBe(-1);
  });
});

describe('typeahead', () => {
  it('goes to the next row starting with a letter, round to the top', () => {
    expect(typeahead(rows, 0, 'o')).toBe(3);
    expect(typeahead(rows, 3, 'o')).toBe(4);
    expect(typeahead(rows, 4, 'o')).toBe(3);
    expect(typeahead(rows, 6, 'w')).toBe(0);
  });

  it('ignores case, and finds nothing for a letter no row starts with', () => {
    expect(typeahead(rows, 0, 'R')).toBe(2);
    expect(typeahead(rows, 0, 'z')).toBe(-1);
  });

  it('narrows with more letters, keeping a row that still matches', () => {
    // "o" reached Onboarding; "on" still names it; "onc" moves on.
    expect(typeahead(rows, 3, 'on')).toBe(3);
    expect(typeahead(rows, 3, 'onc')).toBe(4);
    expect(typeahead(rows, 0, 'customer s')).toBe(5);
  });

  it('steps through the rows starting with a letter typed again and again', () => {
    expect(typeahead(rows, 3, 'oo')).toBe(4);
    expect(typeahead(rows, 4, 'ooo')).toBe(3);
  });

  it('matches names in any script', () => {
    const georgian: Row[] = [
      { level: 1, expanded: true, name: 'Wiki' },
      { level: 2, expanded: null, name: 'ცოდნა' },
    ];
    expect(typeahead(georgian, 0, 'ც')).toBe(1);
  });
});

describe('groupId', () => {
  it('is one id per space and folder, with no space in it to split an id list', () => {
    expect(groupId('wiki', '')).toBe('tree-wiki:');
    expect(groupId('wiki', 'a/b')).not.toBe(groupId('wiki', 'a_b'));
    expect(groupId('wiki', 'my folder')).not.toMatch(/\s/);
  });
});
