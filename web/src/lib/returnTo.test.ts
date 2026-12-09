import { describe, expect, it } from 'vitest';
import { returnPath, signInPath, ssoPath } from './returnTo';

const at = (href: string) => new URL(href, 'https://codna.example');

describe('the page to return to after signing in', () => {
  it('keeps a page on this site, with its query and heading', () => {
    expect(returnPath('/d/wiki:handbook')).toBe('/d/wiki:handbook');
    expect(returnPath('/browse?space=output&path=campaigns')).toBe('/browse?space=output&path=campaigns');
    expect(returnPath('/d/wiki:handbook#leave')).toBe('/d/wiki:handbook#leave');
    expect(returnPath('/d/wiki:გვერდი/ახალი')).toBe(at('/d/wiki:გვერდი/ახალი').pathname);
  });

  // Mirrors TestSSOOnlyReturnsToThisSite (internal/api/sso_test.go).
  it('goes Home for anything that is not a path here', () => {
    for (const raw of [null, undefined, '', 'd/wiki:handbook', 'https://evil.test/x', '//evil.test/x',
      '/\\evil.test', 'javascript:alert(1)', '/a\nb']) {
      expect(returnPath(raw)).toBe('/');
    }
  });

  it('never returns to the sign-in pages', () => {
    expect(returnPath('/login')).toBe('/');
    expect(returnPath('/login?return=%2Fd%2Fwiki%3Ahandbook')).toBe('/');
    expect(returnPath('/auth/callback?code=x')).toBe('/');
    expect(returnPath('/auth/desktop?port=5123&challenge=abc&state=s1')).toBe('/auth/desktop?port=5123&challenge=abc&state=s1');
  });
});

describe('the sign-in page for someone turned away', () => {
  it('remembers where they were going', () => {
    expect(signInPath(at('/d/wiki:handbook?v=3#leave'))).toBe('/login?return=%2Fd%2Fwiki%3Ahandbook%3Fv%3D3%23leave');
  });

  it('says nothing for Home', () => {
    expect(signInPath(at('/'))).toBe('/login');
  });

  it('round-trips through the query', () => {
    const login = at(signInPath(at('/browse?space=output&path=campaigns/daily')));
    expect(returnPath(login.searchParams.get('return'))).toBe('/browse?space=output&path=campaigns/daily');
  });
});

describe('the single sign-on link', () => {
  it('carries the page along', () => {
    expect(ssoPath('/')).toBe('/auth/sso');
    expect(ssoPath('/d/wiki:handbook#leave')).toBe('/auth/sso?return=%2Fd%2Fwiki%3Ahandbook%23leave');
  });
});
