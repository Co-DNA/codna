import { describe, expect, it } from 'vitest';
import { tagColor, tagFill } from './tagColor';

describe('tagColor', () => {
  it('gives a tag the same fill wherever it is, whatever its case', () => {
    expect(tagColor('runbook')).toBe(tagColor('Runbook'));
    expect(tagColor(' runbook ')).toBe(tagColor('runbook'));
    expect(tagColor('runbook')).toMatch(/^var\(--c-(gray|blue|purple|pink)-bg\)$/);
  });
  it('spreads tags over the four fills and nothing else', () => {
    const seen = new Set(['ops', 'handbook', 'onboarding', 'security', 'billing', 'e2e', 'ops-team', 'draft', 'policy', 'ადამიანები'].map(tagFill));
    expect([...seen].every((f) => ['gray', 'blue', 'purple', 'pink'].includes(f))).toBe(true);
    expect(seen.size).toBeGreaterThan(2);
  });
});
