import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { browserZone, checkLine, checkPowers, dateBounds, markLine } from './checks';
import type { CheckMark, Doc } from './types';

const nino: CheckMark = {
  id: 'm1', kind: 'checked', by: { id: 'u-nino', name: 'Nino', tool: 'Claude' }, version: 3,
  until: '2027-02-26T23:59:59Z', at: '2026-11-28T10:00:00Z',
};
const levan: CheckMark = {
  id: 'm2', kind: 'outdated', by: { id: 'u-levan', name: 'Levan' }, version: 4,
  reason: 'The deploy goes through hosting/deploy.sh now.', at: '2026-12-03T09:00:00Z',
};

function doc(over: Partial<Doc> = {}): Doc {
  return {
    id: 'd1', address: 'wiki:ops/deploy', space: 'wiki', path: 'ops', slug: 'deploy', title: 'Deploy',
    tags: [], status: 'active', version: 4, created_by: 'u-dana', created_at: '', updated_at: '',
    access: { can_read: true, can_write: false, can_share: false, can_delete: false, can_restore: false, can_move: false },
    ...over,
  } as Doc;
}

describe('checkLine', () => {
  it('says nothing of an unchecked page', () => {
    expect(checkLine(undefined)).toBeNull();
    expect(checkLine({ state: 'unchecked' })).toBeNull();
  });
  it('names who checked it, through which tool, and until when', () => {
    const line = checkLine({ state: 'checked', checked: nino, until: nino.until })!;
    expect(line).toMatch(/^Checked by Nino through Claude on .+, until .+2027/);
  });
  it('says a check with no end has none', () => {
    expect(checkLine({ state: 'checked', checked: { ...nino, until: undefined } })).toMatch(/with no end$/);
  });
  it('says when a check ran out', () => {
    expect(checkLine({ state: 'expired', checked: nino, until: nino.until })).toMatch(/^Check ran out on .+; checked by Nino/);
  });
  it('gives the reason a page is outdated', () => {
    expect(checkLine({ state: 'outdated', checked: nino, outdated: levan })).toMatch(/^Marked outdated by Levan on .+: The deploy goes/);
  });
});

describe('markLine', () => {
  it('words each kind of mark', () => {
    expect(markLine(nino)).toMatch(/^Nino through Claude checked it until .+ \(v3\)$/);
    expect(markLine(levan)).toBe('Levan marked it outdated: The deploy goes through hosting/deploy.sh now.');
    expect(markLine({ ...levan, kind: 'cleared', reason: undefined })).toBe('Levan took the outdated mark off');
    expect(markLine({ ...nino, kind: 'unchecked', by: { name: 'Dana' } })).toBe('Dana took the check off');
  });
});

describe('checkPowers', () => {
  it('lets a reader mark a page outdated, and take only their own mark off', () => {
    expect(checkPowers(doc(), 'u-levan')).toEqual({ check: false, outdate: true, clear: false });
    const flagged = doc({ check: { state: 'outdated', checked: nino, outdated: levan } });
    expect(checkPowers(flagged, 'u-levan').clear).toBe(true);
    expect(checkPowers(flagged, 'u-other').clear).toBe(false);
  });
  it('lets an editor check, and take any mark off', () => {
    const editable = doc({ access: { ...doc().access, can_write: true }, check: { state: 'checked', checked: nino } });
    expect(checkPowers(editable, 'u-dana')).toEqual({ check: true, outdate: true, clear: true });
  });
  it('offers nothing outside the wiki, or to an agent', () => {
    expect(checkPowers(doc({ space: 'output' }), 'u-dana')).toEqual({ check: false, outdate: false, clear: false });
    expect(checkPowers(doc(), 'u-dana', true)).toEqual({ check: false, outdate: false, clear: false });
  });
});

// A check until a day reads as that day: the day whoever made it gave, in
// their zone, or UTC's when it came through the API or MCP with none. A
// reader in Tbilisi (+04:00) saw 1 June for a check until 31 May.
describe('a check until a day, read in Tbilisi (+04:00)', () => {
  const was = process.env.TZ;
  const setZone = (zone: string | undefined) => {
    if (zone === undefined) delete process.env.TZ;
    else process.env.TZ = zone;
  };
  beforeAll(() => setZone('Asia/Tbilisi'));
  afterAll(() => setZone(was));

  // 31 May 2027 and 1 June 2027, as this reader's locale writes them.
  const may31 = new Date(Date.UTC(2027, 4, 31, 12)).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' });
  const june1 = new Date(Date.UTC(2027, 5, 1, 12)).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' });
  const inTbilisi: CheckMark = { ...nino, tool: undefined, until: '2027-05-31T19:59:59Z', until_zone: 'Asia/Tbilisi' } as CheckMark;
  const overTheAPI: CheckMark = { ...nino, until: '2027-05-31T23:59:59Z', until_zone: undefined };

  it('is this zone', () => {
    expect(browserZone()).toBe('Asia/Tbilisi');
    expect(new Date('2027-05-31T23:59:59Z').getDate()).toBe(1); // the instant is 1 June here
  });
  it('says the day a check made here runs to', () => {
    const line = checkLine({ state: 'checked', checked: inTbilisi, until: inTbilisi.until, until_zone: inTbilisi.until_zone })!;
    expect(line).toContain(`, until ${may31}`);
    expect(markLine(inTbilisi)).toContain(`until ${may31} (v3)`);
  });
  it('says the day a check made in UTC runs to, not the next one', () => {
    const line = checkLine({ state: 'checked', checked: overTheAPI, until: overTheAPI.until })!;
    expect(line).toContain(`, until ${may31}`);
    expect(line).not.toContain(june1);
    expect(checkLine({ state: 'expired', checked: overTheAPI, until: overTheAPI.until })).toMatch(new RegExp(`^Check ran out on ${may31};`));
  });
  it('says the same day to a reader in Tokyo or New York', () => {
    for (const zone of ['Asia/Tokyo', 'America/New_York']) {
      setZone(zone);
      expect(markLine(inTbilisi)).toContain(`until ${may31} (v3)`);
      expect(markLine(overTheAPI)).toContain(`until ${may31} (v3)`);
    }
    setZone('Asia/Tbilisi');
  });
  it('falls back to UTC for a zone this browser does not know', () => {
    expect(markLine({ ...overTheAPI, until_zone: 'Mars/Olympus' })).toContain(`until ${may31} (v3)`);
  });
  it('offers tomorrow here as the first day, not UTC tomorrow', () => {
    // 30 November, 01:00 in Tbilisi; still 29 November in UTC.
    expect(dateBounds(new Date('2026-11-29T21:00:00Z'))).toEqual({ min: '2026-12-01', max: '2028-11-29' });
  });
});
