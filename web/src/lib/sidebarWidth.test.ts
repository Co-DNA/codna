import { afterEach, describe, expect, it } from 'vitest';
import { fit, saveWidth, savedWidth, showWidth, widest } from './sidebarWidth';

afterEach(() => {
  document.documentElement.style.removeProperty('--sidebar-chosen');
  localStorage.clear();
});

describe('widest', () => {
  it('leaves the page 560px, but never takes the usual width away', () => {
    expect(widest(1600)).toBe(480);
    expect(widest(1000)).toBe(440);
    expect(widest(800)).toBe(248);
  });
});

describe('fit', () => {
  it('keeps a width between 200px and what the window allows, in whole pixels', () => {
    expect(fit(320.4, 1280)).toBe(320);
    expect(fit(120, 1280)).toBe(200);
    expect(fit(900, 1280)).toBe(480);
    expect(fit(900, 900)).toBe(340);
  });
});

describe('savedWidth and saveWidth', () => {
  it('keeps a chosen width, and the usual one as no choice at all', () => {
    expect(savedWidth()).toBe(248);
    saveWidth(320);
    expect(localStorage.getItem('codna.sidebar')).toBe('320');
    expect(savedWidth()).toBe(320);
    saveWidth(248);
    expect(localStorage.getItem('codna.sidebar')).toBeNull();
  });

  it('ignores what it would not have written', () => {
    for (const junk of ['wide', '40', '2000', '']) {
      localStorage.setItem('codna.sidebar', junk);
      expect(savedWidth()).toBe(248);
    }
  });
});

describe('showWidth', () => {
  it('sets the choice on the root, where app.css reads it', () => {
    showWidth(300);
    expect(document.documentElement.style.getPropertyValue('--sidebar-chosen')).toBe('300px');
  });
});
