import { describe, expect, it } from 'vitest';
import { freeName, kindLabel, picks, status } from './connections';
import type { Connection, OAuthApp } from './types';

const base = { enabled: true } as Connection;

describe('a connection at a glance', () => {
  it('is off before anything else, then needs signing in, then failing', () => {
    expect(status({ ...base, enabled: false, needs_sign_in: 'x' })).toBe('off');
    expect(status({ ...base, needs_sign_in: 'not signed in', deliveries: { failing: true } as Connection['deliveries'] })).toBe('sign-in');
    expect(status({ ...base, deliveries: { failing: true } as Connection['deliveries'] })).toBe('failing');
    expect(status(base)).toBe('on');
  });

  it('names its kind in a word, and one that signs in by its provider', () => {
    const apps = [{ name: 'gw', provider: 'google', scopes: [] }] as unknown as OAuthApp[];
    expect(kindLabel('http')).toBe('API');
    expect(kindLabel('incoming')).toBe('Incoming address');
    expect(kindLabel({ ...base, kind: 'http', oauth_app: 'gw' }, apps)).toBe('Google');
  });
});

describe('making one', () => {
  it('offers Google and Microsoft only where an app for them is registered', () => {
    expect(picks([]).map((p) => p.id)).not.toContain('app:gw');
    const apps = [
      { name: 'gw', provider: 'google', scopes: [] },
      { name: 'any', provider: 'oauth2', scopes: [] },
    ] as unknown as OAuthApp[];
    const ids = picks(apps).map((p) => p.id);
    expect(ids).toContain('app:gw');
    expect(ids).not.toContain('app:any');
    expect(ids.indexOf('app:gw')).toBe(ids.indexOf('http') + 1);
  });

  it('starts its name as one not taken', () => {
    expect(freeName('slack', [])).toBe('slack');
    expect(freeName('slack', ['slack', 'slack-2'])).toBe('slack-3');
  });
});
