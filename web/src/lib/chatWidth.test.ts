import { afterEach, describe, expect, it } from 'vitest';
import { fit, saveWidth, savedWidth, showWidth, widest } from './chatWidth';

afterEach(() => {
  document.documentElement.style.removeProperty('--chat-chosen');
  localStorage.clear();
});

describe('widest', () => {
  it('leaves the page 480px beside the sidebar, between 320px and 720px', () => {
    expect(widest(1600, 248)).toBe(720);
    expect(widest(1280, 248)).toBe(552);
    expect(widest(1000, 248)).toBe(320);
    // With the sidebar put away the page has its room back.
    expect(widest(1000, 0)).toBe(520);
  });
});

describe('fit', () => {
  it('keeps a width the window allows, in whole pixels', () => {
    expect(fit(400.6, 1280, 248)).toBe(401);
    expect(fit(200, 1280, 248)).toBe(320);
    expect(fit(900, 1280, 248)).toBe(552);
  });
});

describe('savedWidth and saveWidth', () => {
  it('keeps a chosen width, and forgets it to let the window decide', () => {
    expect(savedWidth()).toBeNull();
    saveWidth(480);
    expect(localStorage.getItem('codna.chat-width')).toBe('480');
    expect(savedWidth()).toBe(480);
    saveWidth(null);
    expect(localStorage.getItem('codna.chat-width')).toBeNull();
    expect(savedWidth()).toBeNull();
  });

  it('takes no width it could not have chosen', () => {
    localStorage.setItem('codna.chat-width', '5000');
    expect(savedWidth()).toBeNull();
    localStorage.setItem('codna.chat-width', 'wide');
    expect(savedWidth()).toBeNull();
  });
});

describe('showWidth', () => {
  it('sets the width on the root at once, or gives it back to the window', () => {
    showWidth(500);
    expect(document.documentElement.style.getPropertyValue('--chat-chosen')).toBe('500px');
    showWidth(null);
    expect(document.documentElement.style.getPropertyValue('--chat-chosen')).toBe('');
  });
});
