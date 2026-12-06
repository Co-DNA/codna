import { describe, expect, it } from 'vitest';
import { acceptedBy, isAiVersion, versionVerb, versionWho } from './activity';
import type { Revision } from './types';

const rev = (extra: Partial<Revision>): Revision => ({
  version: 2, title: 'Refunds', address: 'wiki:support/refunds', tags: [], change_kind: 'content',
  created_at: '2026-11-05T09:00:00Z', ...extra,
});
const nino = { id: 'u-nino', name: 'Nino Beridze', email: 'nino@example.test' };

describe('a version in the Activity panel', () => {
  it('is a person’s, named, or yours', () => {
    const r = rev({ author_id: nino.id, author: nino });
    expect(isAiVersion(r)).toBe(false);
    expect(versionWho(r)).toBe('Nino Beridze');
    expect(versionWho(r, 'u-nino')).toBe('You');
    expect(versionVerb(r)).toBe('edited it');
  });

  it('is an AI’s when a suggestion was accepted into it, and says who accepted it', () => {
    const r = rev({ author_id: nino.id, author: nino, suggestion: { suggested_by: { id: 'u-dana', name: 'Dana' }, reason: 'Clearer.', edits: [] } });
    expect(isAiVersion(r)).toBe(true);
    expect(versionWho(r)).toBe("Dana's AI tool");
    expect(acceptedBy(r)).toBe('Nino Beridze accepted it.');
    expect(acceptedBy(r, 'u-nino')).toBe('You accepted it.');
  });

  it('is not an AI’s when an automation’s script suggested the change, and names the automation', () => {
    const r = rev({ author_id: nino.id, author: nino, suggestion: { suggested_by: { id: 'u-dana', name: 'Dana', automation: 'campaign-numbers' }, reason: 'November added.', edits: [] } });
    expect(isAiVersion(r)).toBe(false);
    expect(versionWho(r)).toBe("Dana's automation campaign-numbers");
    expect(versionWho(r, 'u-dana')).toBe('Your automation campaign-numbers');
  });

  it('is an AI’s when an agent account wrote it', () => {
    const r = rev({ change_kind: 'create', author_id: 'a1', author: { id: 'a1', name: 'Support digest', email: '', agent: 'support-digest' } });
    expect(isAiVersion(r)).toBe(true);
    expect(versionWho(r)).toBe('Support digest, an agent account,');
    expect(versionVerb(r)).toBe('created it');
  });

  it('is CoDNA’s when nobody is recorded, and someone’s when they have left', () => {
    expect(versionWho(rev({}))).toBe('CoDNA');
    expect(versionWho(rev({ author_id: 'gone' }))).toBe('Someone');
  });
});
