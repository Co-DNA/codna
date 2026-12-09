// Where a person was going when they were asked to sign in, carried through
// the sign-in page so a link opened from Slack or an email ends at its page
// rather than at Home.

/** A path on this site to go to after signing in, or '/' for anything else.
 *  The same rule as the server's localPath (internal/api/handlers_sso.go): a
 *  sign-in must not be a way to send someone to another origin afterwards.
 *  The sign-in pages themselves are not somewhere to return to, except a
 *  desktop app's /auth/desktop. */
export function returnPath(raw: string | null | undefined): string {
  if (!raw || !raw.startsWith('/') || raw.startsWith('//') || /[\\\r\n]/.test(raw)) return '/';
  let url: URL;
  try {
    url = new URL(raw, 'http://codna.invalid');
  } catch {
    return '/';
  }
  if (url.origin !== 'http://codna.invalid') return '/';
  // The one server page a sign-in comes back to: a desktop app's browser
  // sign-in (docs/adr/0069), which hands the app its code once signed in.
  if (url.pathname === '/auth/desktop') return url.pathname + url.search;
  if (url.pathname === '/login' || url.pathname.startsWith('/auth/')) return '/';
  return url.pathname + url.search + url.hash;
}

/** The sign-in page's address for someone turned away from `here`. */
export function signInPath(here: { pathname: string; search: string; hash: string }): string {
  const back = returnPath(here.pathname + here.search + here.hash);
  return back === '/' ? '/login' : `/login?return=${encodeURIComponent(back)}`;
}

/** Where the single sign-on starts, coming back to `back` afterwards. */
export function ssoPath(back: string): string {
  return back === '/' ? '/auth/sso' : `/auth/sso?return=${encodeURIComponent(back)}`;
}
