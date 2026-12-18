# Changelog

What changed in each release, for someone running CoDNA. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/). Before 1.0, a minor version may change behaviour; the
entry says so, and [deploy/README.md](deploy/README.md#upgrading) says what an upgrade needs.

A line belongs here when someone running or using CoDNA would notice the change. The reasoning
behind a change is in its record in [docs/adr/](docs/adr/), not here.

## Unreleased

### Added

- Where Teams recordings are fetched, Home says that recorded meetings arrive by themselves and when
  CoDNA last asked Microsoft. Someone whose meeting was recorded sees it there until its page is
  filed, and is told when Microsoft has not been answering about their meetings (ADR 0041).
- In the desktop app, a chat conversation can work in a folder on the person's computer: the app
  runs the file and command steps the model asks for and sends back what they answered, and a
  change or a command waits for the person's yes (ADR 0071).
- A person can add an API key of their own for Anthropic, OpenAI or Gemini in Settings, once
  management allows it (`codna model set --own-keys on`). Their chat then offers every model the key
  reaches, billed by their provider and counted against no budget here (ADR 0072).
- A person's chat remembers the model they chose, in the web app and the desktop app alike.
- An AI tool connected over MCP, such as Claude Code, can start CoDNA sessions and wait for their
  reports: `start_session`, `list_sessions`, `wait_sessions`, `read_report`, `send_to_session` and
  `stop_session`. The person sees them in their chat under "Sessions from" the tool (ADR 0070).
- `/fork` copies a chat conversation into a new one, to try another way from where it stood.
- Automations can run when a chat session ends, on `session.ended`, with its report.
- A desktop app can sign in through the browser, so accounts that use single sign-on work in it
  too: the app opens `/auth/desktop`, the person signs in as usual, and the app trades a one-time
  code for a session of its own (ADR 0069).
- A Desktop app page, in the account menu, offers CoDNA Desktop for macOS, Windows and Linux,
  the visitor's own system first, and gives the address to sign in with.
- A query a person makes through a postgres connection, from their chat or their own AI tool, is in
  management's audit as `connection.read`: who asked, the connection, whether it was answered and
  how many rows it gave. The statement and its parameters are not kept.

### Changed

- Once a person writes again, what CoDNA's tools answered earlier in the conversation is sent to
  the chat's model cut to its first 2,000 characters, as are long values the model wrote into its
  calls then; the turn in progress is sent whole. A page read once is no longer sent whole with
  every message after it, so a long conversation costs much less. The model calls the tool again
  when it needs the rest.
- The chat sends its model CoDNA's core tools with each call, and names the rest, which the model
  turns on when it needs them. A call carries about 5,000 tokens of tools where every tool came to
  about 18,700, so the chat costs less from the same budget.
- What Gemini and OpenAI read from their own caches is counted at the cached price, not the full
  one. Gemini 3.8 Flash's cached tokens cost a tenth of its input price; an OpenAI model's count
  once management gives its price a cached figure (`--price openai/gpt-6.2-sol=2/10/0.10`). Tokens
  OpenAI writes to its cache count at a quarter more than the input price, as it bills them.
- Gemini 3.8 Flash is counted at Google's new list price from midnight UTC on 1 January 2027:
  $1.50 a million tokens in, $7.50 out and $0.15 read from its cache, twice the introductory
  rates. The same monthly budget then buys half as many calls; a price management set stays.
- A chat answer runs on the server: closing the window, sleeping the laptop or losing the network
  no longer stops it, and a window that comes back follows it from where it was. Stop is a button
  of its own. An answer runs at most 15 minutes, and one cut short by a restart says so (ADR 0070).
- A person keeps several chat conversations open, in the web app and the desktop app, and up to
  three answer at once. New conversation no longer closes the one before (ADR 0070).
- A chat conversation can start sub-sessions that work side by side on pieces of a task and
  report back; it then answers from their reports. They change pages without asking by default
  (sharing, deleting and sending outside still ask), and are listed under their conversation
  (ADR 0070).
- Activity (⌘.) lists every chat conversation and sub-session by what it needs, and answers what
  waits for a yes without opening it. The message box takes commands after `/`: `/spawn`,
  `/open`, `/send`, `/wait`, `/report`, `/stop` and `/sessions`. The web app and the desktop app
  tell you when a conversation waits on you, finishes or fails while you look elsewhere
  (ADR 0070).
- Someone a transcript is shared with can say who its speakers are, on the page or through their
  AI tool; before, only whoever added the recording could. Whoever added it is told in their
  inbox, and the page's history says who gave which name. A voice named that way is remembered for
  the one who named it.

### Fixed

- `./selfhost` runs the instance with what its `selfhost.env` says, whatever the shell has: a
  variable of the same name exported there, such as `PUBLIC_URL` or `TYPESENSE_API_KEY`, used to
  take the place of the instance's own.
- A link opened while signed out, from a chat message or an email, ends at its page once the person
  has signed in, with a password or through single sign-on; before, every sign-in ended at Home and
  the link had to be opened again. A sign-in that fails keeps the page for the next try.
- Teams recordings keep coming for a person when Microsoft stops answering for their saved list:
  a list it times out on starts again from the beginning, as one it has forgotten already did, and
  nothing is filed twice. Before, that person's new recordings were never fetched (ADR 0041).

## 0.1.1 - 2026-12-06

Security fixes from a review of 0.1.0, and two fixes to automations. Upgrading from 0.1.0 runs
migration `00071`; nothing else is needed: [deploy/README.md](deploy/README.md#upgrading).

### Fixed

- An automation's `actions.notify` about a page reaches only those who can read it, and their inbox
  links to the page; one that would reach nobody who can is refused, and the run's other actions
  go ahead. Before, it reached everyone it named, without the page.
- An automation that shares a page and then emails the people it shared with, in the same run,
  reaches them; before, the email was refused as nobody it named could read the page. A share
  earlier in the run counts for a notification too, and a dry run says the same.

### Security

- Improve's review page carries the connection-data marks of what its runs had, so shared, it opens
  only for people who may see that data.
- `codna export --as`, `codna import` and `codna ingest` are recorded in the management audit
  (`export.as`, `import.as`, `ingest.as`), naming the person they acted as.
- A page no longer loads a picture, sound or video from the instance's own addresses other than its
  own files; such an image shows its caption.
- `CODNA_TRUSTED_PROXIES` names the proxies in front of CoDNA. Set, only they are passed over when
  a caller's address is read for the rate limits, so a caller on a private network behind a proxy
  that adds to `X-Forwarded-For` is counted under its own address. Unset, nothing changes.
- A PDF is read in a process of its own, stopped if it runs past its time: a malformed PDF that
  never finishes fails with a reason instead of holding a core of the server.
- `/readyz` names a failed check as `unavailable` and logs why, and `/mcp` tells a client only
  that the identity provider could not be reached: neither answers with errors that name addresses
  inside the hosting network.
- What you gave someone (`shared_with`), your keeper's proposals and your own suggested changes no
  longer name a page you can no longer read, as it is now.
- A write from a browser with no `Authorization` header is taken only with the bodies the web app
  sends (JSON, the three uploads, a recording's pieces, or none at all); any other content type is
  refused. Clients with a token are not affected.
- The cookie that carries a single sign-on through the identity provider is `__Host-codna_sso`
  over HTTPS, so no other host under the same domain can set it. A sign-in begun just before an
  upgrade may need starting again.
- The API's answers carry `Cache-Control: no-store`.
- A mention or a question refused because of whom it names says only that it would reach nobody
  who could read or answer, not whether the address is an account or what kept it out.
- An automation's queued posts, calls and imports check again, when they are sent, that the
  automation's owner is still active and may still use the connection; if not, they are not sent.
- An agent's answer waiting to be posted is checked again when it goes out: if whoever lent the
  connection may no longer lend it, or the agent's answers were moved or taken away, it is not
  sent, and its question says why.
- An incoming address tells a retry of a signed delivery by what the signature covers: the signed
  delivery id where the scheme has one, otherwise the body: under a GitHub or plain HMAC signature,
  two deliveries with the same body within the retry window are taken as one.
- A script's call may not set a header that asks the other side to treat it as another method
  (`X-HTTP-Method-Override` and its kin).
- Where a request to an incoming address or a media link came from is now read as the rate limits
  read it, so a sender cannot show an address of its own choosing.
- A dashboard opens a web page only right after the reader clicks in it; otherwise it asks first.
- Migration `00071` clears what an agent's kept questions recorded of who asked them, which the
  API never showed.
- The Claude Code plugin files a session's note only through a connection at exactly its own
  CoDNA's address, and no longer reads `CODNAPLUGIN_SERVER` or `CODNAPLUGIN_DATA`, which a
  project's settings could set to send the note elsewhere. What `brief` last said is shown at a
  session's start as a quote of what people wrote.
- `./selfhost up` gives the search index its key in the environment rather than on its command
  line, and runs CoDNA with no Linux capabilities and no way to gain one. `./selfhost backup` writes
  each backup into a new folder of its own, opened to its owner alone, and no longer changes the
  directory it is given.

Where it is: binaries for Linux and macOS on the
[release page](https://github.com/Co-DNA/codna/releases/tag/v0.1.1), the image as
`ghcr.io/co-dna/codna:0.1.1`, or a clone and `./selfhost up`.

## 0.1.0 - 2026-12-06

The first release: everything in [docs/features.md](docs/features.md) as it stands at the tag.

- a knowledge base of markdown pages in three spaces (`raw`, `wiki`, `output`), private to their
  author until shared, with history, links that survive a move, comments, suggested changes and
  checks;
- an MCP server that Claude, ChatGPT and other AI tools connect to, each acting as the person who
  signed in, and a web UI over the same permissions;
- search by word and, with a model key, by meaning;
- ingestion and imports (files, Notion, Confluence, Obsidian, Google Drive), recordings and
  meetings through a transcription service, dashboards and sheets;
- automations in a sandbox, connections to other services, questions put to people, agent
  accounts, and a chat for people with no AI tool of their own;
- management without administrators: tokens, groups, an audit, break-glass by metadata, export;
- `./selfhost up`, Kubernetes manifests, a Helm chart and systemd units. `./selfhost up` asks once
  whether to register the instance with codna.me for security notices, and sends nothing unless
  told yes.

Schema migrations up to `00070` are part of it. Upgrading an instance that ran a build from before
the tag: [deploy/README.md](deploy/README.md#upgrading).

Where it is: binaries for Linux and macOS on the
[release page](https://github.com/Co-DNA/codna/releases/tag/v0.1.0), the image as
`ghcr.io/co-dna/codna:0.1.0`, or a clone and `./selfhost up`.
