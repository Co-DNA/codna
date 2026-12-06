import { describe, expect, it } from 'vitest';
import { pageLang } from './lang';

describe('pageLang', () => {
  it('is Georgian when most letters are', () => {
    expect(pageLang('# შეხვედრის ჩანაწერი\n\nდღეს ვისაუბრეთ API-ის შესახებ.')).toBe('ka');
  });
  it('leaves an English page, or one with a little Georgian, alone', () => {
    expect(pageLang('# Meeting notes\n\nWe said გამარჯობა to the team.')).toBeUndefined();
    expect(pageLang('')).toBeUndefined();
    expect(pageLang('123 — 456')).toBeUndefined();
  });
  it('reads only the start of a long page', () => {
    expect(pageLang('a'.repeat(2000) + 'ა'.repeat(5000))).toBeUndefined();
  });
});

describe('initialOf', () => {
  it('capitalises a Latin, Cyrillic or Greek initial and keeps a Georgian one', async () => {
    const { initialOf } = await import('./spaces');
    expect(initialOf('nino')).toBe('N');
    expect(initialOf('мария')).toBe('М');
    expect(initialOf('ნინო')).toBe('ნ');
    expect(initialOf('')).toBe('');
  });
});
