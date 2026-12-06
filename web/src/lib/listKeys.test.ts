import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (href: string) => goto(href) }));

import { isUpKey, landing, listKeys, moveOf, upKey } from './listKeys';
import { shortcuts } from './shortcuts.svelte';

describe('moveOf', () => {
  it('reads the arrows, J and K, Home and End, and nothing else', () => {
    expect(moveOf('ArrowDown')).toBe('next');
    expect(moveOf('j')).toBe('next');
    expect(moveOf('ArrowUp')).toBe('previous');
    expect(moveOf('k')).toBe('previous');
    expect(moveOf('Home')).toBe('first');
    expect(moveOf('End')).toBe('last');
    expect(moveOf('Enter')).toBeNull();
    expect(moveOf('mod+j')).toBeNull();
    expect(moveOf('g')).toBeNull();
  });
});

describe('landing', () => {
  it('moves a row at a time and stays on the end it reaches', () => {
    expect(landing('next', 0, 3)).toBe(1);
    expect(landing('next', 2, 3)).toBe(2);
    expect(landing('previous', 2, 3)).toBe(1);
    expect(landing('previous', 0, 3)).toBe(0);
    expect(landing('first', 2, 3)).toBe(0);
    expect(landing('last', 0, 3)).toBe(2);
  });

  it('enters at the first row from the page, and only on the way down', () => {
    expect(landing('next', -1, 3)).toBe(0);
    expect(landing('previous', -1, 3)).toBeNull();
    expect(landing('first', -1, 3)).toBeNull();
    expect(landing('last', -1, 3)).toBeNull();
  });

  it('leaves every key alone where there are no rows', () => {
    expect(landing('next', -1, 0)).toBeNull();
    expect(landing('last', -1, 0)).toBeNull();
  });
});

const key = (init: KeyboardEventInit) => new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init });

describe('isUpKey', () => {
  it('is Alt+↑, and not ↑ alone or with Shift or Ctrl', () => {
    expect(isUpKey(key({ key: 'ArrowUp', altKey: true }))).toBe(true);
    expect(isUpKey(key({ key: 'ArrowUp' }))).toBe(false);
    expect(isUpKey(key({ key: 'ArrowUp', altKey: true, shiftKey: true }))).toBe(false);
    expect(isUpKey(key({ key: 'ArrowUp', ctrlKey: true }))).toBe(false);
    expect(isUpKey(key({ key: 'ArrowDown', altKey: true }))).toBe(false);
  });
});

describe('listKeys', () => {
  let root: HTMLElement;
  let detach: () => void;
  const link = (n: number) => root.querySelectorAll<HTMLElement>('a.list-row-main')[n];
  const tag = (n: number) => root.querySelectorAll<HTMLElement>('a.tag')[n];
  const press = (target: EventTarget, init: KeyboardEventInit) => {
    const e = key(init);
    target.dispatchEvent(e);
    return e;
  };

  beforeEach(() => {
    goto.mockClear();
    document.body.innerHTML = `
      <aside><a id="side" href="/">Home</a></aside>
      <main id="main" tabindex="-1">
        <div id="root" data-up="/browse?space=wiki">
          <input id="field" />
          <ul class="list-rows">
            <li class="list-row"><a class="list-row-main" href="/d/one">One</a><a class="tag" href="/t/a">a</a></li>
            <li class="list-row"><a class="list-row-main" href="/d/two">Two</a><a class="tag" href="/t/b">b</a></li>
            <li class="list-row"><a class="list-row-main" href="/d/three">Three</a></li>
          </ul>
          <ul class="list-rows">
            <li class="list-row"><div class="list-row-main">A group</div><button>Members</button></li>
          </ul>
        </div>
      </main>`;
    root = document.getElementById('root')!;
    detach = listKeys(root);
  });
  afterEach(() => detach());

  it('puts one row in the Tab order: its line and its own controls', () => {
    expect(link(0).tabIndex).toBe(0);
    expect(tag(0).tabIndex).toBe(0);
    expect(link(1).tabIndex).toBe(-1);
    expect(tag(1).tabIndex).toBe(-1);
    expect(link(2).tabIndex).toBe(-1);
    expect(root.querySelector<HTMLElement>('button')!.tabIndex).toBe(-1);
  });

  it('goes to the first row from the page, then row by row, across lists', () => {
    const main = document.getElementById('main')!;
    main.focus();
    expect(press(main, { key: 'ArrowDown' }).defaultPrevented).toBe(true);
    expect(document.activeElement).toBe(link(0));
    press(link(0), { key: 'j' });
    expect(document.activeElement).toBe(link(1));
    // The row moved to is the one in the Tab order now.
    expect(link(0).tabIndex).toBe(-1);
    expect(tag(0).tabIndex).toBe(-1);
    expect(link(1).tabIndex).toBe(0);
    expect(tag(1).tabIndex).toBe(0);
    press(link(1), { key: 'End' });
    // A row whose line is no link is a stop all the same.
    const group = root.querySelector<HTMLElement>('div.list-row-main')!;
    expect(document.activeElement).toBe(group);
    expect(group.tabIndex).toBe(0);
    expect(root.querySelector<HTMLElement>('button')!.tabIndex).toBe(0);
    press(group, { key: 'k' });
    expect(document.activeElement).toBe(link(2));
    press(link(2), { key: 'Home' });
    expect(document.activeElement).toBe(link(0));
  });

  it('moves on from a row’s own control to the next row', () => {
    tag(0).focus();
    press(tag(0), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(link(1));
  });

  it('leaves ↑ from the page alone, so it can scroll', () => {
    const main = document.getElementById('main')!;
    main.focus();
    expect(press(main, { key: 'ArrowUp' }).defaultPrevented).toBe(false);
    expect(document.activeElement).toBe(main);
  });

  it('keeps out of a field, the sidebar, an open dialog and a waiting sequence', () => {
    const field = document.getElementById('field') as HTMLInputElement;
    field.focus();
    expect(press(field, { key: 'j' }).defaultPrevented).toBe(false);
    expect(document.activeElement).toBe(field);

    const side = document.getElementById('side')!;
    side.focus();
    expect(press(side, { key: 'ArrowDown' }).defaultPrevented).toBe(false);
    expect(document.activeElement).toBe(side);

    const main = document.getElementById('main')!;
    main.focus();
    const dialog = document.createElement('dialog');
    dialog.setAttribute('open', '');
    document.body.append(dialog);
    expect(press(main, { key: 'ArrowDown' }).defaultPrevented).toBe(false);
    dialog.remove();

    // "g" waits for its second key: "j" is that key, not the list's.
    shortcuts.pending = 'g';
    expect(press(main, { key: 'j' }).defaultPrevented).toBe(false);
    shortcuts.pending = null;
    expect(document.activeElement).toBe(main);
  });

  it('goes up one level on Alt+↑, to where the list says, and not from a field', () => {
    const main = document.getElementById('main')!;
    main.focus();
    expect(press(main, { key: 'ArrowUp', altKey: true }).defaultPrevented).toBe(true);
    expect(goto).toHaveBeenCalledWith('/browse?space=wiki');
    goto.mockClear();
    const field = document.getElementById('field')!;
    field.focus();
    press(field, { key: 'ArrowUp', altKey: true });
    expect(goto).not.toHaveBeenCalled();
    // A list with nothing above it leaves the key alone.
    delete root.dataset.up;
    main.focus();
    expect(press(main, { key: 'ArrowUp', altKey: true }).defaultPrevented).toBe(false);
  });

  it('lists its keys in the shortcuts sheet while it is on screen, once', () => {
    const listed = () => shortcuts.list.filter((s) => s.group === 'Lists').map((s) => s.description);
    expect(listed()).toEqual(['Next row, or J', 'Previous row, or K', 'Open the row', 'Up one level']);
    const second = listKeys(document.getElementById('main')!);
    expect(listed()).toHaveLength(4);
    second();
    expect(listed()).toHaveLength(4);
    detach();
    expect(listed()).toHaveLength(0);
    detach = listKeys(root);
  });

  it('gives every control its own tabindex back when it goes', () => {
    detach();
    for (const el of root.querySelectorAll<HTMLElement>('a, button')) expect(el.tabIndex).toBe(0);
    expect(root.querySelector('div.list-row-main')!.hasAttribute('tabindex')).toBe(false);
    expect(root.querySelector('[data-list-tab]')).toBeNull();
    detach = listKeys(root);
  });
});

describe('upKey', () => {
  it('takes a page that is not a list up to the address given', () => {
    goto.mockClear();
    document.body.innerHTML = '<main id="main" tabindex="-1"></main>';
    const e = key({ key: 'ArrowUp', altKey: true });
    document.body.dispatchEvent(e);
    upKey(e, '/browse?space=wiki&path=ops');
    expect(goto).toHaveBeenCalledWith('/browse?space=wiki&path=ops');
    goto.mockClear();
    upKey(key({ key: 'ArrowUp', altKey: true }), undefined);
    upKey(key({ key: 'ArrowUp' }), '/browse?space=wiki');
    expect(goto).not.toHaveBeenCalled();
  });
});
