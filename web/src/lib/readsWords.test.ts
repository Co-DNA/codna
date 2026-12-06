import { describe, expect, it } from 'vitest';
import { agentSaid, anySaid, forPeople, times, toolName, toolRead, toolSaid } from './readsWords';
import { suggesterWords } from './review';
import { isAiVersion, versionWho } from './activity';
import type { Revision } from './types';

describe('what read a page, in words', () => {
  it('counts reads and people as a sentence says them', () => {
    expect(times(1)).toBe('once');
    expect(times(2)).toBe('twice');
    expect(times(31)).toBe('31 times');
    expect(forPeople(1)).toBe('for 1 person');
    expect(forPeople(3)).toBe('for 3 people');
    expect(toolRead({ via: 'mcp:Claude', tool: 'Claude', reads: 31, people: 3, last_at: '' })).toBe('Claude read it 31 times, for 3 people');
    expect(toolName('an AI tool')).toBe('An AI tool');
  });

  it('names the tool a person suggested or edited through, when it is known', () => {
    expect(suggesterWords({ suggested_by: { id: 'd', name: 'Dana', tool: 'Claude' } })).toBe("Dana's Claude");
    expect(suggesterWords({ suggested_by: { id: 'd', name: 'Dana', tool: 'Claude' } }, 'd')).toBe('Your Claude');
    expect(suggesterWords({ suggested_by: { id: 'd', name: 'Dana' } })).toBe("Dana's AI tool");
    expect(suggesterWords({ suggested_by: { id: 'd', name: 'Dana', tool: 'an AI tool' } })).toBe("Dana's AI tool");
    expect(suggesterWords({ suggested_by: { name: 'Digest', agent: 'digest' } })).toBe('Digest, an agent account,');
  });

  it('marks a version a person’s AI tool saved as an AI’s, and names it', () => {
    const rev = { version: 3, title: 'T', address: 'wiki:t', tags: [], change_kind: 'content', created_at: '', author: { id: 'd', name: 'Dana', email: 'd@x' }, via: 'mcp:ChatGPT', tool: 'ChatGPT' } as Revision;
    expect(isAiVersion(rev)).toBe(true);
    expect(versionWho(rev)).toBe("Dana's ChatGPT");
    expect(isAiVersion({ ...rev, via: 'web', tool: undefined })).toBe(false);
    expect(versionWho({ ...rev, via: 'web', tool: undefined })).toBe('Dana');
  });
});

describe('what AI tools said (adr/0057)', () => {
  const claude = { via: 'mcp:Claude', tool: 'Claude', helped: 8, fell_short: 2, people: 4, last_at: '' };
  it('counts a tool’s verdicts, leaving out what it never said', () => {
    expect(toolSaid(claude)).toBe('Claude: helped 8 times, fell short twice, for 4 people');
    expect(toolSaid({ ...claude, fell_short: 0, people: 1, helped: 1 })).toBe('Claude: helped once, for 1 person');
  });
  it('names an agent account', () => {
    expect(agentSaid({ id: 'a', slug: 'docs-bot', name: 'Docs Bot', helped: 0, fell_short: 1, last_at: '' })).toBe('Docs Bot: fell short once');
  });
  it('says whether anything was said', () => {
    expect(anySaid(undefined)).toBe(false);
    expect(anySaid({ by_tool: [], agents: [], notes: [], mine: [] })).toBe(false);
    expect(anySaid({ by_tool: [claude], agents: [], notes: [], mine: [] })).toBe(true);
  });
});
