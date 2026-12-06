import { describe, expect, it } from 'vitest';
import { distance, findFolders, nearest, planFolder } from './folders';

describe('folder suggestions', () => {
  it('counts single-character edits', () => {
    expect(distance('onboarding', 'onboarding')).toBe(0);
    expect(distance('onbaording', 'onboarding')).toBe(2);
    expect(distance('', 'abc')).toBe(3);
  });

  it('suggests the folder a slip of a letter or two meant, never a different word', () => {
    const folders = ['codna', 'codna/adr', 'people', 'engineering/onboarding'];
    expect(nearest('engineering/onbaording', folders)).toBe('engineering/onboarding');
    expect(nearest('peple', folders)).toBe('people');
    expect(nearest('codna/adrs', folders)).toBe('codna/adr');
    // An existing folder needs no suggestion, and a new word gets none.
    expect(nearest('people', folders)).toBeNull();
    expect(nearest('finance', folders)).toBeNull();
    expect(nearest('x', [])).toBeNull();
  });
});

describe('making a folder', () => {
  const existing = ['ops', 'ops/runbooks', 'ops/runbooks/incidents', 'people', 'finance/onboarding'];

  it('turns the name into one segment of an address, in the folder it is made in', () => {
    expect(planFolder('Finance reports', '', existing)).toEqual({ ok: true, path: 'finance-reports', meant: null });
    expect(planFolder('  Vendors ', 'ops', existing)).toEqual({ ok: true, path: 'ops/vendors', meant: null });
    // A slash is part of the name, not a second folder.
    expect(planFolder('Q4/Plans', 'ops', existing)).toEqual({ ok: true, path: 'ops/q4-plans', meant: null });
    // A name in a script with no capitals survives as written.
    expect(planFolder('ცოდნა', '', existing)).toEqual({ ok: true, path: 'ცოდნა', meant: null });
  });

  it('refuses no name, and a name with nothing an address can keep', () => {
    expect(planFolder('', 'ops', existing)).toEqual({ ok: false, why: 'empty' });
    expect(planFolder('   ', '', existing)).toEqual({ ok: false, why: 'empty' });
    expect(planFolder('?!', '', existing)).toEqual({ ok: false, why: 'empty' });
  });

  it('refuses a folder that is already there, however the name is written', () => {
    expect(planFolder('People', '', existing)).toEqual({ ok: false, why: 'exists', path: 'people' });
    expect(planFolder('runbooks', 'ops', existing)).toEqual({ ok: false, why: 'exists', path: 'ops/runbooks' });
    // The same name somewhere else is another folder.
    expect(planFolder('Runbooks', 'people', existing)).toEqual({ ok: true, path: 'people/runbooks', meant: null });
  });

  it('says which folder beside it a slip of a letter probably meant, and still makes it', () => {
    expect(planFolder('Runbook', 'ops', existing)).toEqual({ ok: true, path: 'ops/runbook', meant: 'ops/runbooks' });
    expect(planFolder('Peple', '', existing)).toEqual({ ok: true, path: 'peple', meant: 'people' });
    // Not a folder of a like name in another place.
    expect(planFolder('Onboardin', 'people', existing)).toEqual({ ok: true, path: 'people/onboardin', meant: null });
  });

  it('refuses a place deeper than an address goes', () => {
    const deep = Array.from({ length: 12 }, (_, i) => `f${i}`).join('/');
    expect(planFolder('one more', deep, [])).toEqual({ ok: false, why: 'deep' });
    expect(planFolder('fits', deep.split('/').slice(0, 11).join('/'), [])).toMatchObject({ ok: true });
  });
});

describe('finding a folder by its name', () => {
  const folders = [
    { space: 'wiki', path: 'ops' },
    { space: 'wiki', path: 'ops/runbooks' },
    { space: 'wiki', path: 'ops/runbooks/incidents' },
    { space: 'wiki', path: 'customer-success' },
    { space: 'wiki', path: 'people/operations-handbook' },
    { space: 'output', path: 'reports' },
    { space: 'raw', path: '2026/11' },
  ];
  const paths = (q: string, limit?: number) => findFolders(q, folders, limit).map((f) => `${f.space}:${f.path}`);

  it('finds by the name as it is read, the one named first', () => {
    expect(paths('ops')).toEqual(['wiki:ops', 'wiki:ops/runbooks', 'wiki:ops/runbooks/incidents']);
    expect(paths('Run')).toEqual(['wiki:ops/runbooks', 'wiki:ops/runbooks/incidents']);
    expect(paths('customer success')).toEqual(['wiki:customer-success']);
    expect(paths('oper')).toEqual(['wiki:people/operations-handbook']);
  });

  it('finds by the words of the place, in any order, and by the path as spelled', () => {
    expect(paths('incidents ops')).toEqual(['wiki:ops/runbooks/incidents']);
    expect(paths('ops/run')).toEqual(['wiki:ops/runbooks', 'wiki:ops/runbooks/incidents']);
    // Raw files a month by its name.
    expect(paths('november')).toEqual(['raw:2026/11']);
    expect(paths('reports')).toEqual(['output:reports']);
  });

  it('finds nothing for nothing, or for a word no folder has, and keeps to the limit', () => {
    expect(paths('')).toEqual([]);
    expect(paths('   ')).toEqual([]);
    expect(paths('payroll')).toEqual([]);
    expect(paths('o', 2)).toHaveLength(2);
  });
});
