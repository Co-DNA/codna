# 0047 · A Jira connection pages its own search

**Status:** Accepted · 2026-11-14; built. It adds a kind of connection to the sources of
[0025](0025-people-own-connections.md) and the calls of
[0028](0028-scripts-call-the-apis-they-read.md), and keeps their rules: sealed secrets, owners and
shares, the read limits, writes only where the owner allows them.

## Context

Automations read Jira issues, and will move them. Until now the only way was an `http` source:

- **The owner made the credential by hand.** Jira Cloud signs in with an account's email and an API
  token as HTTP Basic, so the owner had to base64 `email:token` themselves and paste it as an
  `Authorization` header.
- **A read was at most one page.** Jira's search gives at most 100 issues a request, and a source is
  read once, before the run; reads cannot chain. Scripts split their JQL into date buckets, ten reads
  of 100 at most, which overflow as the issues grow.
- **A transition needs an id that differs per project.** ENG's transition 61 is not OPS's. A script
  could not move an issue "to In Testing" without knowing the id for that project, from where the
  issue is now.

## Decision

**CoDNA has a `jira` connection: a Jira Cloud site, signed in to with an email and API token, whose
search CoDNA pages itself as one read, and which takes transitions by status name and comments.**

### Making one

- Its owner gives the site (`your-team.atlassian.net`, or a URL on it), the account's email and an
  API token. CoDNA builds `Authorization: Basic …` and seals it with the site, as every connection's
  URL and header are. Nobody reads either back; a change may give a new token or email alone.
- Making or changing it signs in: CoDNA asks Jira `GET /rest/api/3/myself` and refuses credentials
  Jira won't take. The display name Jira gives is the connection's `signed_in_as`, as a signed-in
  OAuth connection shows whose account it acts as. The Test button asks again and shows it.
- **A token Jira refuses (401) stops the connection.** Its `needs_sign_in` says so, its owner is told
  once, and reads fail saying so, until a new token is given or a test that Jira takes starts it
  again. A token that has been revoked fails every run the same way, so telling the owner once and
  stopping beats failing quietly every morning.

### Reading

```js
source('jira', { jql: 'assignee = currentUser()', fields: ['duedate'], max: 2000 })
```

- CoDNA pages `POST /rest/api/3/search/jql` with `nextPageToken`, 100 at a time, until Jira says it
  is the last page or `max` issues are read. It is one read, inside the read's 30 seconds, 5 MB and
  10,000 rows. `max` is 1,000 unless given, and at most 10,000.
- The answer is `{ rows, total, truncated }`. Each row is flattened: `key, summary, project, type,
  status, category` (the status's category), `priority, assignee, reporter, labels` (joined),
  `created, updated, resolved` (dates as YYYY-MM-DD). When the read names `fields`, those are asked
  for too and each row carries `fields` as Jira sent them; otherwise rows stay small.
- `total` is how many issues there are: the rows read when nothing was cut, and Jira's approximate
  count when the read stopped at `max` (Jira's search no longer counts).
- `{ path, query }` reads anything else beneath the site, as an http source does.

### Writing back

```js
actions.call('jira', { transition: { key: 'ENG-42', to: 'In Testing' } })
actions.call('jira', { comment: { key: 'ENG-42', body: 'Ready for review.' } })
```

- Only once its owner lets scripts send POST ("Let scripts move issues and comment on them"), as an
  http connection's methods are allowed. Both are POSTs, made after the run, in order, with `then`
  as any call has.
- **A transition is resolved as the call is made**: CoDNA asks `GET /issue/{key}/transitions` and
  takes the transition that reaches that status (or, failing that, one so named) from where the
  issue is now. Scripts never hard-code ids. One that can't move there fails, naming where it can.
- A comment's text becomes Jira's document format, a paragraph for each part between blank lines.
- `{ method, path, body }` still calls anything else beneath the site.

### Not now

"Sign in with Atlassian" (OAuth 2.0 3LO) through the instance's OAuth apps
([0032](0032-a-connection-can-sign-in-with-oauth.md)) is the second step. It needs an Atlassian OAuth app, and its base
address is `api.atlassian.com/ex/jira/<cloudId>`, so signing in would look the cloudId up. The
reading and calling above stay as they are.

## Consequences

- An automation that read Jira in date buckets reads it in one `source()`.
- A Jira connection's token sits where every connection's secret does, and is never in a run's
  record, a log, `list_connections` or the audit, which tests check.
- Jira Data Center, which signs in with a personal access token as a bearer, is not covered: an
  http source still reaches it.
