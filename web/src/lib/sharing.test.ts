import { describe, expect, it } from 'vitest';
import { agentTitle, initialsOf } from './sharing';

describe('agentTitle', () => {
  const sam = { id: 's', name: 'Sam Okafor' };
  const nino = { id: 'n', name: 'Nino Beridze' };
  it('names an agent with who answers for it', () => {
    expect(agentTitle('Support digest', [sam], 'n')).toBe('Support digest, agent for Sam Okafor');
  });
  it('says "your agent" to the one person who answers for it', () => {
    expect(agentTitle('Support digest', [nino], 'n')).toBe('Support digest, your agent');
  });
  it('lists several, the asker as "you"', () => {
    expect(agentTitle('Support digest', [nino, sam], 'n')).toBe('Support digest, agent for you and Sam Okafor');
    expect(agentTitle('Digest', [sam, nino, { id: 'g', name: 'Gus' }])).toBe('Digest, agent for Sam Okafor, Nino Beridze and Gus');
  });
  it('is the bare name when nobody the asker knows answers for it', () => {
    expect(agentTitle('Support digest', [], 'n')).toBe('Support digest');
    expect(agentTitle('Support digest', undefined, 'n')).toBe('Support digest');
  });
});

describe('initialsOf', () => {
  it('takes the first and last word', () => {
    expect(initialsOf('Nino Beridze')).toBe('NB');
    expect(initialsOf('Ana Maria de Souza')).toBe('AS');
  });
  it('uses an email before its @', () => {
    expect(initialsOf('dana@codna.local')).toBe('D');
    expect(initialsOf('dana.kapanadze@codna.local')).toBe('DK');
  });
  it('keeps a Georgian letter whole', () => {
    expect(initialsOf('ნინო ბერიძე')).toBe('ნბ');
  });
  it('is a question mark for nothing', () => {
    expect(initialsOf('')).toBe('?');
  });
});
