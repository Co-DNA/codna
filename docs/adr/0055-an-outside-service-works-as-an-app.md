# 0055 · An outside service works as a CoDNA app: a dashboard's click starts an automation, a script hands a recording out by a short-lived link, and brings a file back as a recording

**Status:** Proposed · 2026-11-27, and built as proposed. Asked for by a project that drives an
outside video service from a dashboard. It extends the dashboard's state
([0042](0042-a-dashboard-keeps-what-people-change-in-it.md)), calls
([0028](0028-scripts-call-the-apis-they-read.md)) and their answers
([0030](0030-a-calls-answer-runs-the-next-step.md)), and recordings
([0017](0017-recordings-become-raw-transcripts.md)). The sandbox ([0007](0007-quickjs-sandbox.md))
does not change: a script still only proposes.

## Context

A team wants a page where people start work that a service outside CoDNA does, and see it come
back. The first is a training-video studio: someone uploads a source video as a recording, picks
options on a dashboard and clicks **Make the lesson**. A service (transcription, translation, voice,
rendering) does the work, reports progress, and hands back a finished video, which should become a
recording page: played in CoDNA's own player, transcribed, searchable.

What CoDNA has today covers the middle: the dashboard remembers the request (`codna.remember`,
0042), an automation calls the service (`actions.call`, 0028), the service reports to an incoming
connection ([0027](0027-other-apps-start-automations.md)), and a second automation writes the
progress into the dashboard's datasets ([0036](0036-a-page-can-be-a-dashboard.md)). Three things
are missing:

1. **Nothing hears the click.** A state change makes no version and raises no event. To react, an
   automation polls on `* * * * *`: the click waits up to a minute, and the automation runs 1,440
   times a day doing nothing.
2. **The service can't get the recording.** A call carries at most 256 KB of JSON, and the service
   has no CoDNA session. Uploading the source as a recording is the right place for it (it is the
   company's, private until shared), but then it can't leave.
3. **Nothing comes back but JSON.** A call's answer is at most 1 MB of text, and no step turns a
   file into a page.

The usual workaround is an agent token held by the service, which can then read and write
everything its person can. That is far more than "this one video, for two hours".

## Decision

### 1. `state.changed`: a trigger when a page's state changes

- **Emitted** whenever what a page keeps changes: a drawing's `codna.remember` or `codna.add`, a
  person or AI tool through `POST /api/documents/{id}/state`, `publish_dashboard` with `remember`,
  and a person clearing keys under the page. One request is one event, however many keys it
  changes.
- **Subject:** the page whose state changed. A drawing that changes a data page's state (0042)
  changes that page, so that page is the subject.
- **What the script is told:** `doc` is the page, as for any event, read as the automation's owner.
  `actor` is who changed it, as for any event. `event.state` is
  `{ changes: [{ key, value }], drawing }`: each key as it now is (`null` when it was taken out, the
  sum for an `add`), and the drawing's file name when a drawing asked.
- **Scope:** the scopes that exist (space, folder, tags), and a new one, **one page**
  (`scope.document`, `scope_document` over MCP), given as an address or id, which must be a page
  the owner can read. It is kept by id, so a moved page stays in scope. A dashboard is one page,
  and a folder is coarse.
- **Loops:** a script cannot change a page's state (it has `actions.remember` for its own), so an
  automation's run raises no `state.changed`. Were that to change, the change would carry its
  cascade depth like any other write, and the depth limit would hold.
- **The one rule of 0042 stands:** a drawing only remembers. What gets called, and with what, is
  decided by the owner's automation.

### 2. `codna.mediaLink`: a recording handed to a connection by a short-lived link

```js
const link = codna.mediaLink(doc.state.source, { expires: '2h' })
actions.call('video-studio', { method: 'POST', path: '/jobs', body: { video: link, … } })
```

- **What a script gets** is a stand-in, not the link: a string such as
  `codna-media-3f9a…-01`, or `null` when the page is not a recording its owner can read.
  `{ as: actor }` asks that a person, such as whoever clicked, can read it too: a dashboard's state
  is anyone's who can edit it, and without `as` they could choose a recording only the owner can
  open. The
  stand-in becomes a link only where it is sent: **in a call's body or query.** Anything else that
  holds it, a write, an email, a post, a question, is refused, saying so. So a link never lands in a
  page, a message or a record.
- **When the call is made,** CoDNA makes the link and puts it in place of the stand-in: an
  unguessable address, `https://<instance>/media/<token>`, with a 256-bit token of which only a hash
  is kept. It is good for `expires` from then: an hour by default, at least 5 minutes, at most 6
  hours. A call tried again gets a new link.
- **What the link answers:** the recording's bytes, to GET and HEAD, with ranges, so a service can
  read part of it or resume. Nothing else. Each request is checked: the link has not expired, the
  page is still there, its owner can still read it, and connections are still switched on. Any of
  those failing, the link answers 404.
- **Only a script makes one,** for a page its owner can read that holds a recording. A drawing
  cannot, nor can an AI tool or the API. At most 10 a run.
- **Logged on the run's record:** each link (page, connection, when it expires) and each use (when,
  which range, how it was answered, from what address), kept as it arrives, kept 30 days. The token
  is left out of the request log, as an incoming connection's address is (0027), and out of what an
  API answers, however it writes the link back. A link passed back some other way is refused in
  any action.
- **The rest of 0038 holds:** a page holding a connection's data is read only by those who may see
  it, and so is linked only for them.

### 3. `actions.import`: a file brought back from a connection as a recording

```js
actions.import('video-studio', {
  path: `/jobs/${job}/video`, into: 'raw:video-studio/lessons', title: 'Lesson 4', tags: ['lesson'],
}, { then: { lesson: 4 } })
```

- **When:** after the run commits, like a call.
- **The request:** a GET to a path beneath an http connection's address, with its headers and
  credential, as a read is made: public addresses only, no redirects. The answer has 30 seconds to
  start and an hour to arrive (two minutes without a byte gives up), and is streamed straight to
  storage. Three are made at once on an instance.
- **Accepted:** a 2xx answer that is audio or video: the same sniffing of its first bytes as an
  upload, and a declared type of `audio/*`, `video/*`, `application/octet-stream` or none.
  Anything else is refused and the record says why. The limit is an upload's (4 GiB unless the
  instance says otherwise).
- **What it becomes:** a recording, exactly as an upload is: a raw page at `into` (a raw folder;
  by default the month's, as an upload), with `title` (else the file's name) and `tags`, created as
  the automation's owner and private to them, transcribed by the instance's transcription service
  when it has one. The page says it was imported, and from which connection.
- **Marked:** the page holds the connection's data, and whatever the run had, so it is marked with
  them (0038), in the transaction that makes it.
- **Tried again** when nothing arrived or it broke off (no answer, 408, 425, 429 or 5xx, or the
  stream ended early), up to five times. A GET applies nothing, so this is safe. A refusal (another
  4xx, not media, too large) is final.
- **`then`:** the automation runs again, as for a call (0030): `event.type` `'call.answered'`, and
  `event.answer` is `{ status, address, document, bytes, method: 'GET', path, connection }`, or
  `{ error, … }` when nothing was made. It counts as a step of its chain.
- **Records:** the import is kept on the run's record, as a call is: the path, its status, the size,
  and the page made. At most 5 a run, beside its 20 calls, and 50 a day for one automation.

## Consequences

- **A dashboard can start work at once,** and an automation that hears one page runs only when
  that page changes.
- **A recording leaves only as far as its owner's script sends it,** to a connection its owner
  may use, for at most 6 hours, and every use is on the record. The service can pass the link on
  within that time, as it could pass on a file it downloaded: the record shows from where each use
  came.
- **The bytes go through the instance:** a 4 GiB recording read by a service is 4 GiB out of the
  instance, and an import 4 GiB in. Both use the storage's own streaming; nothing is held in memory.
- **Files arrive through the instance's network, under its limits,** not through a shared
  service account: whoever owns the automation owns what it brought in.

## Alternatives rejected

- **Polling the page every minute** (today's workaround): a minute's wait for a click, and 1,440
  empty runs a day.
- **Giving the service an agent token:** it can then read and write everything its person can,
  for as long as the token lives.
- **Sending the recording as a call's body** (`actions.call(conn, { attach: page })`): a call has
  30 seconds, a 4 GiB body would be sent again on every retry, and services generally want to pull a
  large file at their own pace, in ranges. A link gives that with less.
- **Handing the script the link itself:** it could write it into a page shared more widely than the
  recording, or into an email, and the run's record would hold a working link. The stand-in keeps
  the link where it is sent.
- **A stand-in anyone can write,** such as `{{media:raw:…}}`: text that came in from outside (an
  incoming request, a call's answer) and was passed on could then ask for a link to any recording
  the owner can read. The stand-in carries a nonce that only this run's `codna.mediaLink` knows.
- **A trigger per state key** (`state.changed:request`): the scopes and the script's own `if` do it,
  and a request that changes three keys would start three runs.

## To settle

1. The names: `state.changed`, `scope.document`, `codna.mediaLink`, `actions.import`.
2. Links: an hour by default, 6 hours at most, 10 a run; in a call's body or query only.
3. Imports: 5 a run and 50 a day, an hour to arrive, five tries; the answer as `call.answered`.
4. Whether `actions.post` should carry links too (not now: a call's connection says which methods
   it takes, a post's does not).
