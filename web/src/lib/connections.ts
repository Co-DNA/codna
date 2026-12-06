import type { Connection, OAuthApp } from '$lib/types';

/** The Connections page's words for a connection: what kind it is, in a
 *  word or two, and how it is doing, at a glance. The details sit behind a
 *  click. */

export type Kind = Connection['kind'];

/** What a person picks first when making one. Google and Microsoft are API
 *  connections that sign in through one of the instance's apps (adr/0032). */
export interface Pick {
  id: string;
  kind: Kind;
  label: string;
  hint: string;
  /** The app a sign-in pick signs in through. */
  app?: string;
  /** What its name starts as; the person may change it. */
  name: string;
}

const PICKS: Pick[] = [
  { id: 'slack', kind: 'slack', label: 'Slack', hint: 'Post to a channel', name: 'slack' },
  { id: 'teams', kind: 'teams', label: 'Teams', hint: 'Post to a channel', name: 'teams' },
  { id: 'incoming', kind: 'incoming', label: 'Incoming address', hint: 'Other apps send to it', name: 'incoming' },
  { id: 'http', kind: 'http', label: 'An API', hint: 'Read it, and call it', name: 'api' },
  { id: 'postgres', kind: 'postgres', label: 'Postgres', hint: 'Read a database', name: 'postgres' },
  { id: 'jira', kind: 'jira', label: 'Jira', hint: 'Read and move issues', name: 'jira' },
  { id: 'webhook', kind: 'webhook', label: 'Webhook', hint: 'Post JSON to an address', name: 'webhook' },
  { id: 'claude-routine', kind: 'claude-routine', label: 'Claude routine', hint: 'Start a routine', name: 'claude-routine' },
];

export const providerName = (a?: OAuthApp) =>
  a ? (a.provider === 'google' ? 'Google' : a.provider === 'microsoft' ? 'Microsoft' : a.name) : '';

/** The picks offered: a Google or Microsoft one for each such app the
 *  instance registered, after the API one. */
export function picks(apps: OAuthApp[]): Pick[] {
  const signIns: Pick[] = apps
    .filter((a) => a.provider === 'google' || a.provider === 'microsoft')
    .map((a, _i, all) => {
      const label = providerName(a);
      const twice = all.filter((b) => b.provider === a.provider).length > 1;
      return {
        id: `app:${a.name}`, kind: 'http' as Kind, app: a.name,
        label: twice ? `${label} (${a.name})` : label,
        hint: `Sign in to ${label}'s APIs`, name: a.provider,
      };
    });
  const at = PICKS.findIndex((p) => p.id === 'http') + 1;
  return [...PICKS.slice(0, at), ...signIns, ...PICKS.slice(at)];
}

/** A name nobody of theirs has yet: the pick's, or it with -2, -3… */
export function freeName(base: string, taken: string[]): string {
  if (!taken.includes(base)) return base;
  for (let n = 2; ; n++) if (!taken.includes(`${base}-${n}`)) return `${base}-${n}`;
}

/** Its kind in a word or two. */
export function kindLabel(c: Pick['kind'] | Connection, apps: OAuthApp[] = []): string {
  if (typeof c !== 'string' && c.oauth_app) {
    return providerName(apps.find((a) => a.name === c.oauth_app)) || 'API';
  }
  const kind = typeof c === 'string' ? c : c.kind;
  return PICKS.find((p) => p.kind === kind)?.label.replace(/^An /, '') ?? kind;
}

export const reads = (k: Kind) => k === 'http' || k === 'postgres' || k === 'jira';

export type Status = 'on' | 'off' | 'sign-in' | 'failing';

/** How it is doing: switched off, waiting to be signed in (again), its posts
 *  failing, or on. */
export function status(c: Connection): Status {
  if (!c.enabled) return 'off';
  if (c.needs_sign_in) return 'sign-in';
  if (c.deliveries?.failing) return 'failing';
  return 'on';
}

export const statusLabel: Record<Status, string> = {
  on: 'On',
  off: 'Off',
  'sign-in': 'Needs sign-in',
  failing: 'Failing',
};
