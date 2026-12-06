# Changelog

What changed in each release, for someone running CoDNA. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/). Before 1.0, a minor version may change behaviour; the
entry says so, and [deploy/README.md](deploy/README.md#upgrading) says what an upgrade needs.

A line belongs here when someone running or using CoDNA would notice the change. The reasoning
behind a change is in its record in [docs/adr/](docs/adr/), not here.

## Unreleased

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
- The Claude Code plugin files a session's note only through a connection at exactly its own
  CoDNA's address, and no longer reads `CODNAPLUGIN_SERVER` or `CODNAPLUGIN_DATA`, which a
  project's settings could set to send the note elsewhere. What `brief` last said is shown at a
  session's start as a quote of what people wrote.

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
