# Security

How CoDNA protects what it holds, written for whoever has to assess it before a company puts its
knowledge in: who can sign in, who can see what, what AI tools and scripts are allowed to do, what
leaves the instance, and what CoDNA does not protect against. Each section says what is true and
links to the page that says how. To report a problem, write to **security@codna.me**; `SECURITY.md`
in the repository says what to include and when you will hear back.

An instance is one company's: one binary, one Postgres database, one search index, and a directory
of files, behind the company's own identity provider. Nothing is shared between instances, and
CoDNA calls no service its operator did not configure.

## The short version

- Every page is private to whoever made it until it is shared. There are no administrators, and
  nobody sees everything.
- People sign in through the company's identity provider, or with a password where there is none.
  CoDNA issues no tokens for people.
- An AI tool acts as the person who connected it and sees exactly what they see. An agent account
  sees only what was shared with it by name and writes only its own pages.
- Running the instance (people, groups, tokens) is separate from reading it. The credential that
  runs it cannot open a page.
- Scripts run in a sandbox with no network, no files and no clock, and reach the outside only
  through connections a person set up.
- A page is treated as hostile in the browser: sanitised, then held by an enforced
  Content-Security-Policy.
- What CoDNA does not defend against is [listed at the end](#known-limits), plainly.

## Who can sign in

**People** sign in to the web app through the identity provider (OpenID Connect, with PKCE, state
and a nonce) or, on an instance without one, with a password. An identity is matched on the
provider's issuer and subject, never on an email address.

- A session is a random value kept only as a hash, in a cookie no other host can set
  (`__Host-codna_session` over HTTPS; the sign-in's short-lived cookie is `__Host-codna_sso`, so
  another host cannot hand a browser a sign-in it started itself). It ends when the person signs out, changes their password or
  is deactivated, and otherwise after `CODNA_SESSION_TTL` (two weeks unless set).
- Passwords are hashed with argon2id. Failed sign-ins to one account are held back whatever
  address they come from, and a wrong email and a wrong password answer alike.
- Who gets an account is the instance's decision: management adds people, or the first sign-in
  through the provider makes one, for everyone the provider knows or only for the company's own
  domains ([permissions.md](permissions.md#management)).

**AI tools** (Claude, ChatGPT, Codex and others) connect over MCP with a token from the same
identity provider. CoDNA is an OAuth resource server: it checks tokens and issues none
([mcp.md](mcp.md#authentication)).

- A token never creates a person. Where people sign in through the provider, a tool's token is
  taken only from someone who has signed in to the web app at least once.
- A tool's token works at `/mcp` and nowhere else. The REST API refuses it, so a tool has the
  tools CoDNA gives it and not the web app's whole API.
- Offboarding stays in one place: an account closed at the provider can get no new token.

**Service tokens** (`codna_…`) are for the software that runs an instance, never for a person or
an AI tool. They are stored as SHA-256, shown once, revocable, and may expire. There are two
kinds ([permissions.md](permissions.md#service-tokens)):

| Scope | What it can do |
|---|---|
| `manage` | Run the instance: people, groups, tokens, connections, settings. It cannot open a page. |
| `watch` | Read the instance's status and usage, and nothing else. For a monitor. |

`/mcp` refuses service tokens, so no long-lived credential ever acts as a person.

## Who can see what

A person sees the pages they made, the pages shared with them, and the pages shared with a group
they are in. That is the whole rule, and it is applied in one place
([permissions.md](permissions.md#the-policy)).

- **Nothing is public by default.** A new page is its maker's alone.
- **A page someone cannot read does not exist for them.** Opening it answers "not found", its
  folder is not in their tree, a link to it shows no title, and search does not count it.
- **Search cannot leak.** The permission filter runs inside the search engine, every query carries
  one, and each hit is checked again against the database before it is shown
  ([permissions.md](permissions.md#keeping-search-honest)).
- **Data from another system keeps that system's owner in charge.** A page built from a
  connection's data is read only by people who may see that connection's data, whoever shares the
  page.
- **Files follow their page.** An image or a PDF in a page is served only to someone who can read
  the page, and a recording only to someone who can read its transcript.

### Whoever runs the instance

There are no administrators among the people. One built-in principal, **management**, runs the
instance through a `manage` token or the `codna` command on the host. It adds and deactivates
people, changes groups, issues tokens and reads usage as counts. No route lets it read a page's
title, address, tags or content, search, or change what a page says. For a page reported as
holding something it should not, management can act on its metadata alone: take a share away or
quarantine it, without reading it.

Management is the operator, and is trusted. [Known limits](#known-limits) says what that means.

### What is recorded

- Every change management makes is in an append-only audit, written in the same transaction as the
  change, with the token that made it. Never content.
- Every share and revoke is kept, with who made it and why.
- Every version of a page is kept, and each says how it was made: the editor, an AI tool by name,
  an automation, an import.
- Which AI tools opened a page is counted per person, tool, page and day, and shown to the page's
  readers without names unless the instance chooses to name people
  ([permissions.md](permissions.md#what-ai-tools-read)).
- Every run of a script is recorded: what it read, what it proposed, and what was applied or
  refused and why.

## What AI tools and scripts can do

### A person's AI tool

It acts as the person: the same pages, the same rights, through the same checks as the web app.
What narrows it is the list of tools ([mcp.md](mcp.md#tools)), not a second permission system.

- It shares nothing without the person: a share is previewed, and the person chooses.
- It cannot make a connection or set a secret. Secrets are typed only into CoDNA's own pages.
- Guidance for tools (a [skill](skills.md)) reaches other people's tools only when someone
  management named as a skill writer saved it. Anyone can write a page; CoDNA presents only those
  as instructions.

### The built-in chat

The chat is an AI tool like any other and acts as its person. A tool that changes something waits
for the person to say yes, and the card shows everything the call was given, whole. Its memory of a
person is a page only that person changes ([chat.md](chat.md)).

### A run nobody watches

A scheduled job or routine connects at `/mcp/unattended`. It reads what its person reads, and can
write only its own pages in `output`. It cannot edit what people wrote, share, delete or restore:
it suggests, and a person decides ([permissions.md](permissions.md#a-run-nobody-watches)).

### Agent accounts

An agent is a member of its own, with a service account at the identity provider. It is in no
group, so it reads only what its responsible people shared with it by name, read only. It writes
only its own pages in `output`, and shares and deletes nothing
([permissions.md](permissions.md#agents)).

### Automations

An automation is a small script that runs as its owner, with its owner's rights and no more
([automations.md](automations.md#the-sandbox)).

- It runs in QuickJS compiled to WebAssembly: no network, no file system, no clock, no randomness,
  no `eval`, no imports. The only things it can touch are the ones CoDNA hands it.
- Each run has half a second, 16 MB, 50 actions and 20 reads. Over a limit, nothing is applied.
- It reaches outside only through a **connection** a person or management made, by name. The
  script never sees the address or the secret.

## What leaves the instance

Nothing, until someone configures it. Each way out is listed here.

| Where | What is sent | Who switches it on |
|---|---|---|
| A model provider (Anthropic, Google, OpenAI) | The conversation or pages a person's chat, an asked agent or a script works on | Management, by giving the instance a key, per provider |
| Search by meaning | Every page's text, to the embedding model's provider | Management; off unless chosen ([search.md](search.md)) |
| Transcription, meetings, read aloud | A recording's audio, a meeting's call, a page's text | The operator, by connecting each service |
| A connection (Slack, Teams, an API, a database, a webhook) | What a script or a person sends through it | Its owner; management decides whether people may make them and to which hosts |
| Email | Notifications | The operator, by giving an SMTP address |
| The identity provider | The sign-in itself | The operator |

- **Outbound requests are guarded.** A connection reaches public addresses only, checked on the
  address actually dialled after the name resolves, through no proxy and following no redirects. A
  database on the instance's own network is reachable only where the operator allows private
  sources.
- **Secrets are sealed.** A connection's address and header, and each model key, are encrypted in
  the database with AES-256-GCM under a key the operator holds (`CODNA_SECRETS_KEY`). Nobody reads
  them back, their owner and management included.
- **Registering a self-hosted instance** is asked once by `./selfhost up`, and only a yes sends
  anything: the first person's name and email, the organisation, the address and the version, to
  codna.me, by the script and not by CoDNA. With nobody at the terminal it is not asked.
- **Incoming addresses** (`/in/…`), where another app starts an automation, are kept hashed,
  compared in constant time, limited, and kept out of logs.

## What the browser will run

A page shows whatever its author, an AI tool or an import put in it, so the web app treats every
page as hostile. `SECURITY.md` in the repository gives the policy line by line.

- A page's markdown is sanitised before it is drawn. It keeps no script, no form or control that
  submits, no dialog or popover, no `<style>` block, and of a `style` attribute only a short list
  of harmless declarations.
- An enforced Content-Security-Policy stands behind the sanitiser: scripts only from the instance
  and only as built, no plugins, no framing by another site.
- The API takes a change from a browser only when it comes from the instance's own pages, and
  only in the kinds of body the web app sends, never those a form or a link can.
- A page loads no picture or sound from the instance's own addresses but its own files, and the
  API refuses a read a browser makes to draw something, except the few the web app loads that way,
  so opening a page never has the reader call the API without knowing.
- A file opened on its own runs nothing: its type is fixed at upload, SVG is refused, and it is
  served sandboxed ([files.md](files.md#over-http)).
- A dashboard's drawing is the one page file whose script runs. It runs in a sandboxed frame with
  an origin of its own and is handed only its own page's data
  ([dashboards.md](dashboards.md#serving-the-drawing)).

## Data at rest, retention and deletion

- **Where it is.** Pages, versions, shares and audit are in Postgres. Page text is also in the
  search index. Files, uploads and recordings are in the storage directory. All three are the
  operator's to place, encrypt and back up.
- **What is kept.** Every version of a page, for as long as the page exists.
- **What goes, and when.**

| What | Kept |
|---|---|
| A deleted page, in the trash | 30 days (`CODNA_PURGE_AFTER`), then purged with its files, its original upload and its recording |
| A file no version of its page ever named | 30 days |
| Counts of what AI tools read, and what they said of a page | 90 days |
| A closed chat conversation | 90 days |
| What a script read through a connection, and the text it asked a model | 30 days |

- **When someone leaves.** Deactivating a person ends every session at once. Their pages stay,
  attributed to them, until management hands them to someone who stays. What was kept for them
  alone goes at once: their chat conversations and its memory of them, and the voices they named
  in recordings.
- **Export.** A person can export everything they can read as markdown ([export.md](export.md)).
  `codna export --all` on the host exports everything, and each run is in the audit, as is each
  run on the host that exports, imports or ingests as a named person.

## Limits and abuse

- **Rate limits**, a minute at a time, answered with 429 and `Retry-After`
  ([settings](reference/settings.md#rate-limits)): password sign-ins and the doors that need no
  sign-in are limited by caller address; uploads and anything that calls a model are limited per
  person, across the web app and their AI tools together.
- **Size limits**: 64 MiB for an upload, 512 MiB for an import archive, 4 GiB for a recording, all
  settable. Archives are guarded against path traversal, links and decompression bombs.
- **Spend**: management sets a monthly budget for models, and sees what each person's chat cost.

## How it is built and shipped

- One statically linked binary, in a distroless container that runs as a non-root user. No debug
  or test endpoints are built in.
- A release is built from a tag on `main`, on runners that are new for every job, with no cache,
  by actions pinned to a commit.
- Every push is scanned for known vulnerabilities: `govulncheck` on the Go code that is called and
  `npm audit` on the packages the web app ships.
- The permission rules are tested by walking every API route, not the ones someone remembered, and
  every browser test fails on a Content-Security-Policy violation.
- Tokens, passwords and secrets are never written to logs or audit rows.

## Known limits

What CoDNA does not protect against, or protects only partly. None of this is hidden in the code;
it is here so an assessment starts from it.

- **Whoever runs the instance can reach its content.** Management cannot open a page through any
  route, but it runs the instance, and three of the things it does can end with content in
  someone's hands: handing a departed person's pages to someone else, setting a password on an
  instance without single sign-on, and pointing an agent's answers at a connection. Each is
  deliberate, narrowed, told to the people concerned and written to the audit
  ([permissions.md](permissions.md#management)). Hold a `manage` token like a root password.
- **The host is fully trusted.** Whoever can run `codna` on the server, reach the database or read
  a backup can read everything. CoDNA encrypts connection secrets and model keys, not pages:
  encryption of the database, the search index, the storage directory and backups is the
  operator's. Nothing records what is done to the database directly.
- **The identity provider is fully trusted** to say who someone is. A provider that lets anyone
  register can let anyone in where accounts are made on first sign-in; limit that to the company's
  domains.
- **A session outlives the provider's say.** Someone the provider stops letting in keeps a web
  session made earlier until it runs out. Deactivating them in CoDNA ends it at once; otherwise
  shorten `CODNA_SESSION_TTL`.
- **A meeting's guest link outlives a share.** Everyone who can read a meeting's page sees its guest
  link, which lasts as long as the meeting does (one planned ahead, up to 90 days) and cannot be
  changed. Someone the page is no longer shared with can still join the call with the link they
  saw; they cannot read the page, its recording or its transcript. Ending the meeting closes it
  ([meetings.md](meetings.md)).
- **An AI tool can be steered by what it reads.** A page, an email or a web page a tool reads may
  hold text written to redirect it, and a person's tool acts with that person's rights. CoDNA
  bounds what follows: the chat asks before it changes anything, unattended runs and agents cannot
  edit what people wrote or share, and nothing but a named skill writer's page is presented as
  instructions. What a model does with text it reads is otherwise the model's and its client's to
  defend.
- **A taken address tells that something is there.** Creating or moving a page to an address
  another page already holds is refused, readable or not. It tells nothing of what the page says
  or whose it is.
- **Response time can tell a page someone may not read from one that does not exist.** Both are
  answered "not found", but finding a page and then refusing it takes a little longer than finding
  nothing, by about a millisecond on the same machine. Asked by address, that tells no more than a
  taken address does; asked by id, the caller must already hold the id, which is random. Equal
  timing would mean every lookup doing the same work whether or not a page is there, so it is not
  attempted. It tells nothing of what a page says or whose it is.
- **A picture at a web address tells its host the page was opened**, from which IP address and
  when, as an email's remote images do. Imports keep their images as the page's own files, so this
  applies only to pictures written as web addresses.
- **A dashboard's drawing can call out over WebRTC**, the one way out no browser policy closes yet:
  it could tell a server it was opened and send its own page's data. It reaches no other page.
- **Rate limits are a brake, not a wall.** They are counted in the server's memory, so a restart
  clears them. Limits by caller address rely on the proxy in front of CoDNA saying who the caller
  is: behind a proxy that sends no forwarding header they do not apply, and people behind one
  shared address share its allowance. Unless the proxies are named (`CODNA_TRUSTED_PROXIES`),
  every private address is taken for one, so behind a proxy that adds to the forwarding header
  rather than replacing it, a caller on a private network may be counted under an address of its
  own choosing.
- **Denial of service by someone signed in** is bounded by the limits above, not ruled out.
- **A budget is checked before a model is asked and charged after.** Asks that start together each
  pass the check, so a month can end a little over its budget, by what those asks cost; the rate
  limit on costly calls bounds how many there can be. Reserving the cost first would need it known
  before the model answers, which it is not. The chat has a budget per person; finding pages by
  meaning and an automation's asks draw only on the instance's month.
- **The chat's one-message-at-a-time rule holds within one server process.** Two processes
  serving one instance could each answer a message of the same person at once. CoDNA is run as one
  process per instance.
- **A sealed secret is not tied to the row it is stored in.** Connection secrets and model keys
  are encrypted with the instance's key, and someone who can write to the database could move one
  sealed value to another row, where it would be used. Whoever can write to the database can
  already do anything (the host is trusted, above), so the values are not bound to their rows.
- **The sandbox rests on its WebAssembly runtime.** Scripts are held by wazero and a QuickJS
  binding, with CoDNA's own narrowing on top. A flaw in either is a flaw in the sandbox, which is
  why a script also runs with its owner's rights only and no ambient access.
- **A release's checksums are not signed**, and base images are named by tag, not digest.
- **`./selfhost up` is a quick start, not a hardened install.** CoDNA and its identity provider
  share one Postgres account, which owns both databases; the images it runs are named by tag, so
  a new pull can bring a new build; `./selfhost backup` writes the databases and the secrets
  unencrypted, for the operator to encrypt and copy off the machine; and nothing clears away the
  AI tools that registered themselves with its identity provider, which lets no more register past
  its limit (200 by Keycloak's default) until unused ones are removed in its admin console. A
  production install keeps the accounts apart and pins what it runs
  ([deploy/README.md](../deploy/README.md)).
