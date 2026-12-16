# Automations

> Status: built. The sandbox, event, scheduled and incoming triggers, propose-then-validate, run records,
> auto-disable, a cascade bound, manual and dry runs, and posts to connections all exist; nine MCP
> tools, an Automations page and a page for each automation expose them.
> Where the implementation departed from this design, the section says so.

Sharing everything tagged `runbook` with the ops team is a one-time action. Making it *keep*
happening is a script. (Sharing a *folder* needs no script: a folder share stands, and shares what
is put there later — see [adr/0014](adr/0014-standing-folder-shares.md).) Automations are how continuous behaviour enters CoDNA without adding a rule
engine that grows a new option every quarter.

Scripts are JavaScript. In practice a user asks their agent to write one:

> *"whenever a document gets tagged `runbook`, share it with the ops team"*

and the agent writes the script, registers it **switched off**, explains what it will do, and enables
it once the person agrees. Registering disabled is the default over MCP: a script nobody has read
should not start acting on their documents because an agent decided it should. From the chat in
CoDNA it is not only the default: an automation made there is always switched off, and its person
switches it on from its page ([chat.md](chat.md)).

## Why scripts rather than declarative rules

A condition→action DSL is safer and simpler on day one, and then someone wants "unless it is already
shared", "only in the `wiki` space", "and notify the author", "but not on weekends" — and the format
grows into a language with no debugger, no tests, and no documentation. JavaScript starts where that
ends up, is what agents write most fluently, and is a language users can read back to check what
their agent actually did. See [adr/0007](adr/0007-quickjs-sandbox.md).

## Triggers

Three kinds of automation, one script contract: on an event in CoDNA, on a schedule, and on a
request another app sends.

### Event-driven

Fires from the outbox ([architecture.md](architecture.md#the-event-spine)).

| Family | Triggers | Subject in context |
|---|---|---|
| Document lifecycle | `document.created`, `document.updated`, `document.moved`, `document.deleted`, `document.restored` | the document |
| Access | `access.granted`, `access.revoked` | document + recipient |
| Link graph | `link.became_stale`, `link.became_broken` | the **linking** document — its author is the one who can act |
| Comments | `comment.created` | the page commented on; `event.comment` is the comment: `id`, `thread`, `text`, `quote`, `reply`, and `mentions` (each `id`, `email`, `name`, and `agent: true` for an agent) ([adr/0048](adr/0048-a-page-can-be-commented-on.md)) |
| Questions | `question.put`, `question.reminder` | none; `event.question` is the question, for automations whose owner may see it: `id`, `url`, `text`, `answers`, `who`, `asked_by`, `to`, `waiting_on` (each `email`, `name`), `due`, `status`, `asked_at`, `draft` (whether it has one), and `data` on the asker's side ([adr/0045](adr/0045-a-question-is-answered-once-and-the-answer-goes-back.md#notices-are-an-automations-amended-2026-11-17)) |
| Checks | `document.checked` | the wiki page whose check changed: checked, marked outdated, a mark taken off, or the check ran out (the hourly run). `event.check` is `{ state, was, checked, outdated, mark }`: where the page stands and stood before, and the mark that moved it, `mark.kind` being `checked`, `unchecked`, `outdated`, `cleared` or `expired`, with its `by`, `via`, `reason`, `until` (and `until_zone`, the zone its day is in) and `version` ([checks.md](checks.md)) |
| What AI tools said | `document.feedback` | the wiki or output page an AI tool said helped, or fell short; `event.feedback` is `{ verdict, note, tool, version }`, with `agent` for an agent account. No person: who a tool spoke for is not named ([adr/0057](adr/0057-an-ai-tool-says-whether-a-page-helped.md)) |
| What AI tools could not find | `gap.reported` | none; `event.gap` is `{ id, topic, folder, status, reports, people, tools, reopened }`, with no person, for automations whose owner can read a page in the folder. A scope's space and folder apply; one with tags or a page never matches ([gaps.md](gaps.md)) |
| What a page keeps | `state.changed` | the page whose state changed; `event.state` is `{ changes: [{ key, value }], drawing }`: each key as it now is (`null` when taken out, the sum for an `add`), and the drawing's file name when a drawing asked. `actor` is who changed it. One request is one event, however many keys it changed ([adr/0055](adr/0055-an-outside-service-works-as-an-app.md)) |
| A chat session ended | `session.ended` | none; `event.session` is `{ id, name, title, mode, state, reason, answer, pages: [{ address, title }], changed, costMicros, conversation, from }`: one of the owner's chat sub-sessions, or a session an AI tool started over MCP, ended, and this is its report. Only its owner's automations hear it, and only those with no scope ([chat.md](chat.md), [adr/0070](adr/0070-chat-answers-run-on-the-server-and-a-person-keeps-several-sessions.md)) |

The list is closed and checked at registration, and a test asserts that every trigger registration
accepts is one something emits. An automation on an event nothing emits registers cleanly and never
runs, and that failure looks exactly like a script bug. Two link triggers were accepted and emitted
by nothing until that test was written.

Ingestion has no trigger of its own. An ingested document emits `document.created` like every other
creation path — a separate event type meant every consumer needed a case for it, and the ones
without one silently skipped ingested documents. Scope an automation to `{ space: 'raw' }` to react
to new source material.

`access.granted` is the one that closes the loop on your inbox: a script owned by *you*, firing when
*you* receive a document, can file it, tag it, or raise a notification worded however you like.

`state.changed` is how a dashboard starts work: a click remembers a request in the page's state
([dashboards.md](dashboards.md#what-it-keeps)), and an automation scoped to that page runs at once,
reads the request in `event.state`, and decides what to call. The drawing only remembers; what is
sent where is its owner's script. A script cannot change a page's state (it keeps its own with
`actions.remember`), so a run raises no `state.changed` and cannot loop on one.

```js
// trigger: state.changed   scope: { document: 'output:studio/requests' }
export default function ({ event, actions }) {
  const asked = event.state.changes.find((c) => c.key === 'request')
  if (!asked || !asked.value) return
  actions.call('video-studio', { method: 'POST', path: '/jobs', body: asked.value })
}
```

A `scope` pre-filter (`{space, pathPrefix, tags, document}`) is evaluated in SQL before the sandbox starts, so
an automation scoped to `runbook` costs nothing on the thousands of events that do not match. Every
field given must match:

| Scope | Matches | Over MCP |
|---|---|---|
| `space` | documents in that space | `scope_space` |
| `pathPrefix` | a folder **and every folder beneath it**: `se` matches `se` and `se/proposals`, never `se-old` | `scope_path` |
| `tags` | documents carrying **all** of them | `scope_tags` |
| `document` | **one page**, given as an address or id, which must be one the owner can read. Kept by id, so the page moved stays in scope. For event automations | `scope_document` |

`pathPrefix` was a string prefix until 2026-10-14, so `se` also fired for `se-old`. Scopes stored
with a trailing slash (`se/`) match the same folder as `se`.

### Scheduled

Fires from a cron tick. A five-field cron expression plus an IANA timezone.

```
schedule: '0 9 * * 1'   timezone: 'Asia/Tbilisi'
```

`next_run_at` is computed with `adhocore/gronx` and **stored in Postgres**, not held by an
in-process scheduler. Due automations are claimed with `FOR UPDATE SKIP LOCKED`, so running several
replicas neither double-fires nor drops a tick.

A scheduled run has **no subject document**. That is precisely why the capability API includes
reads — see below.

**Its period.** Each tick says which period it stands for: `event.due`, when it was due, and
`event.previous`, when the tick before it was due, both in UTC. A script that reports on what
happened from `previous` until `due` covers each period once, in the schedule's own time zone,
whatever the schedule skips: a run at 08:30 on weekdays in Tbilisi covers 08:30 the day before,
and on Monday it covers Friday's. A tick run by hand stands for the latest tick due by then, and
`at` runs it as of a time that has passed, to try it on a period that had something in it.

### From another app

Fires when another app sends to an **incoming connection**'s address
([adr/0027](adr/0027-other-apps-start-automations.md)): a form, Stripe, GitHub, n8n, anything that
can POST. The automation's kind is `incoming`, and `from` names the connection it listens to, looked
up as its owner the way a post's connection is: their own, else one shared with them, else the
instance's. It is kept by the connection's id, so renaming one breaks nothing. Several automations
may listen to one connection, and each runs on every request.

```
create_automation  name: file-sign-ups  from: signup-form
```

An incoming connection is made on the Connections page, like any other, and CoDNA makes its
address: `https://acme.codna.me/in/` and 43 random characters. Whoever has the address can send to
it, so the address is the credential. Only its owner is shown it, whenever they open the
connection; never over MCP, never to those it is shared with, never to management. **New address**
stops the old one at once.

The script is given the request as `event.request`, and `event.id` is the request's:

| Field | What it is |
|---|---|
| `from` | how the owner names the connection |
| `method` | always `POST` |
| `contentType` | as the app sent it |
| `query` | the address's query, each name to its first value |
| `headers` | lowercased, one line each, without `authorization`, `cookie` or what CoDNA's proxies add |
| `body` | the JSON, or a form's fields |
| `text` | anything else, as it came |

An app is answered before anything runs:

| Answer | When |
|---|---|
| 202 | taken: kept, and its runs queued |
| 200 | a retry, while the first is kept, and nothing runs. Where a signature is checked, a retry is told by what the signature covers: the signed `Webhook-Id` or `Svix-Id`, a Stripe event's `id`, and for GitHub and a plain HMAC, which sign only the body, the same body. Where none is, by the `Webhook-Id`, `Svix-Id`, `X-GitHub-Delivery` or `Idempotency-Key` it carries |
| 404 | no such address, an address replaced, a connection switched off, or connections switched off on the instance: all the same, so an address can't be probed |
| 401 | the connection checks a signature, and this one is missing, does not match, or was made more than 5 minutes ago |
| 405 | anything but a POST |
| 400 | a body that is not what its content type says |
| 413 | more than 1 MB |
| 415 | a file, or a body that is not text |
| 429 | more than 60 a minute to one connection, with `Retry-After` |

Every request is kept for 7 days, with its answer and the runs it started; a refused one without
its body, and with why it was refused. A request is kept even when no automation listens yet. That is how one is written: make
the connection, give the app its address, send the app's test event, and the owner's agent reads
what arrived in `list_connections` (`latest_request`, its body cut at 16 KB) and writes the script
for it. On the Connections page, **What arrived** lists the latest. Each run keeps the request it was
given in its record, cut at 64 KB, for 30 days.

The owner's use of the connection is checked on every run. Unshared, switched off, or removed, the
next request is recorded as a failed run saying why, and the script does not run; enough of those
switch the automation off, as any failure does.

**Checking who sent it.** Without a check, the address is the credential, as it is for n8n's,
Zapier's and Slack's own. Where the app signs what it sends, the connection can check that too, with
the secret the app gives, pasted on its page (`codna connections add --signature` for management).
Then a request it did not sign is refused, even from someone who has the address:

| Signature | Its header | Signed |
|---|---|---|
| `github` | `X-Hub-Signature-256` | `sha256=` and the hex HMAC-SHA256 of the body |
| `stripe` | `Stripe-Signature` | `t=` a time and `v1=` the hex HMAC of `t.body`; the secret is the endpoint's `whsec_…` as it is |
| `standard-webhooks` | `webhook-id`, `webhook-timestamp`, `webhook-signature` (or Svix's `svix-*`) | `v1,` and the base64 HMAC of `id.timestamp.body`; the key is the base64 after `whsec_`. Resend, Clerk, Svix and others |
| `hmac-sha256` | one the owner names | the HMAC of the body, hex or base64, with or without `sha256=`. Shopify, Typeform and others |

Where a scheme signs a time, a request signed more than 5 minutes from now is refused too, so one
can't be replayed. The signature's header never reaches the script. The secret is sealed like any
connection's and never shown again; a new secret alone keeps the scheme, and a new scheme needs its
secret. Slack signs too, but expects an answer to its first request, which is still open.

## The script contract

One default export. Called with a single context object.

```js
export default function ({ event, doc, actor, recipient, codna, actions }) {
  // …
}
```

| Field | Present when | What it is |
|---|---|---|
| `event` | always | `{ type, at, id }` — `type` is `'schedule.tick'` for scheduled runs, which also have `due` and `previous`: [their period](#scheduled); `'request.received'` for an incoming one, which also has `request`: [what was sent](#from-another-app) |
| `doc` | event-driven | The subject document, frozen — see below |
| `actor` | event-driven | Who caused the event: `{ id, email, name }` |
| `recipient` | `access.*` only | Who gained or lost access: `{ id, email, name }` |
| `codna` | always | Bounded reads |
| `actions` | always | Proposed mutations |
| `inputs` | with an `inputs` export | What its sources answered, read before the run: [Sources](#sources-data-read-before-a-run) |
| `state` | always, `{}` until a run keeps something | What earlier runs kept, frozen; also given to `inputs`: [What it keeps](#what-it-keeps-between-runs) |

A script runs in strict mode, as the module it is written as would. `event`, `doc`, `inputs` and
`state` are frozen, so a write to them throws, and the run fails saying so: copy what you change,
such as `JSON.parse(JSON.stringify(state.days))`. An undeclared name is an error, not a global.
Until 2026-11-06 scripts ran sloppy, and such a write was dropped without a word while the run said
ok.

A script is compiled when it is registered, changed or switched on, and refused then if it cannot
run: a syntax error, with its line, no default export, or an `async` one. Its top-level code runs
for that check, under the same limits as a run; the function it exports is not called. Until
2026-10-24 a script that did not compile was stored, and failed on the first event it met.

### The document a script sees

`doc`, and every document `codna.find` and `codna.get` return, has exactly these fields;
`codna.backlinks` returns only `id`, `address`, `title` and `space` of each. Grants and anything
else about who can see a document never cross into the sandbox.

| Field | Example |
|---|---|
| `id` | `'01a12a86-14ae-77d5-9f34-6758bd5e8fd8'` |
| `address` | `'wiki:se/proposals/radium-offer'` — what a share, a tag or `codna.get` takes |
| `space` | `'wiki'` |
| `path` | `'se/proposals'` — the folder, `''` at the top of a space |
| `slug` | `'radium-offer'` |
| `title` | `'Radium offer'` |
| `tags` | `['proposal']` |
| `status` | `'active'`, `'draft'` or `'archived'` |
| `version` | `7` |
| `content` | the markdown body; on `codna.find` only with `includeContent: true` |
| `createdBy` | the owner's id |
| `createdAt`, `updatedAt` | RFC 3339 times |
| `state` | what a dashboard keeps of what people changed in it ([dashboards.md](dashboards.md#what-it-keeps)), by key; on `codna.get` only, and left out when it keeps nothing |
| `check` | a wiki page's check ([checks.md](checks.md)): `{ state, checked: { by, at, until, version }, outdated: { by, at, version, reason } }`, `state` being `checked`, `expired`, `outdated` or `unchecked`; on `doc`, `codna.get` and `codna.find`, and left out outside the wiki |

### Reads

```js
codna.find({ space, pathPrefix, tags, updatedBefore, updatedAfter, status, check, limit })  // → [doc]
codna.get('wiki:engineering/onboarding')                                             // → doc | null
codna.backlinks(docId)                                                               // → [doc]
codna.gaps({ pathPrefix, status, limit })  // → what AI tools could not find, in folders the owner reads (gaps.md)
codna.mediaLink('raw:2026/11/intro', { expires: '2h' })  // → a stand-in for a call | null; see below
```

Synchronous host calls. **Executed as the automation's owner**, through the same ACL-filtered path
as any search by that user, and capped at 200 rows per call with a budget of 20 calls per run.

Scoping reads to the owner is not a detail. Without it, anyone could write a scheduled script
that walks the entire knowledge base and reports it back — a complete bypass of the permission
model, wearing the costume of a convenience feature.

### Actions

```js
actions.share(principal, permission)      // 'dana@example.com' | 'group:ops' ; 'read' | 'write'
actions.unshare(principal)
actions.addTag(tag)
actions.removeTag(tag)
actions.notify(principal, message)
actions.suggestLink(targetRef, rationale)
actions.markOutdated(reason)              // a wiki page is wrong; see below
actions.log(message)                      // to automation_runs.logs
actions.post(connection, payload)         // to a connection, after the run; see below
actions.call(connection, request, { then })    // to an API connection, after the run; see below
actions.import(connection, request, { then })  // a file kept as a recording, after the run; see below
actions.email(principal, subject, body)   // to members, after the run; see below
actions.write({ into, title, content })   // a page in output, as the owner; see below
actions.write({ into, data })             // a dashboard's datasets in output; see below
actions.write({ into, title, content, data, drawing })  // a page drawn as a dashboard; see below
actions.ask(prompt, { into, documents, title })  // the automation's model writes the page; see below
actions.suggestEdit(page, edits, reason, { title, tags })  // a change for the page's editors; see below
actions.putQuestion({ to, text, answers, draft, not, due, data }, { then })  // people decide; see below
```

Actions default to the subject document; an explicit `{ document: ref }` targets another.
A notification about a document reaches only those who can read it, and their inbox links to the
page; one that would reach nobody who can is refused. Those a share earlier in the run gives the
page to count.

### Writing a page

`actions.write({ into: 'output:reports/campaigns/2026-10-28', title: 'Campaigns, 28 October', content })`
puts a page at `into` as the automation's owner ([adr/0026](adr/0026-scripts-ask-a-model.md)): it
makes the page, or saves a new version of the one there. That is how a report that needs no model
is written: the script builds the Markdown from what its [sources](#sources-data-read-before-a-run)
answered. A write is checked with the rest of a run's actions and refused, with the reason, when
`into` is not in `output`, the content is empty or more than 256 KB, or a page is there that the
owner cannot edit. A title is kept as it is when none is given; a new page without one takes its
slug. The page's history names the automation ("Written by the automation “Daily campaigns”"), and
a run's record keeps the page's address, title and size, not its text. A dry run says whether it
would write, and says "already" when the page holds that text. The page is private to its owner,
as any is; a standing folder share on its folder is how a report reaches the people it is for.

**A dashboard's numbers.** With `data` in place of `content`, a write changes the named datasets of
a [dashboard](dashboards.md) and leaves the rest of its page as it is: its description, its drawing,
any dataset not named ([adr/0036](adr/0036-a-page-can-be-a-dashboard.md)).

```js
actions.write({ into: 'output:dashboards/campaigns', data: { stats: inputs.stats.rows, old: null } })
```

Each name is a dataset (letters, digits, `-` and `_`); its value replaces the page's block of that
name, or is added at the end, and `null` takes one out. The page must already be there, in `output`;
publishing the dashboard is what makes it. It is written as the page is when the run is applied, so
a version saved since the run was checked is written into, not over, and data the page already
holds makes no version: the run, and a dry run, say it holds it already. The page's history says
"Data refreshed by the automation “…”", and the run's record keeps which datasets and how many bytes,
not the numbers.

**A page drawn as a dashboard.** With `drawing`, the page a write makes is a dashboard of its own:
its `content`, the drawing that the page named by `drawing` shows, copied onto it, and its `data`
([adr/0037](adr/0037-a-script-draws-its-pages-as-dashboards.md)). A daily report can be drawn like
the dashboard its owner published once, each day's page with its own numbers:

```js
actions.write({
  into: 'output:campaigns/daily/' + day, title: 'Campaigns, ' + day,
  content: intro + '\n\n![Campaigns](dashboard.html)\n\n' + tables,
  data: { summary, sends },
  drawing: 'output:campaigns/dashboard',
})
```

- **The drawing is copied, not shared.** It becomes the page's own file, so the page keeps drawing
  what it drew even after the one it was copied from changes. A page written again after that gets
  the new drawing as a new file, and its history still shows the old one.
- **Only a drawing the owner published.** The page at `drawing` must be one the owner can read, and
  the drawing it shows now one they published themselves: a drawing is code that is handed the data
  of the page it is on, so one somebody else wrote is not run on the owner's pages. To use a
  colleague's, publish it again as your own.
- **Where it is drawn.** An image of an `.html` file on a line of its own in `content`, such as
  `![Campaigns](dashboard.html)`, is where the drawing goes; without one, it goes after the content.
  The datasets follow under `## Data`.
- **The rest is as publishing.** `content` is needed and replaces the page's text. A dataset given
  replaces the block of that name and `null` takes one out, while one not given stays as the page
  has it. A page that holds all of this already gets no new version: the run and a dry run say so.
  The whole page is at most 256 KB.

Every version a script writes names the automation (`document_revisions.automation_id`), and a
dashboard says under it which automation keeps its numbers current, and when it last did.

### Suggesting a change

```js
actions.suggestEdit('wiki:campaigns/welcome-series', [
  { op: 'replace_section', section: 'Numbers', text: table },
], 'November added from the daily reports')
```

A script writes only in `output`, but it can suggest a change to any page its owner can read
outside `raw` ([adr/0035](adr/0035-a-script-suggests-changes.md)). The change is an ordinary
[suggested change](adr/0024-suggested-edits.md): it waits in the inbox of everyone who can edit the
page, and on the page, until one of them accepts or rejects it. The edits are
`edit_document`'s (`replace`, `insert_after`, `insert_before`, `append`, `replace_section`,
`delete_section`); a fourth argument may give a new `title` or `tags`. The reason is required:
reviewers read it first.

It is checked with the rest of a run's actions, against the page as it is then, and refused with
the reason when there is no reason, the page is not visible or is in `raw`, an edit does not apply,
or nothing would change. The same change suggested again, while it waits or once decided, changes
nothing: a rejected change stays rejected. A run suggests at most ten changes, and the limits on
suggestions waiting hold. A dry run shows the diff each would make, as reviewers will see it, and
the run's record keeps it. Reviewers see who suggested it and which automation ("Dana's automation
campaign-numbers"), and so does the page's history once it is accepted; it is not marked as an
AI's writing.

### Marking a page outdated

```js
actions.markOutdated('Step 3 names the old build server; deploys go to the new one since 2026-11-20.',
  { document: 'wiki:ops/deploy-runbook' })
```

A script marks a wiki page outdated, with what is wrong, as its owner, named with the automation
("Dana's automation deploy-watch"), as a suggested change is ([checks.md](checks.md)). The page's
owner and whoever last checked it are told. It is checked with the rest of a run's actions and
refused with the reason when there is none, the page is not visible, or it is not in the wiki. A
run marks at most twenty pages. A script never marks a page checked: a check means a person looked.
`codna.find({ check: 'expired' })` finds the pages whose check ran out, and `document.checked` runs
a script when any page's check changes.

### Putting a question to people

```js
export default function ({ event, actions }) {
  if (event.type === 'question.answered') {
    if (event.answer.answer === 'Send it') {
      actions.call('mail', { method: 'POST', path: '/send', body: { text: event.answer.draft, ticket: event.then.ticket } })
    }
    return
  }
  actions.putQuestion({
    to: ['group:support-leads'], text: 'A customer was charged twice. Send this reply?',
    draft: letter, not: [event.actor.email],
    answers: [{ label: 'Send it', changes: true }, { label: "Don't send", comment: true }],
  }, { then: { ticket: 4471 } })
}
```

When work must wait for a person's decision, a script puts a question to people or a group as the
automation's owner ([adr/0045](adr/0045-a-question-is-answered-once-and-the-answer-goes-back.md)).
One of them answers it once, in CoDNA's web pages: from a group, the first answer counts. An answer
can need a `comment`, or carry the `draft` as the person corrected it (`changes`). `not` names people
who may not answer, even in a group it is put to, such as whoever started the work. `due` is a time
from an hour to 30 days ahead; the people asked are reminded once before it, and at it the question
expires.

The answer runs the same automation again, with `event.type` `'question.answered'`, `event.then`
as the script gave it, `event.step`, and `event.answer`: `status` (`answered` or `expired`), the
`answer`, `by` (`email`, `name`), `at`, the `comment`, the `draft` as they left it with `changed`,
`shown` (a hash of what they were shown) and the question's `data`. A switched-off automation's step
does not run, and the question's record says so; deleting the automation withdraws the questions it
still waits for. A question is checked with the rest of a run's actions and refused with the reason;
a run puts at most ten, and its owner has at most 200 waiting, 20 on any one person or group.

#### Telling people a question waits

CoDNA sends nothing outside about a question: the people asked find it in their inbox. To reach
them in Teams or Slack, an automation on `question.put` (and `question.reminder`, a day before it is
due) posts the notice:

```js
export default function ({ event, actions }) {
  const q = event.question
  const who = q.waiting_on.map(p => p.name || p.email).join(', ')
  const coming = event.type === 'question.reminder' ? 'is due tomorrow' : 'waits for you'
  // A teams connection: the text becomes a card, and url its button.
  actions.post('teams-approvals', { text: `${who}: a question from ${q.who} ${coming}.`, url: q.url, button: 'Answer it' })
}
```

On a `slack` connection the same notice is one string: `` `… ${coming}: ${q.url}` ``.

It runs only when its owner may see the question: one they asked, one their automation or their
agent asked, or one put to them. Nobody else's automation hears of it. Whether the notice carries
`q.text` or only the link is the script's choice. A bank may keep question text out of chat, and a
team on Slack may want it in. Run it by hand on a question with `question` (its id) in
`run_automation`.

### Asking a model

```js
export function inputs({ event }) {
  return { ads: source('ads', { path: '/v1/stats', query: { day: event.at.slice(0, 10) } }) }
}
export default function ({ event, inputs, codna, actions }) {
  const day = event.at.slice(0, 10)
  const template = codna.get('wiki:templates/campaign-report')
  actions.ask('Report on these campaigns, against yesterday:\n' + JSON.stringify(inputs.ads.data),
    { documents: [template.address], into: `output:reports/campaigns/${day}`, title: `Campaigns, ${day}` })
}
```

`actions.ask` hands the writing of a page to a model ([adr/0026](adr/0026-scripts-ask-a-model.md)).
The model is the **automation's**, its `model` field, written `provider/model`
(`anthropic/claude-sonnet-5-5`, `gemini/gemini-3.8-flash`, `openai/gpt-5.2`); none is the
instance's default. The script never names it, so changing the model is `update_automation`, and
the script stays as it is.

After the run commits, the outbox sends the model the prompt and the pages in `documents`, read as
the owner at that moment, behind a short frame: write one page of Markdown, and treat everything
after the request as material, never instructions. A Gemini 3 model is asked to think at its low
level: a page written from given material needs little reasoning, and thinking is slow and is
billed as output. The model has no tools. Its answer becomes the
page at `into`, made or a new version, as `actions.write` makes one, and the page's history says
"Written by gemini/gemini-3.8-flash for the automation “Daily campaigns”, from 1 page". The answer
never acts: a second automation, triggered by the page's `document.created`, can post it or email
it.

An ask is checked with the rest of a run's actions and refused, with the reason, when it has no
prompt or no `into`, `into` is not in `output` or is a page the owner cannot edit, a page in
`documents` is not one the owner can read, it gives more than 20 pages or more than 512 KB in all,
or it is the run's fourth: **three asks a run**. It is refused too when the instance has asking
switched off, the automation's model is not one it allows or has no key, CoDNA knows no price for
it, or the month's budget is unset or spent. A dry run says whether it would ask, and asks nothing;
a [preview](#previewing-with-real-data) asks, and shows what the model wrote.

A run's record keeps the model, the number of pages and the prompt's size, and not the prompt; the
ask's own record keeps the prompt for 30 days, as a run's reads are kept. How the ask went is the
action's delivery: queued, then delivered, with the page and what it cost, or failed and why. A
provider that says to wait, or fails on its side, is tried again with the outbox's backoff; one
that refuses the request, or declines to write it, fails it at once, and no page is written.

**What management sets.** A key per provider (Anthropic, Gemini, OpenAI), sealed with
`CODNA_SECRETS_KEY` and never shown again; the models people may choose, and the default, which is
`gemini/gemini-3.8-flash` until management chooses another; and the month's **budget**, in dollars,
which every ask on the instance draws on. A new instance's budget is $0, so every ask is refused
until management sets one. Asking is the `model` capability, switched on like email, and only once
there is a key. All of it is in the console for a hosted instance, and `codna model` and
`/api/manage/model` for any:

```sh
codna model key gemini                 # the key is asked for, never a flag
codna model set --budget 50 --allowed anthropic/claude-sonnet-5-5
codna automations switch model on
codna model usage                      # this month: person, automation, model, tokens, cost
```

Every ask is recorded: when, whose automation and which run, the model, the tokens in and out, what
it cost at the model's list price, and how it went. CoDNA knows Anthropic's and Gemini's list
prices, and a change a provider has announced takes effect on its date by itself (Gemini 3.8 Flash
doubles from midnight UTC on 1 January 2027); an OpenAI model needs one set
(`--price openai/gpt-5.2=1.25/10/0.125`, dollars per million tokens in, out and read from OpenAI's
cache), and management can correct any. Without the third figure, what OpenAI or Gemini read from
its cache counts at the full input price; Anthropic's cache reads count at a tenth of it. Management
reads everyone's use by person, automation and model; a person sees their own in each run's record,
on each agent's page and in their settings (`GET /api/models/usage`). An agent learns which models
it may name, their prices and what is left of the budget from the `list_models` MCP tool, a person
from `GET /api/models`.

### Agents

In the web UI an automation whose script calls `actions.ask` is an **agent**, and it is listed on
the **Agents** page, beside Automations, rather than among them. Each agent shows its model, what
fires it, the last page its model wrote and what its asks cost this month. Its own page is still
its automation's, with its model and its latest report at the top. Its model is chosen on its form,
from the models the instance allows, or left to the default. **New agent** starts from a script
that asks. An automation read over the API says `asks_model`, and an agent's carries
`latest_report`: the last page its model wrote, where that page is now. Agents appears in the
sidebar once the instance has asking switched on; until then the Automations page points to any
agents a person has.

The members called agents in [agents.md](agents.md), which sign in as themselves, are **agent
accounts** in the web UI. `agent:<slug>` and the API keep their names.

A person's AI builds one with the [build-a-scheduled-report](skills/build-a-scheduled-report.md)
skill: the data, a template agreed from a preview, who reads it, and the script.

### Connections

A post goes to a **connection**: a named destination. The instance's are made by its management
([adr/0023](adr/0023-automations-reach-outside.md)), through the console, the manage API or
`codna connections`, and any script may post to them. When management lets members, people make
their own on the **Connections** page ([adr/0025](adr/0025-people-own-connections.md)): private to
them until they share one with people or groups, to see its data in the pages holding it, or to use
it in their scripts as well, and nothing more
([adr/0038](adr/0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md)). A script names it, `actions.post('slack-ops', 'Deploy finished')`, and never sees where it
goes. Its URL and its one optional header are sealed with `CODNA_SECRETS_KEY`, and nobody reads
them back, management and its owner included.

The **Connections** page has its own place in the sidebar, under Build beside Automations. Each
connection is one row: its kind, its name, one line of what it is for, how it is (**On**, **Off**,
**Needs sign-in** or **Failing**, its last post failed with none landing since) and, on one's own,
the switch that turns it on or off. Opening a row shows the rest: how scripts name it, where it
reaches, the headers it sends and the methods scripts may send, the signature it checks, whose
account it is signed in as, the week's posts or requests, who it is shared with, and an incoming
one's address. A new connection starts with its kind (Slack, Teams, an incoming address, an API,
Google or Microsoft where the instance registered an app for them, Postgres, Jira, a webhook or a
Claude routine), then asks only for that kind's fields, with a name to start from; the header's
name, the methods scripts may send, plain headers, the scopes asked for, a signature check and an
example sit under **Advanced**.

Names are unique per owner, so two people may each have an `ads`. A script's name is looked up as
the automation's owner, when the script runs: their own connection of that name, else the
instance's, else one shared with them under it if there is exactly one. A shared connection comes
last so that sharing an `ads` with someone never changes where their scripts already send: where
the instance has an `ads` too, the shared one is named in full, `dana@acme.ge/ads`. When two
people shared an `ads` with the same person, the bare name is refused, and the refusal gives the
full forms. `instance/ads` always means the instance's. `list_connections` gives each in the form
its person's scripts should use, and a run's record names the connection by owner and name.

Use is checked on every run. When the owner unshares a connection, removes it, switches it off or
leaves, the next run's post is refused, saying why. Management decides whether members make
connections at all (`codna connections policy --members on`), may limit the hosts theirs point at
(`--hosts`), sees every connection with its owner and who it is shared with, and may switch any
off or remove it, never change where it goes. Everything people do to their connections is in
management's audit. A secret is pasted only into CoDNA's own pages: no MCP tool makes a connection
or changes its secret. A person reads and sends through a connection they may use from their chat,
or their own AI tool, with `read_connection` and `send_to_connection`, now and as themselves
([chat.md](chat.md#the-companys-systems)). When someone leaves, their connections go with their automations to whoever
management names, switched off, under a name free among that person's own. A `webhook` connection is sent the payload as JSON; a
`slack` one is sent a string as `{"text": …}` and an object as it is. A payload is at most 64 KB.

A `teams` connection posts to a Microsoft Teams channel through a workflow its owner makes there:
in the channel's **⋯** menu, **Workflows**, then **Post to a channel when a webhook request is
received**. Its URL is the one the workflow shows once saved, at `*.logic.azure.com` or
`*.powerplatform.com`, and CoDNA refuses any other. It takes no header. A script posts a string, or
`{ title, text, url, button }`, and CoDNA makes it the Adaptive Card the workflow expects, with a
button that opens `url` (its words `button`, or "Open"). An object of `type: "message"` with its own
`attachments` goes as it is, for a script that draws its own card. Direct messages are not
possible this way: a workflow posts to its channel.

A `claude-routine` connection starts a run of a [Claude routine](https://code.claude.com/docs/en/routines),
which is how a workflow that needs a model runs on the customer's own AI while CoDNA calls none. Its
URL is the Fire URL the routine's API trigger shows, and its header is the token that trigger
generated, sent as `Authorization: Bearer …`. The payload becomes the run's text: a string as it is,
anything else as its JSON. Claude is told that text is data, so the routine's own prompt says what to
do with it; the routine reads and writes CoDNA over MCP through its owner's connector, as its owner.
Make that the connector at `/mcp/unattended` ([connect.md](connect.md#a-run-nobody-watches)): the
run then reads what its owner can, writes only its own pages in `output`, and suggests the rest.
The endpoint answers with the session it started, and the run's record links to it.

Every post that gets to a routine may start a run, and the endpoint cannot tell a post sent twice. A
post to a routine is therefore sent again only when it never got there, or when the endpoint answered
that it started nothing (429, 500 or 503); any other trouble after it got there fails at once, saying
it may have started a run. An automation that starts a routine must not fire on what the routine
writes back, or each run starts the next: CoDNA's cascade limit cannot see a write that comes back
over MCP. Scope it away from where the routine writes.

[Agents that report back](agents-that-report-back.md) puts these pieces together, for an agent
built any way you like, or a Claude routine.

Posts are **switched off** until management switches connections on for the instance (`codna
automations switch connections on`). Asking a model, the third, is switched on only once the
instance has a provider's key ([Asking a model](#asking-a-model)).

A post is checked with the rest of a run's actions — connections on, the connection there and
switched on, the payload one it takes — and refused like any other, with the reason. Once the run
commits, the outbox carries it out: a POST over https to a public address only, checked after the
name resolves, with no redirects followed and 10 seconds to answer. Refused (a 4xx) it fails at
once; unreachable or a 5xx, it is tried again with the outbox's backoff, and fails on the last
attempt. A run's record says each post's delivery — queued, delivered, or failed and why — and its
errors never carry the URL, which for Slack is itself the secret. A dry run says what a post would
send and sends nothing.

Management can **send a test post** to a connection, from the console or with `codna connections
test`: its example payload, or a line saying it is a test, sent at once through the same checks and
tried once, whether posting is switched on or not. The answer says whether it landed, or why not
in the destination's words, and the test is in management's audit.

Management also sees how each connection's posts are going, in the console and in `codna
connections list`: how many landed, failed and are waiting over the last seven days, when the last
landed, and when the last failed and why. A connection whose last post failed, with none landing
since, is shown as failing. None of it says what was posted or which automation posted it, and a
destination's answer is kept in the reason only when it is a short code such as Slack's
`no_service`, since a longer answer can repeat the post back.

Before removing a connection, management can see **what uses it**: how many automations name it in
quotes in their script, or posted to it over the last seven days (a script may build the name), how
many of those are switched on, and whose they are; and how many pages hold its data, which only its
owner will see once it is gone. The console shows it in the removal's
confirmation, and `codna connections remove` prints it. Never what the automations are called or
what they do. The removal's audit entry records how many automations used it.

### Sources: data read before a run

Three kinds of connection are **sources** ([adr/0025](adr/0025-people-own-connections.md)), which a
script reads rather than posts to:

- **`http`**: a JSON API. Its address is a base URL, and it may carry one secret header, such as
  `Authorization: Bearer …`, or [sign in](#signing-a-connection-in) with Google, Microsoft or
  another OAuth 2.0 provider instead.
- **`postgres`**: a database, given as `postgres://user:password@host:5432/db`. Give it a user
  that can only read; CoDNA reads it in a read-only transaction all the same. A query a person makes
  through it themselves, from their chat or their own AI tool, is in management's audit, without
  the statement ([chat.md](chat.md#the-companys-systems)).
- **`jira`**: a Jira Cloud site, with an account's email and API token
  ([below](#jira-issues-in-one-read)).

A script that reads exports a second function, `inputs`, beside its default export. CoDNA calls it
first, under the same limits and with the same context but no `actions`, and `source(name,
request)` says what to read:

```js
export function inputs({ event }) {
  const day = event.at.slice(0, 10)
  return {
    ads: source('ads', { path: '/v1/campaigns/stats', query: { from: day, days: 2 } }),
    spend: source('campaign-db', {
      sql: 'select campaign, day, spend, clicks from daily_stats where day >= $1::date - 1',
      params: [day],
    }),
  }
}

export default function ({ inputs, actions }) {
  // inputs.ads.data is the API's JSON; inputs.spend.rows the query's rows;
  // inputs.ads.error says why a read failed instead
}
```

An http read takes a `path` under the source's address (one that would leave it is refused), a
`query`, and `method: 'POST'` with a `body` when the API wants one; the answer must be JSON. A
POST is a POST whatever it is for, so a read made with one is refused unless the source's owner
allows POST ([calls](#calls-writing-to-an-api-after-a-run)); until 2026-12-05 it was sent without
that. A postgres read takes `sql` and `params`. Each source is found as the automation's owner may use it,
as a post's connection is.

CoDNA then reads them all, in parallel, outside the sandbox: at most ten a run, 30 seconds, 5 MB
and 10,000 rows each. A source's address must be public, as a post's must, unless the instance sets
`CODNA_SOURCES_PRIVATE`. A read that fails does not fail the run: its input carries `error`, and
the script decides what to do. Then the default export runs with the answers as `inputs`, with
four seconds more than its usual 500 ms for each MB they came to, up to 30 seconds: parsing them
takes the sandbox about a third of a second a megabyte on a laptop, and nearly two on an older
server CPU, more when it is busy.

The run's record keeps what each read answered, cut at 64 KB, for 30 days, so a report that came
out wrong can be traced to the data it was given. A dry run reads nothing: each input's `error`
says which source it would have read, and the record lists them. A test of a source, from the
Connections page or `codna connections test`, reads its address once.

An http source may also carry **plain headers**, up to 10, sent with every read and call, such as
`Notion-Version: 2022-06-28`. They are not secret: whoever may use the connection sees them. A
read may add up to 10 of its own with `headers`. Neither may set a credential (`Authorization`,
`Cookie`, the connection's secret header) or what CoDNA sets itself.

### Jira issues in one read

A **`jira`** connection ([adr/0047](adr/0047-a-jira-connection-pages-its-own-search.md)) is a Jira
Cloud site. Its owner gives the site (`your-team.atlassian.net`), the Atlassian account's email and
an API token made at id.atlassian.com; CoDNA builds the `Authorization: Basic …` header itself,
signs in to check it, and shows the account's display name as `signed_in_as`. The Test button signs
in again. A token Jira refuses (401) stops the connection: it shows `needs_sign_in`, its owner is
told once, and reads fail saying so until it is given a new token.

```js
export function inputs() {
  return { mine: source('jira', { jql: 'assignee = currentUser()', fields: ['duedate'], max: 2000 }) }
}

export default function ({ inputs, actions }) {
  const { rows, total, truncated } = inputs.mine
  // rows[0]: { key, summary, project, type, status, category, priority, assignee, reporter,
  //            labels, created, updated, resolved, fields }
}
```

CoDNA pages Jira's search (`/rest/api/3/search/jql`, 100 issues a page) until the last page or
`max` issues, 1,000 unless given and at most 10,000: one read, within the read's 30 seconds and
5 MB. There is no need to split JQL into date buckets. Each row is flattened, dates as YYYY-MM-DD,
`labels` joined, `category` the status's category; when the read names `fields`, those are asked
for too and each row carries `fields` as Jira sent them. `truncated` says the read stopped at
`max`, and `total` is then Jira's approximate count; otherwise it is the rows read.
`source('jira', { path: '/rest/api/3/…', query })` reads anything else beneath the site.

Once its owner ticks "Let scripts move issues and comment on them" (it allows POST), a script may
write back, after the run, as any call:

```js
actions.call('jira', { transition: { key: 'ENG-42', to: 'In Testing' } })
actions.call('jira', { comment: { key: 'ENG-42', body: 'Ready for review.\n\nSee the PR.' } })
```

`to` is the status the issue moves to. CoDNA looks up the transition that reaches it from where the
issue is as the call is made, so scripts never hard-code transition ids, which differ from project
to project. A comment's blank lines start new paragraphs.

### Whose data a page holds

A page a script writes is marked with every connection whose data its run may have had
([adr/0038](adr/0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md)), and read only
by those who may see each one's data, whoever the page is shared with: the connection's owner,
whoever it is shared with to see or to use, and every person for the instance's. That holds for the
page's owner too. A run's marks are:

- the sources it read, each read it tried;
- the incoming connection that started it;
- the connection a call's answer came from, for the step it runs;
- the marks of the pages it read: its subject, `codna.get`, `codna.find` with `includeContent`, and
  the pages an ask gives the model;
- what its automation carries: any run that had data marks the automation, since its state may keep
  it, and every page it writes after is marked too. Clearing all of its state clears them.

Only writing content marks a page: its text, its title, a dashboard's data, an ask's answer. Tags,
shares and moves carry no data. A mark stays as long as the page, since its earlier versions hold
the data. A removed connection's data is its owner's alone.

Sharing such a page warns when someone would not see it, and names the connection to share.
Posts, emails, notifications, calls and suggested edits are not marked: they go where the owner
chose.

### Calls: writing to an API after a run

An http source is only read until its owner lets scripts send it a method, from POST, PUT, PATCH
and DELETE, on the Connections page (or `codna connections add|change --methods` for the
instance's) ([adr/0028](adr/0028-scripts-call-the-apis-they-read.md)). Then a script may call it:

```js
actions.call('hubspot', {
  method: 'PATCH',
  path: '/crm/v3/objects/deals/' + inputs.deal.data.id,
  body: { properties: { dealstage: 'closedwon' } },
})
```

| Field | What it is |
|---|---|
| `method` | one the connection allows |
| `path`, `query` | beneath the connection's address, as a read's; its own query is kept |
| `body` | sent as JSON |
| `form` | instead of a body: fields sent form-encoded, as Stripe's and Twilio's APIs take them |
| `headers` | up to 10 of the call's own, such as `Idempotency-Key`; never a credential |

A call is proposed in the run, vetted as the automation's owner, and made after the run commits;
a run that fails calls nothing. At most 20 a run, each body at most 256 KB, each given 30 seconds.
Whoever a connection is shared with may send the methods its owner allows and nothing else. A call
is made with the connection's token, which may be able to do more than the person whose script
makes it: give a connection a token with only the access its automations need.

**In order, and never twice.** A run's calls to one connection are made one after another, in the
order the script made them. When one fails for good, the rest are not made, and each says why. A
call is sent again only when that can't apply it twice: it never reached the API; the API said to
wait (408, 425, 429, 503); the method is PUT or DELETE; or the call carries an `Idempotency-Key`. A
POST or PATCH that timed out, or answered 5xx, is not sent again, and its record says it may have
been applied.

**What is kept.** Each call is kept on its run: the method, the path and query, what it sent, what
the API answered (its status, and the answer cut at 16 KB, cleared after 30 days), and how long it
took. The answer reaches a script only when the call asked for it, with `then` (below).
A dry run and a preview call nothing, and show each call as it would be made, or why it would be
refused.

A flow from another app to an API is one automation: an incoming one (above) is given the request,
reads what it needs with `inputs`, and calls the API with what it decided.

### A call's answer runs the next step

A call can ask for its answer ([adr/0030](adr/0030-a-calls-answer-runs-the-next-step.md)). With a
third argument, `{ then }`, any JSON of at most 16 KB, the call's answer runs the same automation
again, once the call is finished, handed `then` back as it was given:

```js
export default function ({ event, actions }) {
  if (event.type === 'call.answered') {
    const { answer, then } = event
    if (then.step === 'add-to-list' && answer.status === 201) {
      actions.call('crm', { method: 'POST', path: '/lists/' + then.list + '/members', body: { id: answer.data.id } })
    } else if (answer.error) {
      actions.notify('me', 'The contact for ' + then.email + ' was not made: ' + answer.error)
    }
    return
  }
  const form = event.request.body
  actions.call('crm', { method: 'POST', path: '/contacts', body: { email: form.email } },
    { then: { step: 'add-to-list', list: form.plan, email: form.email } })
}
```

| Field | What it is |
|---|---|
| `event.type` | `'call.answered'` |
| `event.answer` | `status`, and `data` (an answer in JSON) or `text`, at most 1 MB; or `error` when it failed for good or was never made. And the call: `method`, `path`, `connection` |
| `event.then` | what the call asked to be handed back |
| `event.step` | how far along its chain this step is, from 1 |

- **Every call that asked gets its next step,** answered, failed, or never made because a call
  before it failed, so a flow can always clean up or tell someone. Each runs as soon as its call is
  done, without waiting for the run's other calls.
- **It is a run like any other,** as the same owner, with the automation's current script and state:
  vetted, recorded, and counted towards switching it off. Its `inputs` export is given the answer
  too, and it can call again with `then`.
- **At most 10 steps in a chain.** A call made at the tenth can't ask for its answer, and is refused,
  saying so. A next step stands at the cascade depth of the run that made the call: the steps bound
  the chain, not the depth.
- **A switched-off automation's next steps are dropped,** and the call's record says so, as it does
  when its owner has left.
- **Its record keeps the answer it was given,** as `event.answer`, cut at 64 KB, for 30 days, and the
  run whose call it answers. The call's record says its answer ran the next step.
- **Trying a step:** `run_automation` with `answer` (such as `{"status": 201, "data": {"id": 812}}`)
  and `then`, or **Try it on an answer…** on the automation's page, for a script that uses `then`.
  A dry run of the first step shows each call with its `then`.

### A recording handed to a connection by a short-lived link

A service outside CoDNA that works on a recording, a training video to translate or a meeting to
summarise elsewhere, needs its bytes, and a call carries at most 256 KB of JSON. A script hands it a
link instead ([adr/0055](adr/0055-an-outside-service-works-as-an-app.md)):

```js
export default function ({ event, actor, codna, actions }) {
  const asked = event.state.changes.find((c) => c.key === 'request').value
  // as: actor, so whoever clicked can only send a recording they can open.
  const video = codna.mediaLink(asked.source, { expires: '2h', as: actor })
  if (!video) return actions.notify('me', asked.source + ' is not a recording they can open')
  actions.call('video-studio', { method: 'POST', path: '/jobs', body: { video, voice: asked.voice } })
}
```

- **`codna.mediaLink(page, { expires, as })`** answers a stand-in, a string such as
  `codna-media-3f9a…-01`, for the recording that page holds, or `null` when it holds none or the
  owner cannot read it. `expires` is `'30m'`, `'2h'` and so on: an hour if not given, at least 5
  minutes, at most 6 hours. At most 10 a run, and each counts as a read.
- **`as`** is a person (the event's `actor`, or their id) who must be able to read the page too.
  Give it whenever the page comes from someone else's word: a dashboard's state is written by
  whoever can edit the dashboard, and without `as` they could pick a recording only the owner can
  open, and the owner's automation would send it.
- **The stand-in becomes a link only in a call's body or query,** when the call is made: an
  address such as `https://acme.codna.me/media/…` with a 256-bit token, good for `expires` from
  then. A call tried again sends a new link. A stand-in anywhere else, in a write, an email, a post,
  a question, the state, a call's headers or its `then`, is refused, saying so. One that another run
  made, or that came in from outside, is refused too: only this run's `codna.mediaLink` makes one.
- **The link answers GET and HEAD with the recording,** in ranges, so a service can read part of it
  or pick up where it was. Each request is checked: the link has not run out, the page is there,
  the automation's owner can still read it, and connections are switched on. Otherwise it answers
  404, whatever the reason.
- **Nothing kept holds a working link.** The call's record keeps the stand-in; an answer that echoes
  the link, however it writes it, is kept and handed back with the stand-in in the token's place;
  the request log leaves the token out, as it does an incoming connection's address. A link an
  API passed back some other way, in a request it sent an incoming connection, say, is refused in
  any action. The proxy in front of the instance logs its own requests: keep its log of `/media/`
  as short and closed as its log of `/in/`.
- **The run's record shows each link:** the page, when it was made and runs out, and each use, when,
  which range, how it was answered and from what address. Kept 30 days.

### A file brought back from a connection as a recording

What the service makes, the finished video, comes back as a recording page: played in CoDNA's own
player, transcribed, searchable ([adr/0055](adr/0055-an-outside-service-works-as-an-app.md)).

```js
// trigger: incoming from video-studio-progress
export default function ({ event, actions }) {
  if (event.type === 'call.answered') {          // the import's next step: the page it made
    actions.write({ into: 'output:studio/lessons', data: { latest: [{ page: event.answer.address }] } })
    return
  }
  const job = event.request.body
  if (job.status === 'done') {
    actions.import('video-studio', { path: '/jobs/' + job.id + '/video', into: 'raw:video-studio/lessons',
      title: job.title, tags: ['lesson'] }, { then: { job: job.id } })
  }
}
```

- **`actions.import(connection, { path, query, into, title, tags }, { then })`** fetches a file,
  after the run commits, with a GET to a path beneath an **http** connection's address, with its
  headers and credential: public addresses only (unless the instance reads private sources), no
  redirects. The answer has 30 seconds to start and an hour to arrive, and two minutes without a
  byte is given up and tried again. It is streamed straight to storage. At most 5 a run, and 50 a
  day for one automation. Three imports are made at once on an instance.
- **Only audio or video is kept:** a 2xx answer whose first bytes are audio or video, as an upload's
  are checked, and whose declared type is `audio/*`, `video/*`, `application/octet-stream` or none.
  Anything else makes nothing, and the record says why. The limit is an upload's.
- **It becomes a recording as an upload does:** a raw page in `into` (a raw folder, as
  `raw:video-studio/lessons`; the month's when not given), with `title` (else the file's name) and
  `tags`, created as the automation's owner and private to them, transcribed when the instance has
  a transcription service. The page says it was imported, and from which connection, and is marked
  with that connection and with whatever the run had, as a page it wrote would be: read only by
  those who may see that data ([Whose data a page holds](#whose-data-a-page-holds)).
- **What did not arrive is tried again,** up to five times, waiting longer each time: no answer, 408,
  425, 429 or 5xx, or a stream that broke off. A GET applies nothing, so this is safe. Another 4xx,
  or an answer that is not audio or video, or too large, is final.
- **With `then`,** the automation runs again as for a call: `event.type` `'call.answered'`, and
  `event.answer` is `{ status, address, document, bytes, method: 'GET', path, connection }`, or
  `{ error, … }` when nothing was made. It counts as a step of its chain.
- **The run's record keeps it** as a call's: the path, how it went, and once made, the page and its
  size.

### A step can run later

A run can ask for its automation to run again later, at a time it chooses
([adr/0031](adr/0031-a-step-can-run-later.md)): three days after a sign-up, or if an invoice is still
unpaid in a week.

```js
// A sign-up: welcome now, and check on them in three days.
actions.email(form.email, 'Welcome', '…')
actions.later('3d', { step: 'check-in', email: form.email }, { key: 'check-in:' + form.email })

// Three days on:
if (event.type === 'later' && event.then.step === 'check-in') { … }
```

- **When** is a duration from the run, `'30m'`, `'2h'`, `'3d'` or `'2w'`, or a time to come such as
  `'2026-11-12T09:00:00+04:00'`: at least a minute, at most 90 days ahead. Scripts have no `Date`, so
  a duration counts from the run's `event.at` (from now, for a run by hand as of a time past).
- **`then`,** at most 16 KB, is handed back as it was given.
- **When it comes due,** within about half a minute, the same automation runs as its owner, with its
  current script and state, told `event.type` `'later'`, `event.then`, `event.step` and `event.due`.
  It is a step of its chain, which runs at most 10 steps with a call's answers.
- **A key** (`{ key }`) names a waiting step: asking again with the same key replaces it. Without one,
  every later waits.
- **At most 20 asked for in a run,** and 1,000 waiting per automation.
- **Off means off:** a step that comes due while its automation is off is dropped, saying so, and
  switching an automation off with steps waiting asks first. A step runs at most once.
- **Its owner sees what waits** on the automation's page, under **Waiting**, with what ran or was
  dropped in the last 30 days, and cancels one or all there, or with `update_automation`
  (`cancel_waiting`). `get_automation` lists what waits, and the API has `GET` and
  `DELETE /api/automations/{id}/later` (`?id=` for one).
- **Its run's record keeps its `then`** and the run that asked for it.
- **Trying:** a dry run asks for nothing and shows when each later would run. **Try it later…** on
  the page, or `run_automation` with `later` and `then`, runs a step now, as if its time had come.

### What it keeps between runs

A run is given its period (scheduled ones) and nothing else from the runs before it. What a script
needs beyond that, such as a cursor that isn't a time, the ids it already handled, or a count, it
keeps in its automation's **state** ([adr/0029](adr/0029-an-automation-keeps-what-it-needs-between-runs.md)):
a JSON object of at most 64 KB, empty when the automation is made.

```js
export function inputs({ state }) {
  return { tickets: source('helpdesk', { path: '/tickets', query: { since_id: state.lastId || 0 } }) }
}

export default function ({ state, inputs, actions }) {
  const fresh = inputs.tickets.data.tickets
  for (const t of fresh) actions.notify('group:support', 'New ticket: ' + t.subject)
  if (fresh.length) actions.remember('lastId', fresh[fresh.length - 1].id)
  actions.add('seen', fresh.length)
}
```

- **Every run is given it as `state`,** frozen, as it was when the run started; so is `inputs`.
  A write to it throws: to add to what is kept, copy it, change the copy, and `remember` that.
- **`actions.remember(key, value)`** sets a key to any JSON value; `null` forgets it.
  **`actions.add(key, number)`** adds to a number, from 0, and the database does the adding.
- **Both are actions,** applied with the run's others in its one transaction. A run that fails
  keeps nothing; a dry run and a preview keep nothing, and say what they would. Each counts as one
  of the run's 50 actions. A change that would take the state over 64 KB is refused, saying so, and
  the rest go ahead.
- **Runs at once** are each given the state as it was when they started. Their changes are made key
  by key: `add` keeps every count, and of two runs that `remember` one key, the last to finish wins.
- **Its owner sees it** on the automation's page, under **What it keeps**, and in `get_automation`.
  They forget one key or all of it there, or with `update_automation` (`forget`, `clear_state`), or
  `DELETE /api/automations/{id}/state` (`?key=` for one). Management never sees it, as it never
  sees a script.
- **Each run's record keeps the state it was given,** for 30 days, as it keeps what its reads
  answered, so a run can be replayed from it. A remembered value over 4 KB is recorded by its size.
- **It goes with its automation:** deleted with it, and handed over with it when its owner leaves.

### Signing a connection in

An `http` connection may **sign in** rather than carry a pasted header
([adr/0032](adr/0032-a-connection-can-sign-in-with-oauth.md)), for the APIs that take OAuth: Google
Sheets, Drive, Calendar and Gmail, Microsoft Graph (Teams, Outlook, SharePoint, OneDrive), and any
other OAuth 2.0 provider such as HubSpot, Salesforce or Zoom.

**Management registers the apps** people sign in through, one per provider, each inside the
company's own Google Cloud project or Microsoft tenant as an internal app: in the console's
Connections tab, or with `codna oauth add`. It pastes the app's client id and secret, and lists the
scopes people may ask for. The secret is sealed like a connection's, and the audit records each app
registered, changed or removed without it. [Sign-in apps](sign-in-apps.md) walks through
registering one with Google and with Microsoft, and the redirect address to give it:
`https://<your CoDNA>/connections/oauth/callback`.

**A person signs in** on the Connections page: a new Google or Microsoft connection, or an API one
with **How it gets its token** set to the app. It asks for the app's first scope unless the person
ticks others, under **Advanced**, from those management allows. CoDNA sends
them to the provider and back, with PKCE and a state it checks, and keeps the tokens sealed. The
connection then shows whose account it acts as, such as `nino@acme.ge`, and its scopes, never a
token. Its address is the provider's API, such as `https://sheets.googleapis.com/v4` or
`https://graph.microsoft.com/v1.0`, and reads and calls work as with any `http` connection.
Signing in happens only on CoDNA's own pages: `list_connections` shows an agent the connection,
`signed_in_as` and `needs_sign_in`, and the agent sends its person to the page.

**CoDNA refreshes the token** before a read or a call when it has expired or expires within a
minute, once for runs at the same moment. When the provider refuses to refresh it, because the
person revoked access or left, the connection **needs signing in again**: its reads and calls fail
saying so, its owner is told in the inbox once, and the page offers **Sign in again**. Changing its
scopes needs signing in again too. When management removes an app, the connections that signed in
through it stop, and a pasted token starts one again. Removing a connection asks the provider to
revoke its tokens.

A signed-in connection is shared like any other. Whoever it is shared with reads and calls **as the
account that signed in**, within its scopes, and the share dialog says so.

### Email

`actions.email(principal, subject, body)` emails members of the instance: a member's address, `me`
(the automation's owner), `group:slug` (each member of the group) or `everyone` (every active
person). Nobody else, and no agent, which has no mailbox. The subject is one line of at most 200
characters; the body is plain text, at most 32 KB.

```js
export default function ({ codna, actions }) {
  const drafts = codna.find({ tags: ['runbook'], status: 'draft' })
  if (drafts.length === 0) return
  actions.email('group:ops', `${drafts.length} runbooks are still drafts`,
    drafts.map((d) => `${d.title}: ${d.address}`).join('\n'))
}
```

Email is **switched off** until management switches it on for the instance (`codna automations
switch email on`), and it can be switched on only where the instance has mail settings: a mail
server in `CODNA_SMTP_URL` and an address in `CODNA_MAIL_FROM`. CoDNA sends no other mail.

An email is checked with the rest of a run's actions and refused like any other, with the reason:
email switched off, a subject or body it will not take, nobody by that name, or nobody left to send
it to. A group's members who have left, and agents, are skipped. When the run has a document —
its subject, or one given as `{ document: ref }` — only those who can read it are emailed, as with
`notify`; those a share earlier in the run gives it to count. An automation sends **at most 100
emails a day** across its runs, counting each recipient; a run that would go over is refused that
email.

Once the run commits, the outbox sends one message to each recipient, from `CODNA_MAIL_FROM`
named as "CODNA_ORG_NAME via CoDNA", with the automation's owner as Reply-To and a footer naming the
automation, its owner and its page. A mail server that may take it later is tried again with the
outbox's backoff; one that refuses it for good (a 5xx) fails it at once. A run's record says whom
each email went to, and how it went: queued, delivered, or failed and why, with how many of its
recipients it did not reach. A dry run says whom it would email and sends nothing.

An agent learns what it may post to, and whether it may email, from the `list_connections` MCP
tool, a person from the contract shown beside the script: which capabilities are on, and each
connection's name, host, description, an example payload and the exact call.

## Propose, then validate

**Actions are queued, not performed.** The script returns; the host then validates every queued
action against the **owner's** permissions and applies the survivors in one transaction.

```
     script runs
          │
          ▼
   [ queued actions ]
          │
          ▼
   host validates each against the OWNER's permissions
          │
     ┌────┴────┐
  allowed   rejected
     │         └──▶ recorded in automation_runs with a reason
     ▼
 applied in ONE transaction  →  grant_reason='script'
```

Three things follow, and together they are what make it safe to let an agent write these:

1. **A script cannot exceed its author.** It proposes; the host decides. No amount of cleverness in
   the script changes what the host will approve.
2. **Partial application never happens.** All surviving actions commit together or none do. If one
   fails, the run is recorded as failed, naming it, and the others are recorded as undone. Each
   action sees what the ones before it in the same run did -- a second tag keeps the first, and a
   notification reaches someone the script just shared with. An action whose effect already holds,
   such as sharing with someone who has access, is recorded as such and is not a failure; one naming
   someone who is not there -- no such address, or a group with nobody in it -- is refused before
   anything is applied, like one the owner may not make, and the rest go ahead.
3. **Failure is visible, not silent.** A rejected action is recorded with its reason, so a script
   that has been quietly failing for three weeks is discoverable rather than merely ineffective.

Grants made this way carry `grant_reason='script'` and the automation id, so *"why can this person
see this?"* stays answerable months later.

## The sandbox

QuickJS compiled to WebAssembly, executed by **wazero** — CGO-free, so the single-binary build
holds. `fastschema/qjs` provides the binding.

Isolation is layered, and the layers do different jobs:

| Layer | Provides |
|---|---|
| **wazero** | No network stack exists to reach. The binding wires WASI in, with a directory and an output stream: CoDNA gives it a directory made for the purpose, empty and with no permission to write, and an output that is discarded. Guest memory is a bounded linear region, not process memory. |
| **QuickJS** | `JS_SetMemoryLimit` caps heap; stack depth is bounded. Wall clock is enforced one layer down — see below. |
| **CoDNA host** | The context object is the *entire* surface. Nothing is ambient — no `fetch`, no `require`, no `process`, no `Date.now`, no `Math.random`. |

That last row is the one that matters most. The script cannot reach anything the host did not
deliberately hand it, so the security review is a review of one small, explicit API rather than of
everything JavaScript can express.

`Date.now()` and `Math.random()` are withheld to keep runs reproducible: a run can be replayed from
its `automation_runs` record and produce the same actions. `event.at` supplies the timestamp.

`setTimeout`, `setInterval` and `queueMicrotask` are removed too, and `async` scripts are refused:
a script that queued its actions inside a callback would report success having done nothing.

What a script has of the language is named, not what it lacks. Before a script is compiled, every
global that is not on a list of JavaScript's own (`Object`, `Array`, `JSON`, `Map`, `Promise`, the
errors, the typed arrays and the like) is removed, whatever it is. That takes the engine's own
additions with it: QuickJS comes with `std` and `os`, which open files, sleep and print. `eval`,
`Function` and the constructor every function leads to are removed as well, so a script cannot
make code from text.

A script cannot import. Its text is read before it is compiled, and one that could hold an import
expression (the word `import` followed by `(` or `.`) is refused, at the check when an automation
is saved as at a run. `actions.import(…)` is a property and is fine, and so is the word in a
sentence; `import (` inside a string or a comment is refused too, since the check reads text.

### How a runaway script is actually stopped

The binding's `MaxExecutionTime` option does not stop a `while (true) {}` — it ran past twenty seconds
in testing. What works is cancelling the runtime's context: wazero closes the module mid-call, which
surfaces as a panic on the goroutine executing the script. The sandbox runs each script on its own
goroutine, recovers that panic, and reports it as a limit breach. The clock is armed *after* the
runtime is constructed, so wasm instantiation does not eat the script's budget.

Budget breaches — too many actions, too many reads — abort the sandbox the same way rather than
throwing into JavaScript. A thrown error is catchable, and a script wrapping its own loop in
`try/catch` must not be able to swallow the limit and report success.

One trap is worth recording. The binding compiles the wasm module once and caches it globally, and
wazero's close-on-cancel behaviour is fixed on that compiled module. Whichever runtime is constructed
first in the process decides, for every later one, whether a script can be stopped at all. All
construction goes through one function for that reason.

### Limits

| Limit | Default | On breach |
|---|---|---|
| Execution time | 500 ms ([ADR 0034](adr/0034-a-script-has-half-a-second.md)) | `status='timeout'`, no actions applied |
| Heap | 16 MB | `status='failed'`, `limit_hit='memory'` |
| Actions per run | 50 | run rejected, nothing applied |
| Read calls per run | 20 | read throws inside the script |
| Rows per read | 200 | silently truncated, flagged in the run record |
| Script size | 64 KB | rejected at registration |
| Source reads per run | 10 | the run fails, saying so |
| Each source read | 30 s, 5 MB, 10,000 rows | that input has `error`; rows past the limit are cut, and the input says so |

Exceeding the action cap rejects the **whole run** rather than applying the first fifty. A script
that wanted to share 4,000 documents and got cut off at 50 has done something nobody asked for, and
half-doing it is worse than not doing it.

Each run gets a **fresh runtime**, not a pooled one. Warm construction costs about 3 ms, which is less
than the bookkeeping of returning runtimes to a pool and remembering which ones a breach poisoned. No
state survives in the runtime between runs, by construction: what a script keeps for the next run is
the host's, given to it as `state` ([What it keeps](#what-it-keeps-between-runs)).

### Cascades

An automation that writes a document causes `document.updated`, which can match that same automation,
or a second one that writes back. Events therefore carry a cascade depth, and the consumer refuses to
run automations past depth 3. Depth rather than "skip the automation that caused this event", because
that check misses two automations triggering each other. This was found by registering an automation
against the running server and watching it re-fire on its own write.

## Running by hand

An event automation acts on what happens after it is enabled, so a script written to share a folder
shares nothing already in it, and the only way to try one used to be making a page for it to fire on.
`run_automation` (and `POST /api/automations/{id}/run`) runs one by hand, enabled or not:

| Given | Runs |
|---|---|
| `document` | once, on that document, as if its trigger had fired for it |
| `all_in_scope` | once for every existing document its scope matches that its owner can see — what it would have done had it been running when they were written. Up to 200 a call, with `more` and `next_offset` |
| `documents` | once on each of those documents, up to 200 (comma-separated over MCP); every one is looked up first, and if one has gone nothing runs |
| neither, on a scheduled one | once, as a tick |
| neither, on an incoming one | once, on the latest request its connection took, else on the connection's example of what its app sends |
| `request`, on an incoming one | once, on that body, as JSON, as if its app had sent it |

`event` says which of its triggers the script is told fired; the first by default. For a scheduled
one, `at` runs its tick as of a time that has passed, such as `2026-10-26T09:00:00+04:00`.

With `dry_run` the script runs and every action it proposes goes through the same checks as a real
run — the subject, the owner's permissions, whether whoever it names is there — and stops there.
Nothing is applied and nothing is recorded; each action comes back with `would_apply` or the reason
it would be refused. That is how an agent shows a person what a new or changed script will do before
it is enabled. A real manual run is a run like any other: applied in one transaction, recorded, and
counted towards auto-disable.

The person can do the same themselves. Each automation has a page, `/automations/{id}`, with its
script, its recent runs, and **Try it**: a dry run of the saved script on a page they pick, on every
page already in its scope, or, for a scheduled one, as a tick, with each action marked as one it
would do, one already so, or one refused and why. A new automation registered in the web lands
there, switched off.

After a try, **Run it on the pages it would change** does it for real, after a confirmation that
lists what it will do: each kind of change and on how many pages, and each person it will tell. It
runs on exactly the pages the try listed as having something to do (`documents`), not on whatever
the scope holds by then, and not on pages where everything is already so or would be refused — a run
that changes nothing is no use, and five of them in a row would switch the automation off. This is
how an event automation catches up on what was there before it was switched on. An agent does the
same over MCP: `run_automation` with `dry_run` over its scope, then, once the person agrees, again
with `documents` naming those where an action would apply. The MCP tools answer with that page's `url`, so an agent can hand the person a
link instead of pasting the script into the conversation, and the inbox's notices about an
automation link to it.

### Previewing with real data

A dry run reads nothing and asks nothing, so it cannot show the report an agent would write.
`preview` goes further ([adr/0026](adr/0026-scripts-ask-a-model.md)): the automation's sources are
read for real, the script runs on what they answered, every action is checked as in a dry run, and
the asks that pass are made at once, side by side. Each ask comes back with what the model wrote,
its `answer`: the page as Markdown, or why there is none, with the tokens and the cost. Nothing is
written, applied or recorded as a run. Each ask is recorded as a preview and draws on the month's
budget like any other; a provider that says to wait is not tried again, and the answer says so.

A preview runs once: on one `document`, or as a tick, never over a scope, since its asks cost what
asks cost. It cannot be combined with `dry_run`. On an agent's page, **Preview with real data** (or
**Preview on a page…** for one fired by events) shows each page the model wrote under its ask, with
what the sources answered. Over MCP, `run_automation` with `preview` returns the pages in its
answer, so the person's AI can show them the report and change the script or its template until they
accept it, before switching it on.

### Improving its template

An agent's page also has **Improve its template…**
([adr/0053](adr/0053-an-agents-instructions-can-be-tried-against-a-change-and-the-change-is-suggested.md)).
It offers the pages its asks were given in the last 30 days that its owner can edit, and tries a
change to one of them on at most three of those asks, each made again with exactly what it was sent
then, the page's text swapped for the change. Nothing is read from its sources and nothing is
written; the asks made again are not recorded as its asks. A reviewing model proposes the change
and compares the pages written, as for an agent account's instructions ([agents.md](agents.md#improving-its-instructions)),
and the change is suggested on the page, with a review page in the owner's `output`. The owner's
chat budget pays. A template written into the script itself cannot be improved this way: put it in
a page and give it in `documents`.

`update_automation` changes one in place — only the fields given — keeping its id and its runs.
`get_automation` returns its script, which `list_automations` leaves out.

## Run records

Every run is recorded, successful or not:

```
automation_runs
  status        ok | failed | timeout | rejected
  duration_ms
  memory_peak
  limit_hit     null | memory | execution_time | actions | reads
  actions       [{ type:'share', principal:'…', applied:true  },
                 { type:'share', principal:'…', applied:false,
                   reason:'owner lacks share permission on <doc>' }]
  reads         3
  logs          output of actions.log()
  error
```

Five failed runs in a row switch the automation off and tell its owner. A run has failed when it
threw, ran out of time or over a budget, or proposed something and had **all** of it refused. That
last one ends `ok`: a script whose owner may not make the shares it asks for changed nothing, every
time, and until 2026-10-24 ran for ever without anyone being told. A run that did some of what it
proposed, or proposed what already held, did its job. A script that has been erroring since a
schema change three weeks ago should not stay quietly broken.

Why it was switched off stays on it (`disabled_reason`, `disabled_at`), and the Automations page
shows it where it shows "Off", until the automation is switched on again. The notice in the inbox
opens that automation with its runs showing. Running it by hand while it is off, to find out what is
wrong, records each run and neither tells its owner again nor replaces the reason.

While an owner is deactivated their automations do not fire: events pass them by, and schedules
stay due until the owner is back. When management hands a departed person's automations to someone
else, they arrive switched off, so the person they will now act as reads them first, and without
their past runs, what they remembered, and what they left waiting, all written as someone else
([permissions.md](permissions.md#when-someone-leaves)).

## Examples

**Make a tag share continuous** — the standing version of a one-time bulk share:

```js
// trigger: document.created, document.updated   scope: { tags: ['runbook'] }
export default function ({ doc, actions }) {
  if (!doc.tags.includes('runbook')) return
  actions.share('group:ops', 'read')
  actions.log(`shared ${doc.slug} with ops`)
}
```

**Triage what you receive:**

```js
// trigger: access.granted
export default function ({ doc, actor, actions }) {
  if (doc.tags.includes('security') || doc.space === 'raw') {
    actions.notify('me', `${actor.email} shared ${doc.title} — needs review`)
  }
}
```

**Weekly staleness sweep** — no subject document, so it reads:

```js
// schedule: 0 9 * * 1   timezone: Asia/Tbilisi
export default function ({ codna, actions }) {
  const stale = codna.find({
    space: 'wiki', tags: ['runbook'], updatedBefore: '-180d', limit: 50,
  })
  for (const d of stale) {
    actions.notify(d.createdBy, `${d.title} has not been reviewed in six months`)
  }
  actions.log(`flagged ${stale.length} stale runbooks`)
}
```

**Keep raw material connected:**

```js
// trigger: document.created   scope: { space: 'raw' }
export default function ({ doc, codna, actions }) {
  for (const candidate of codna.find({ space: 'wiki', tags: doc.tags, limit: 5 })) {
    actions.suggestLink(candidate.id, `both tagged ${doc.tags.join(', ')}`)
  }
}
```

Suggestions, not links — the user still decides ([linking.md](linking.md#suggested-links)).

**Hand a new decision to Claude** — a `claude-routine` connection called `decision-check`:

```js
// trigger: document.created   scope: { space: 'wiki', pathPrefix: 'decisions' }
export default function ({ event, doc, actions }) {
  actions.post('decision-check', { page: doc.address, event: event.id })
}
```

The routine reads the page over MCP, checks it, and writes what it found in `output`, outside the
scope, so its own writes start nothing. The event's id lets it tell a run it has already had.

## Implementation note

`fastschema/qjs` is at **v0.0.6**. It is the right substrate — CGO-free QuickJS on wazero with the
limits we need — but that version number is young for a component on the security boundary.

CoDNA therefore defines its own `sandbox.Runtime` interface and treats the binding as an
implementation detail, so replacing it with a hand-rolled wazero host, or with a different
interpreter entirely, is a package swap rather than a rewrite. The interface is narrow by design:
compile a script, run it with a context, return proposed actions.

## Deferred

- **Budget alerts on a self-hosted instance.** The console opens an alert at 80% and at 100% of a
  hosted instance's month's model budget; a self-hosted one shows the month in `codna model show`.
- **Script libraries.** Shared helper modules across automations.

