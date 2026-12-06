import { describe, expect, it } from 'vitest';
import { recency, rowTime } from './time';

describe('recency', () => {
  // Thursday 5 November 2026, mid-afternoon, on the reader's own clock.
  const now = new Date(2026, 10, 5, 15, 30);
  const at = (d: number, h = 9) => new Date(2026, 10, d, h, 0).toISOString();

  it('groups by the reader’s calendar: today, the six days before, earlier', () => {
    expect(recency(at(5, 0), now)).toBe('today');
    expect(recency(at(5, 15), now)).toBe('today');
    expect(recency(at(4, 23), now)).toBe('week');
    // Six days back is the past week; seven is not.
    expect(recency(new Date(2026, 9, 30, 0, 0).toISOString(), now)).toBe('week');
    expect(recency(new Date(2026, 9, 29, 23, 59).toISOString(), now)).toBe('earlier');
  });

  it('writes a time for a row: the hour today, the weekday this week, the date before', () => {
    expect(rowTime(at(5, 14), now)).toMatch(/14|2/);
    expect(rowTime(at(2), now)).toBe(new Date(2026, 10, 2).toLocaleDateString(undefined, { weekday: 'short' }));
    expect(rowTime(new Date(2026, 8, 12).toISOString(), now)).toBe(new Date(2026, 8, 12).toLocaleDateString(undefined, { day: 'numeric', month: 'short' }));
  });
});
