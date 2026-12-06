# 0059 · Skills are served as MCP resources and prompts, to each caller the skills it can read

**Status:** Accepted · 2026-11-29, when Tornike asked for it to be built; built the same day. It
builds what [0022](0022-skills-are-wiki-pages.md) left for later ("when clients load skills from a
server, the same pages are served that way too … not built yet"), prompted by Mintlify, which serves
each docs site's skills as MCP resources (in CoDNA's own knowledge base:
`wiki:research/mintlify-what-codna-can-learn`, idea 4).

## Context

A skill is a page in `wiki:skills` (0022). On connect, the instructions end with the skills the caller
can read, and the model is told to read one with `get_document` before a task it fits. That has two
limits:

- **Claude Code keeps 2048 characters of a server's instructions.** The base instructions take most of
  them, so the line naming the skills fits about a dozen, and their descriptions only reach clients
  that keep more.
- **Only the model sees them.** A person can't pick a skill; they have to know it exists and ask
  for it by name.

MCP gives clients two things they already show people: **resources**, which Claude Code offers as
`@` mentions and claude.ai as attachments, and **prompts**, which Claude Code offers as slash
commands. There is no skills primitive in MCP yet, nor in the SDK CoDNA uses (go-sdk v1.8.0).

## Decision

**Each skill the caller can read is served as a resource, `skill://<name>`, and as a prompt,
`<name>`. Both are made from the page as it is when asked for, for that caller, by the same rules as
0022: an active page directly in `wiki:skills`, which the caller can read.**

*Since 2026-12-05 the rules of 0022 also ask who saved the page: a skill is served to a caller when
a skill writer or the caller saved the version that stands. A page anyone else saved there is not
served, by list or by name.*

### Resources

- **`resources/list`** gives the caller's skills, in title order, 200 at most: each with its URI
  (`skill://write-a-proposal`), name (the slug), title, description (0022's, cut at 300 characters)
  and `text/markdown`.
- **`resources/templates/list`** gives `skill://{name}`, so a client can read one by name.
- **`resources/read`** gives the skill as a `SKILL.md`: frontmatter with `name` and `description`,
  then the page's text. A skill the caller cannot read, a draft, or a page beneath `skills/` is
  "resource not found", as a missing one is.
- **Reading one counts as reading the page** (0033): under the person's tool, or the agent's reads.

### Prompts

- **`prompts/list`** gives a prompt per skill, named by its slug, with its title and description, and
  one optional argument, `task`.
- **`prompts/get`** gives one user message: the skill's address and title, the task when given, and
  the skill's text, to follow. In Claude Code a person types `/mcp__codna__write-a-proposal` and the
  skill is loaded for what they say next.
- It counts as a read, as above.

### What does not change

- **The instructions still end with the skills,** as 0022 says: a client that ignores resources and
  prompts, such as ChatGPT today, still learns of them, and `get_document` still reads them.
- **Nothing is installed.** Every list and read is made when asked, so a changed skill is served as
  it is now, and one unshared from someone stops reaching their tools at once.
- **The server says it has resources and prompts** when a client connects. It does not announce list
  changes: it keeps no sessions, and a client lists again when it reconnects.

## Consequences

- **A person can choose a skill,** not only hope the model does.
- **Skills beyond the dozen the instructions name** are reachable in clients that list resources or
  prompts.
- **A prompt's name is the page's slug.** Renaming a skill's address renames its command.
- **Clients differ.** Claude Code shows both; claude.ai shows resources; ChatGPT and others use
  neither, and keep to the instructions and `get_document`.

## Alternatives rejected

- **A public `/.well-known/agent-skills/index.json` and `skill.md`,** as Mintlify serves. An
  instance's skills are private to the people they are shared with; a public index would name them to
  anyone. A docs site that wants one is codna.me's, not an instance's.
- **Downloading skills as `SKILL.md` files** to install in a client. Copies go stale and outlive an
  unshare; served live, a skill is always the page.
- **A tool, `get_skill`.** `get_document` already reads one; a tool would be a second way to do the
  same thing, and it is the person who most needs to find skills, which tools don't help.
- **Waiting for an MCP skills primitive.** If one comes, the same pages are served that way too, as
  0022 says.
