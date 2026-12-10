import { goto } from '$app/navigation';
import { api } from './api';
import { recent } from './recent.svelte';
import { ApiError, type User } from './types';

/** Session state, shared across the app.
 *
 * Svelte 5 runes in a .svelte.ts module: one instance, reactive everywhere it
 * is read. */
class Session {
  user = $state<User | null>(null);
  loading = $state(true);
  /** The organisation this instance serves, or '' when it never said. Read
   *  from the public /version endpoint so the login page can show it too. */
  org = $state('');
  /** Whether this instance offers sign-in through its identity provider. */
  sso = $state(false);
  /** Whether /version has answered, so a sign-in page can wait for it before
   *  choosing which way in to put first, rather than flicker between them. */
  versionKnown = $state(false);
  /** Signed out by choice, on this visit: the sign-in page that follows does
   *  not lead back to the page they left, which the next person to sign in
   *  on this browser may have nothing to do with. */
  left = false;

  async load() {
    this.loading = true;
    // Not awaited: whose CoDNA this is should not delay finding out whether
    // anyone is signed in, and a failure here only costs the name.
    fetch('/version')
      .then((r) => r.json())
      .then((v) => {
        this.org = v.org_name ?? '';
        this.sso = v.sso === true;
      })
      .catch(() => {})
      .finally(() => (this.versionKnown = true));
    try {
      const { user } = await api.me();
      this.user = user;
    } catch (err) {
      this.user = null;
      // Anything other than "not logged in" is worth surfacing rather than
      // silently showing a login page.
      if (!(err instanceof ApiError) || !err.isUnauthenticated) throw err;
    } finally {
      this.loading = false;
    }
  }

  async login(email: string, password: string) {
    const { user } = await api.login(email, password);
    this.left = false;
    this.user = user;
  }

  async logout() {
    await api.logout();
    // What this person read lately stays theirs: not left behind for whoever
    // signs in next on this browser.
    recent.clear();
    this.left = true;
    this.user = null;
    await goto('/login');
  }
}

export const session = new Session();
