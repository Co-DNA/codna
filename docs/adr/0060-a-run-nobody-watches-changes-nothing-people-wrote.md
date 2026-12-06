# 0060 · A run nobody watches changes nothing people wrote: an AI tool connected at /mcp/unattended writes as an agent account would

**Status:** Accepted · 2026-11-29, when Tornike asked for it to be built; built the same day.
Prompted by Mintlify, whose scheduled and triggered runs use only tools marked read-only and leave
every change to a person in a chat (in CoDNA's own knowledge base:
`wiki:research/mintlify-what-codna-can-learn`, idea 7). It applies the write rules of agent
accounts ([0021](0021-agents-are-members.md)) to a person's own runs.

## Context

Some AI runs have nobody watching them:

- **Inside CoDNA,** none of them can change a page unasked. The chat runs read-only tools and
  waits for its person before a write ([0050](0050-a-person-can-talk-to-codna-in-a-chat.md)). An
  asked agent runs only read-only tools ([0051](0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md)).
  A script is code its owner wrote, and the nightly memory run writes only its person's memory page
  ([0052](0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md)).
- **An agent account** reads only what it was given. It writes only its own pages in `output`, and
  it suggests the rest (0021, [0024](0024-suggested-edits.md)).
- **A person's own runs** are where the rule fails. A Claude routine that an automation starts
  reads and writes CoDNA through its maker's connector, as its maker
  ([automations.md](../automations.md#connections)). So do Claude Code run from cron and Codex
  automations. Each runs with everything its person may do: it edits the wiki, moves and deletes
  pages, and shares them, and no one looks before it does.

CoDNA cannot tell such a run from its person's own conversation. A routine uses the same connector,
the same client and the same token as its maker's chats on claude.ai. A claude.ai connector is
only an address, and carries no header. The run has to say what it is, and the address is all it
can say it with.

## Decision

**A second address, `/mcp/unattended`, is for runs nobody watches. An AI tool connected there signs
in as its person and reads everything they can read. It writes as an agent account would: its own
pages in `output`, suggestions, questions, comments, feedback and gaps. It changes nothing people
wrote: no editing or moving a page outside `output`, and no sharing, deleting, ingesting, linking,
automations or connections.**

### The address

- **`https://<instance>/mcp/unattended`,** beside `/mcp`. The sign-in is the same: the same realm,
  the same accounts, and a token for `/mcp` works there too. It has its own protected-resource
  metadata, at `/.well-known/oauth-protected-resource/mcp/unattended`, so a client that checks the
  metadata names the address it connected to finds that it does.
- **A person adds it as a second connector,** such as "CoDNA (unattended)", and makes it the only
  connector of their routines. Their chats keep the first one.
- **The web app's Connect page** shows both addresses, and says which is for what.

### What a run there may do

The caller is still the person, marked unattended. The permission policy gives such an actor an
agent's limits on writing, and its own reads:

- **Read and search** all the person can read, as at `/mcp`.
- **Create pages only in `output`, and change only their own pages there,** by edit, update, move
  within `output`, or revert. Their own pages elsewhere are theirs to change in a conversation.
- **Suggest a change to any page it can read** (0024). The page's editors decide; on the person's
  own page, the person does.
- **Put questions, comment, give page feedback, report gaps, and mark a page outdated,** as an agent
  account may. It cannot mark a page checked: "checked" is a person's word ([0056](0056-a-page-can-be-marked-checked-until-a-date.md)).
  It can say a page answers a gap, but cannot dismiss one ([0058](0058-an-ai-tool-says-what-it-could-not-find.md)).
- **It cannot** share, unshare, delete or restore a page, or share a folder. It cannot ingest into
  `raw`, propose links, accept or reject suggestions on pages it may not edit, write sheets or
  dashboards, or touch automations or connections. Its tool list is the agent account's, and a
  tool not on it is refused if called anyway.
- **Its instructions say so** in place of the usual ones: what it may do, and to suggest and ask
  for the rest.

### What does not change

- **`/mcp` is as it was.** The rule binds only a run that connects to the second address. A routine
  left on its maker's usual connector keeps all their rights, and the docs say not to leave it
  there.
- **It cannot change its person's chat memory,** though that page is in `output`
  ([0052](0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md), changed 2026-12-05):
  the memory steers every chat, and only its person changes it.
- **Agent accounts** are limited as before, at either address.
- **Reads are recorded** as any of the person's tool's reads are ([0033](0033-reads-and-edits-name-the-ai-tool.md)).
- **The web app** is untouched: the mark comes from the MCP address alone.
- **The REST API does not take a tool's token.** Changed on 2026-12-05: until then a token for
  `/mcp` also worked on the REST API, where neither this rule nor the cut-down tools held, so a
  run that could read its own token had the whole API. The REST API now refuses the identity
  provider's token with a 403 that names `/mcp`, and takes the web app's session or a service
  token. Which MCP address a run uses is still its maker's choice, as below.

## Consequences

- **A person can let a routine run without it changing their wiki.** What it would change waits
  as a suggestion, a question or a page in `output`.
- **The rule is opt-in, at the connector.** CoDNA can't force it on a routine that uses its
  maker's usual connector, and can't see which one a routine uses. Automations that start routines,
  the guide to agents that report back, and the skill for proactive agents all say to use the
  second address.
- **A person adds a second connector** and signs in to it once.
- **The person's own suggestions pile up** on their own pages, under their name, for them to decide.
  A run that would rather rewrite its own report keeps it in `output`.

## Alternatives rejected

- **Mintlify's rule, read-only tools only.** A run's point is often its report, its notes and its
  suggestions. Writing its own pages in `output`, and suggesting changes that someone must accept,
  leaves people's work as untouched as reading does.
- **Telling an unattended run apart by itself:** by the client, by a time window after an
  automation starts a routine, or by what it calls. A routine shares its maker's client and token,
  and anything inferred would also catch the person chatting.
- **A setting on the person's connected tool.** The tool their chats use is the one their routines
  use.
- **A header, or a parameter in the query.** claude.ai connectors take an address and nothing else,
  and a query string can be dropped or changed by a client. A path is part of the address the
  client is given, and of the metadata it checks.
- **Making routines sign in as agent accounts.** An agent account signs in with client credentials,
  which a claude.ai connector cannot do; and a person's routine should read what its person reads.
