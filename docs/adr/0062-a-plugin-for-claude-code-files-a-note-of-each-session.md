# 0062 · A plugin for Claude Code tells each session what CoDNA holds, and files a note of the session when it ends, with no token

**Status:** Accepted · 2026-11-30; built the same day. Tornike chose, on 2026-11-30, that the
person's own Claude writes the note, that the plugin holds no token, and that each instance serves
its own copy. Prompted by Ambient, whose plugin uploads each session's transcript with a token for
its server to summarise (in CoDNA's own knowledge base:
`wiki:research/ambient-tela-memstore-what-codna-can-learn`, idea 1). Corrected 2026-11-30, after
its first day in real sessions: the run that writes the note was held to its two tools only by
being told so, and a note was filed in another CoDNA connected to the same project. The limits
under "When a session ends" are now enforced. It keeps two older rules:
CoDNA gives people no fixed tokens ([0012](0012-mcp-oauth-resource-server.md)), and runs no model
for what a person's own AI tool can do ([0010](0010-mcp-first-no-llm-inside.md)).

## Context

Connected to CoDNA, Claude Code reads and writes what its person asks it to. Two things do not
happen by themselves:

- **Nothing reaches CoDNA unless the person asks.** A day's work in Claude Code (what was built,
  what was decided and why, what was left) stays in a transcript on one computer. The knowledge
  base learns of it only when someone remembers to say "write that down".
- **A session starts knowing nothing of CoDNA** beyond the rules it is sent on connect. Claude
  Code keeps the first 2048 characters of those, so the paragraph about the connection
  ([0061](0061-an-ai-tool-asks-for-a-brief-of-where-to-look.md)) is mostly lost.

Claude Code's plugins can run a command when a session starts and when it ends. But such a command
cannot use the sign-in Claude Code holds for a connection, and CoDNA has no token to give it
instead. Other products solve this with a personal token pasted into the plugin, and send the
transcript to their server, which runs a model over it.

## Decision

**CoDNA has a plugin for Claude Code, served by each instance with its own address filled in. It
brings the connection, tells each session that CoDNA is there and what its brief last said, and
when a session a person worked in ends, has that person's own Claude write a short note of it into
`raw`, private to them. It holds no token: everything goes through Claude Code's own connection,
signed in as the person.**

### What the plugin is

- **The connection:** CoDNA's MCP address, signed in to once with `/mcp`. Someone who had already
  added their CoDNA by hand keeps that connection, and the plugin works through it.
- **Three hooks:** one when a session starts, one that counts each prompt, one when a session
  ends. They print nothing but the start's few lines, and need only bash, sed, grep and the
  `claude` command.
- **A skill, `log-session`:** writes the note now, when the person asks.
- **Two options:** the instance's address, filled in, and whether to keep a note of each session,
  on unless turned off.

### When a session starts

The hook prints a few lines that state facts and give no orders: a CoDNA is connected at this
address, what it keeps, and that its `brief` tool says what is there. If the last session's end
left what `brief` said then, that follows, with its time, at most 3,000 characters. The hook asks
CoDNA nothing: it has no way to. Claude asks, with `brief`, when the work calls for it.

### When a session ends

- **Only a session a person worked in:** Claude Code marks a run nobody attends, and those are
  left alone, as are scheduled `claude -p` runs.
- **Only one worth a note:** more than one prompt, or five minutes long.
- **The hook returns at once** and the work happens in the background: a second Claude Code run
  that resumes a copy of the session. It may use two tools, CoDNA's `ingest_text` and `brief`,
  plus tool search to wait for the connection, and no others. Its hooks are off, and it saves no
  session of its own.
- **Those limits do not rest on the person's settings.** The run refuses every tool not named to
  it, even where the person lets Claude Code use tools unasked. And every other connection is
  closed to it by name, so its tools are not there at all: a project can have another company's
  CoDNA connected, and a note filed there is in the wrong company. The run uses a connection at
  exactly this CoDNA's address, or files nothing.
- **That run decides again whether a note is worth writing,** and if so files one: a summary, what
  was worked on, what was decided and why, what is left, and where (repository, branch, commits).
  No keys or passwords, no file contents, no command output, nothing personal.
- **The note is a page in `raw`,** owned by the person and private to them until they share it,
  like anything they ingest. What it concludes belongs in the wiki, by the usual route.
- **Then it reads `brief`,** which is kept on the computer for the start of the next session.
- **A small model writes it,** and the person's own model if the small one cannot take the
  session.
- **A session resumed and ended again** gets a second note, of what happened since the first.

### How it is installed

Each instance serves two public files: a marketplace of one plugin at `/plugin/marketplace.json`,
and the plugin as a zip at `/plugin/claude-code.zip`, with the instance's address and a name of its
own (`codna-acme`) written in. The Connect page shows the two commands that install it. Neither
file holds a secret. They are served only where the address is https, since Claude Code takes a
plugin's zip from nowhere else, and offered only where the identity provider registers clients
itself.

The zip carries no version: Claude Code then takes its hash for one, so a release that changes the
plugin reaches whoever has it, and one that does not changes nothing.

## Consequences

- **A note costs the person some of their Claude plan:** one more turn on the session, read by a
  small model. A long session costs more.
- **A session that never ends cleanly leaves no note:** a closed terminal, a computer that slept.
  Catching up on those at the next start is not built.
- **The start-of-session lines are as old as the last session's end.** They say so. `brief` is
  the current answer.
- **Whether a session is "attended" rests on a mark Claude Code sets and does not document.**
  Where the mark is missing, only the ways a person ends a session count.
- **The note is as good as the model that writes it,** and nobody reviews it before it lands. It
  lands in `raw`, private, where being wrong costs least.
- **The background run reads the person's CLAUDE.md** like any run of theirs. It is told that this
  run does only the note, and it has no tool to do anything else with.
- **One plugin per CoDNA.** Someone in two companies' CoDNAs installs two, each named for its
  instance. Installed the usual way, for the person, each then notes every session on the
  computer, whichever company's folder it was worked in: a plugin does not know whose a folder is.
  Installing a plugin for one folder (`claude plugin install --scope local …`, run there) keeps a
  company's notes to its own folders.
- **What `brief` said reaches every session's start,** and the page titles and questions in it are
  colleagues' words. The hook quotes it and says so; a model can still be swayed by what it reads,
  as it can when it calls `brief` itself. The address and the folder the hooks use come from the
  plugin and from Claude Code, never from a variable a project's settings could set, and the note
  goes only through a connection at exactly this CoDNA's address.
- **The plugin's log holds only its own lines.** What Claude Code prints during the background run
  is thrown away, because its warnings can quote the person's settings, a password in a permission
  rule included. A run that fails is recorded with what it answered and no more.
- **Claude Code only.** Codex and the others keep the plain connection. (A twin for Codex is a
  prototype since 2026-12-03:
  [0068](0068-codex-files-a-note-of-each-session-through-the-persons-own-hooks.md).)

## Alternatives rejected

- **A personal token for the hooks.** A hook could then fetch the brief itself and upload the
  session. It reverses 0012 for one client, adds a page to make and revoke tokens, and puts a
  long-lived secret on every laptop.
- **Send the transcript to CoDNA and summarise it there.** The transcript holds file contents and
  command output from the person's computer, and CoDNA would have to run a model on the instance's
  key for work the person's own Claude can do.
- **Only when asked.** Certain to work, and people forget: most sessions would leave nothing,
  which is the gap this closes. It stays as the `log-session` skill.
- **One plugin in the public repository, with the address typed in.** The repository is private
  for now, and an address typed by hand is where an install goes wrong.
- **Ask CoDNA at the start of every session through a second run.** It would cost a model call
  and several seconds before the person has typed anything.
