import { describe, expect, it } from 'vitest';
import { suggesterWords, toolCall } from './review';
import type { EditSuggestion } from './types';

const base: EditSuggestion = {
  id: 's1',
  document: { id: 'd1', address: 'wiki:support/refunds', title: 'Refunds' },
  suggested_by: { id: 'u-dana', name: 'Dana Ortiz' },
  reason: 'The sync agreed 90 days.',
  edits: [{ op: 'replace', old: 'Within the first three months', new: 'Within the first 90 days' }],
  diff: '',
  status: 'pending',
  base_version: 3,
  current_version: 3,
  created_at: '2026-11-05T09:00:00Z',
};

describe('a suggestion in review', () => {
  it('names whose AI made it', () => {
    expect(suggesterWords(base)).toBe("Dana Ortiz's AI tool");
    expect(suggesterWords(base, 'u-dana')).toBe('Your AI tool');
    expect(suggesterWords({ ...base, suggested_by: { ...base.suggested_by, tool: 'Improve' } }, 'u-dana')).toBe('Your Improve run');
    expect(suggesterWords({ ...base, suggested_by: { ...base.suggested_by, tool: 'Improve' } })).toBe("Dana Ortiz's Improve run");
    expect(suggesterWords({ ...base, suggested_by: { id: 'a1', name: 'Support digest', agent: 'support-digest' } }, 'a1')).toBe(
      'Support digest, an agent account,',
    );
  });

  it('shows the call that made it, by the text its first edit names', () => {
    expect(toolCall(base)).toBe(
      'suggest_edit({ document: "wiki:support/refunds", edits: [{ op: "replace", old: "Within the first three months" }] })',
    );
  });

  it('cuts long text, counts the other edits, and adds a title or tags', () => {
    const long = 'A sentence long enough that the line under a review would wrap twice over.';
    const got = toolCall({
      ...base,
      edits: [{ op: 'insert_after', anchor: long, text: 'More.' }, { op: 'append', text: 'End.' }],
      title: 'Refunds and returns',
      tags: ['support', 'billing'],
    });
    expect(got).toContain('{ op: "insert_after", anchor: "A sentence long enough that the line under a re…" }, and 1 more]');
    expect(got).toContain('title: "Refunds and returns", tags: "support, billing"');
    expect(toolCall({ ...base, edits: [], title: 'New' })).toBe('suggest_edit({ document: "wiki:support/refunds", title: "New" })');
  });
});
