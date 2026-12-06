<div align="center">

# CoDNA · ცოდნა

**Company knowledge, organized by AI agents and owned by you.**

*Status: working end to end, and in daily use. Releases are on the [releases page](https://github.com/Co-DNA/codna/releases), with what changed in [CHANGELOG.md](CHANGELOG.md); [docs/features.md](docs/features.md) lists everything that is built.*

</div>

---

## What CoDNA is

CoDNA is an open-source knowledge base built for the way companies actually work now: people ask
an AI agent a question, and the agent needs somewhere trustworthy to look. CoDNA is that place.

It exposes knowledge through an **MCP server**, so Claude, ChatGPT, Gemini, or any MCP-capable
client can search, read, write, and share documents directly — and through a **web UI** for the
humans who prefer to read and edit by hand. Both surfaces enforce the same permissions.

Everything is markdown with YAML frontmatter. Export produces a browsable file tree, not a
proprietary dump.

CoDNA ships as **one static binary** — API, MCP server, background workers, and web UI in a single
process with no runtime dependencies beyond Postgres and Typesense.

## The three spaces

Every document lives in exactly one space. The split is not cosmetic — it decides who may write,
whether an agent may rewrite in place, and how the document is surfaced.

| Space | What it holds | Who writes it |
|---|---|---|
| **`raw`** | Verbatim ingested material: uploads, pasted text, scraped pages, imported exports. Evidence — never edited; a newer copy of an import's source adds a version. | The ingestion pipeline |
| **`wiki`** | The curated knowledge base. Distilled from raw material or written directly. This is the space that answers questions. | People and agents |
| **`output`** | Artifacts produced for a specific task: reports, drafts, answers. Disposable by design. | Agents, mostly |

Anything in `wiki` should be traceable back to something in `raw`. Deleting an `output` should
never lose knowledge.

## How access works

Nobody sees everything — there are no administrators. A person sees:

- documents they created,
- documents shared with them, and
- documents shared with a group they are in, including **Everyone**, the group every person here
  belongs to.

A new document is visible only to its creator. Nothing is public by default.

Running the instance — adding people, filling groups, issuing tokens — is done by **management**:
a management token held by a console or other tooling, or the `codna` command on the host.
Management never reads a document. When someone leaves, it hands what they owned to someone who
stays; when a document is reported, it can take shares away or quarantine it — by what it may know
of the document, never by what it says. See [docs/permissions.md](docs/permissions.md) and
[docs/adr/0013](docs/adr/0013-no-administrators.md).

Sharing is where CoDNA tries to be smarter than a checkbox. Documents link to each other, so when
you share one, CoDNA walks the link graph and tells you what else that document depends on:

```
share engineering/onboarding.md with dana@example.com

  also suggested:
    laptop-setup.md        ← linked from onboarding
    vpn-access.md          ← linked from laptop-setup
    security-policy.md     ← linked from laptop-setup
```

You decide. Declined suggestions are remembered and not raised again.

## Automations

"Share everything tagged `runbook` with the ops team" is a one-time action. If you want it to keep
happening, ask your agent to write a script:

```js
// trigger: document.created, document.updated
export default function ({ doc, actions }) {
  if (doc.tags.includes('runbook')) {
    actions.share('group:ops', 'read')
  }
}
```

Scripts are not limited to document changes. They run on **any event** — a document you received
access to, a link that went stale or broken — or **on a schedule**:

```js
// schedule: 0 9 * * 1   (Mondays, 09:00)
export default function ({ codna, actions }) {
  const stale = codna.find({ space: 'wiki', updatedBefore: '-180d', tags: ['runbook'] })
  for (const doc of stale) {
    actions.notify(doc.createdBy, `${doc.title} has not been reviewed in six months`)
  }
}
```

Scripts run in a WASM sandbox with no network, no filesystem, and hard CPU and memory limits. They
*propose* actions; CoDNA validates each one against the script owner's own permissions before
applying it. Reads are scoped the same way. A script can never see or grant more than its author can.

## Documentation

Start with the architecture, then follow whichever thread you care about.

| Document | What it covers |
|---|---|
| [docs/features.md](docs/features.md) | Every feature in one table: what it does, and who has to switch it on |
| [docs/architecture.md](docs/architecture.md) | System shape, the event spine, milestones |
| [docs/mcp.md](docs/mcp.md) | The MCP endpoint: auth, tools, and what the model is told |
| [docs/data-model.md](docs/data-model.md) | The core tables and indexes, where each later table is described, plus worked traces of each core scenario |
| [docs/permissions.md](docs/permissions.md) | Who sees what, management and its tokens, how search is kept honest, share suggestions |
| [docs/security.md](docs/security.md) | For whoever assesses CoDNA: who signs in, who sees what, what AI tools and scripts may do, what leaves the instance, and the known limits |
| [docs/linking.md](docs/linking.md) | Link format, the four link states, rename and delete flows |
| [docs/files.md](docs/files.md) | Images and PDFs in a page: where they are kept, how they are served, what agents see |
| [docs/automations.md](docs/automations.md) | Triggers, script contract, sandbox, capability API |
| [docs/search.md](docs/search.md) | Typesense collections, ACL filtering, relatedness |
| [docs/ingestion.md](docs/ingestion.md) | File conversion and the raw → wiki flow |
| [docs/export.md](docs/export.md) | Frontmatter contract and the exported file tree |
| [docs/reference/](docs/reference/) | Written from the code: every [setting](docs/reference/settings.md), every [command](docs/reference/cli.md) and its flags, every [MCP tool](docs/reference/tools.md) |
| [docs/adr/](docs/adr/) | One record per architectural decision, including what was rejected |

## Stack

Go 1.27+ · PostgreSQL 17 · Typesense 29 · sqlc + goose · goldmark · OIDC · wazero + QuickJS · Svelte 5

The web UI is built with Vite and compiled into the binary with `embed.FS`, so Node is a
build-time dependency and never a runtime one.

See [docs/adr/](docs/adr/) for why each of these, and what the alternatives were.

## Running it

One command, on a machine with Docker (or Podman) and 2 GB of memory to spare:

```bash
git clone https://github.com/Co-DNA/codna && cd codna
./selfhost up
```

It asks for an address, your organisation's name and your email, writes every secret itself, and
starts a whole CoDNA: the server, Postgres, the search engine, and an identity provider that
people and their AI tools sign in through. Answer `localhost:8080` to try it on your own machine,
or a domain name for a server, which then serves HTTPS and gets its certificate itself. It ends by
printing where to sign in, with a password that works once.

Sign in, open **Connect an AI agent**, and Claude, ChatGPT, Claude Code or Codex connect with the
address alone. `./selfhost add-person` adds someone, `./selfhost backup` backs it up, and
[deploy/selfhost/](deploy/selfhost/README.md) has the rest.

To work on CoDNA itself, with the server running from source, see
[CONTRIBUTING.md](CONTRIBUTING.md#setting-up).

## Deploying

Three supported ways, all running the same binary — see [deploy/README.md](deploy/README.md).

| Strategy | Good for |
|---|---|
| [`./selfhost up`](deploy/selfhost/README.md) | Trying it, a small team, one machine: everything set up for you, sign-in included |
| [Kubernetes](deploy/kubernetes/) — manifests or [Helm](deploy/helm/codna/) | Existing clusters |
| [systemd](deploy/systemd/) | A VM or bare metal, no containers at all |

The image is under 50 MB: a static binary on distroless, running as a non-root user
with a read-only root filesystem and no shell. Builds are OCI-standard, so
podman, docker, buildah, and kaniko all work unchanged (docker needs `-f Containerfile`).

## What is built

[docs/features.md](docs/features.md) is the one list of what CoDNA does, feature by feature, with
who has to switch each on. [docs/adr/](docs/adr/) has the decision behind each, in the order they
were made, and [CHANGELOG.md](CHANGELOG.md) says what a release changed.

CoDNA is usable end to end today. More than sixty MCP tools over Streamable HTTP
([docs/reference/tools.md](docs/reference/tools.md) lists each one),
authenticated against your identity provider, give an agent exactly the
permissions of the person it acts for — Claude, ChatGPT, Claude Code and Codex connect with the
instance's address alone ([docs/connect.md](docs/connect.md)), and the web UI shows each person
how to connect theirs.
The web UI is a product in its own right: one New and one search (⌘K), a home that says where to
begin and where you were, folders that open as pages of their own, writing that looks as it reads
with drafts that survive a closed tab and someone else's save merged in as you write, history that
restores any version, sharing in one step with
what a page links to offered alongside, the wiki drawn as a graph of its links that moves like a map, or as a tree
whose branches are its folders and whose leaves burn brighter the more AI tools read them, an inbox that asks only what needs an answer, an automations page, and settings with an export of what you can read — in light and dark, on a phone, and from the
keyboard. To write, click into a page where you want to change it: the markdown shows only around
the cursor, `/` turns a line into a heading, a list, a to-do, a table or a link to a page, a toolbar
formats what you select, and a checkbox can be ticked while reading. Paste or drop a screenshot and
it shows where you put it, kept beside the page as a file of its own that only the page's readers can
open, and an agent can look at it too ([docs/files.md](docs/files.md)). A `mermaid` code block is
drawn as a diagram, in light and dark, and stays text that people and agents can change
([diagrams](docs/files.md#diagrams)). What is stored stays plain markdown, changed only where you
changed it.

Ingestion takes uploads, pasted text and whole directories into `raw`, converting markdown, HTML,
PDF, Word, CSV and JSON ([docs/ingestion.md](docs/ingestion.md)). From the web, a whole export --
Notion, Confluence, an Obsidian vault, files from Google Drive -- uploads as one zip and becomes a
folder of raw pages, its folders kept and its links between pages working, with a report of what it
could not bring over ([imports](docs/ingestion.md#imports)). On the host:

```
codna ingest --as you@example.com ./shared-drive      # PDFs, Word, HTML → raw
codna import --as you@example.com ./obsidian-vault    # a markdown tree, addresses kept
codna export --as you@example.com --with-history      # everything you can read, as files
```

An instance is run by management, not by an administrator: management tokens, an instance
identity, people and groups, handing on what someone who left owned, break-glass by metadata for a
reported document, a status endpoint, dead-letter handling and an audit of every change, through the
REST API or the `codna` command on the host — and none of it can read a document
([deploy/README.md](deploy/README.md#running-the-instance)). That is what a hosted version, or a
console managing several instances, builds on.

Automations are JavaScript an agent writes on request — "whenever a document is tagged runbook,
share it with ops" — running in a QuickJS sandbox, as their owner, and never able to do more than
that person could by hand ([docs/automations.md](docs/automations.md)).

Close to a thousand Go tests against real Postgres, Typesense and a signing identity provider,
over 400 unit tests for the web UI's logic, and over 280 browser tests against the real binary.
CI runs all of it on every push, except three that sign in through the dev Dex (one
Go test and two browser tests), which skip without it.

<p>
  <img src="docs/images/home.png" alt="The home page: how to get started, the pages read lately and those updated lately, with New, search, the inbox and the folder tree in the sidebar" width="49%">
  <img src="docs/images/document-dark.png" alt="A document in dark mode: its title once, Edit, Share and More, and the table of contents in a rail beside it" width="49%">
</p>

### What needs something beside it

The core calls a language model only where someone has set a key for one: the chat inside CoDNA,
agents that are asked or that write reports, and search by meaning. Without a key, those are off
and everything else works.

Recordings into transcripts, online meetings, and pages read aloud each need a service running
beside CoDNA. The core speaks to it over a small documented contract
([docs/transcription.md](docs/transcription.md), [docs/meetings.md](docs/meetings.md),
[docs/speech.md](docs/speech.md)), and **this repository holds no implementation of that
service**: you point CoDNA at one you run or write. Without one, a recording is kept and its page
says it was not transcribed, there is no Meeting button, and nothing is read aloud.

Not built: OCR for scanned PDFs, more than one organisation in an instance, a git mirror.

## Contributing

Bug reports and pull requests are welcome; larger changes start with an issue. See
[CONTRIBUTING.md](CONTRIBUTING.md) for how to set up, run the tests, and sign commits.
Security problems go to [SECURITY.md](SECURITY.md), not the issue tracker.

## License

[Apache-2.0](LICENSE). The code is free to use, change, and host. The CoDNA name and logo are
not covered by the license.
