import { describe, expect, it } from 'vitest';
import { commandQuery, commandsFor, findByName, parseCommand, parseSpawn } from './chatCommands';

describe('chat commands', () => {
  const none = { inConversation: false, hasSubs: false, working: false };
  const busy = { inConversation: true, hasSubs: true, working: true };

  it('opens the list only while the first word after / is typed', () => {
    expect(commandQuery('/')).toBe('');
    expect(commandQuery('/sp')).toBe('sp');
    expect(commandQuery('/spawn check')).toBeNull();
    expect(commandQuery('see /new')).toBeNull();
  });

  it('offers what fits where the chat is', () => {
    expect(commandsFor('', none).map((c) => c.name)).toEqual(['new', 'sessions']);
    expect(commandsFor('', busy).map((c) => c.name)).toEqual(['new', 'spawn', 'fork', 'sessions', 'open', 'send', 'wait', 'report', 'stop']);
    // Starts-with first, then holds.
    expect(commandsFor('s', busy).map((c) => c.name)).toEqual(['spawn', 'sessions', 'send', 'stop']);
    expect(commandsFor('po', busy).map((c) => c.name)).toEqual(['report']);
    expect(commandsFor('o', busy).map((c) => c.name)[0]).toBe('open');
  });

  it('reads a command, and leaves anything else a message', () => {
    expect(parseCommand('/spawn check page A')).toEqual({ name: 'spawn', rest: 'check page A' });
    expect(parseCommand('/STOP')).toEqual({ name: 'stop', rest: '' });
    expect(parseCommand('/etc/hosts is odd')).toBeNull();
    expect(parseCommand('/frobnicate now')).toBeNull();
    expect(parseCommand('hello')).toBeNull();
  });

  it('reads /spawn with or without a mode', () => {
    expect(parseSpawn('check A')).toEqual({ brief: 'check A' });
    expect(parseSpawn('--mode read check A')).toEqual({ mode: 'read', brief: 'check A' });
    expect(parseSpawn('--mode=suggest tidy B')).toEqual({ mode: 'suggest', brief: 'tidy B' });
    expect(parseSpawn('--mode loud x')).toHaveProperty('error');
    expect(parseSpawn('')).toHaveProperty('error');
    expect(parseSpawn('--mode read')).toHaveProperty('error');
  });

  it('finds a sub-session by its name, or the start of its name or title', () => {
    const all = [{ name: 'check-a', title: 'Check A' }, { name: 'check-b', title: 'Check B' }, { name: '', title: 'Pricing review' }];
    expect(findByName(all, 'check-b')?.title).toBe('Check B');
    expect(findByName(all, 'CHECK-A')?.title).toBe('Check A');
    expect(findByName(all, 'pricing')?.title).toBe('Pricing review');
    expect(findByName(all, 'nope')).toBeUndefined();
    expect(findByName(all, ' ')).toBeUndefined();
  });
});
