# 0068 · Codex files a note of each session through the person's own hooks, and a session is noted in the CoDNA of its folder

**Status:** Prototype · 2026-12-03, tried on one computer with Codex CLI 0.173.0. Not served by an
instance and not on the Connect page: how it reaches a person's computer is open. Tornike chose,
on 2026-12-02, that Codex comes first of the tools after Claude Code, and on 2026-12-03 that a
session goes to a CoDNA by its folder. Extends
[0062](0062-a-plugin-for-claude-code-files-a-note-of-each-session.md), which was for Claude Code
only, and keeps its rules: no token ([0012](0012-mcp-oauth-resource-server.md)), and no model run
by CoDNA for what a person's own AI tool can do ([0010](0010-mcp-first-no-llm-inside.md)).

## Context

The plugin for Claude Code (0062) tells each session what CoDNA holds and files a note of the
session when it ends. People who work in Codex get the plain connection and neither of those.

Codex has what the plugin needs: a command can run when a session starts, at each prompt and when
a session ends, and a second run can work on a copy of a session. Three things are not as in
Claude Code:

- **Codex does not run a plugin's hooks.** OpenAI's documentation describes them, and the builds
  tried here (CLI 0.173.0, the desktop app's 0.173.0-alpha.4.1) do not load them. Hooks in a
  person's own `~/.codex/hooks.json` do run, once the person has trusted each in Codex.
- **A session's end says less.** Every session ends for the same reason, the hook at the end is
  not told the model, and it has three seconds whatever it asks for.
- **Codex installs a plugin from a folder or a Git repository,** not from a zip at an https
  address, which is how each instance serves the Claude Code plugin.

Working in Codex also raised what 0062 answered with "one plugin per CoDNA": a person who works
for two companies on one computer has two CoDNAs, and a session must be noted in the right one
and be told about that one alone.

## Decision

**Codex gets what Claude Code got, by three hooks in the person's own Codex settings. A session
belongs to the CoDNA of the folder it runs in: it is told about that one, and its note is written
there by the person's own Codex, signed in as them, in a run that can reach that CoDNA and
nothing else. It holds no token.**

### The hooks

The same three as in 0062: one at the start of a session, one that counts each prompt, one at the
end. They are entries in the person's own `~/.codex/hooks.json`, which run scripts kept in a
folder on their computer, and the person trusts each of them once in Codex. They print nothing
but the start's few lines, and need only bash, sed, grep, awk and the `codex` command.

The connection is the one the person added to Codex, under any name: the scripts find it by the
instance's address.

### Which CoDNA a session belongs to

- **By the folder it runs in.** A file on the person's computer lists folders, each with an
  instance's address or the word `off`. Everything under a folder goes with it, and the longest
  folder that fits wins.
- **A folder the file does not cover** goes to the instance the hooks were made for. A first line
  that switches every folder off turns that around: then only the folders listed are noted.
- **A folder that is off** is told nothing at the start, its prompts are not counted, and nothing
  is written when it ends.
- **Each instance keeps its own data on the computer:** the brief it last gave, and the sessions
  it has noted. A session is shown its own instance's brief and no other's.
- **One set of hooks serves every instance.** Each instance needs its own connection in Codex,
  signed in.

### When a session ends

As in 0062, with what Codex needs done differently:

- **Only a session a person typed in.** Codex gives one reason for every ending, so the session's
  own file is asked: its first line says where the session was started from, and a headless run
  says so.
- **Only one worth a note:** more than one prompt, or five minutes long.
- **The hook returns at once,** and the work goes on in the background: a second Codex run on a
  copy of the session, which saves no session of its own and leaves the person's as it was.
- **That run starts from none of the person's settings.** It is given one connection, to the
  session's CoDNA, under the name the sign-in is kept by, with two tools offered and allowed:
  `ingest_text` and `brief`. The shell, the web, file changes, helper agents, image generation,
  ChatGPT apps, plugins and hooks are all off.
- **The person's own model writes the note:** the one the session was using, which the hook at
  each prompt records.
- **The note, the brief kept for the next start, and a second note for a session that goes on**
  are as in 0062.

### How it is installed, for now

From a copy of the repository: a script makes the scripts and the three hook entries for one
instance, the person adds the entries to their own hooks file, and trusts them in Codex. A Codex
plugin made beside them carries the `log-session` skill and the connection. The steps are in
[Connect your AI agent](../connect.md#notes-of-your-codex-sessions).

## Consequences

- **Setting it up is several steps by hand,** against two commands for Claude Code: add and sign
  in to the connection, make the hooks, add them to a file, trust them. Nobody outside the
  repository can do it yet.
- **The hooks point at a folder on the computer.** Moving or deleting it stops them without a
  word, and a new version reaches nobody by itself.
- **A hook nobody trusted does nothing and says nothing.** Codex lists it and does not run it.
- **A folder mapped to an instance Codex is not signed in to leaves no note.** The log says so;
  the person is not told.
- **The folders file has no patterns.** A new folder for a company's work needs its own line,
  where only listed folders are noted.
- **A note costs the person some of their ChatGPT plan,** on the model they were using. A smaller
  model can be named, and was not tried.
- **Telling a headless run apart rests on a line of Codex's session file** that Codex does not
  document.
- **The note run's limits rest on Codex's switches,** which a later Codex may rename. They were
  checked by making the model try each thing, and should be checked again when Codex changes.
- **What 0062 says of the note itself holds here:** nobody reviews it before it lands, and it
  lands in `raw`, private.

## Alternatives rejected

- **Wait until Codex runs a plugin's hooks.** Then two commands would install it, as in Claude
  Code. Nobody has said when, and the hooks work today from the person's own file. The plugin's
  hooks file is kept for that day.
- **One set of hooks per CoDNA,** as 0062 has one plugin per CoDNA. Every session would then be
  noted in every CoDNA installed, whichever company the work was for. Claude Code avoids that by
  installing a plugin for one folder, which Codex's own hooks file cannot do.
- **Let the session say which CoDNA it belongs to.** The model would be choosing where a
  company's work is written, and could choose wrong. The folder is a fact.
- **Give the note run the person's settings, with the other connections switched off one by
  one.** Codex refuses to switch off a connection a plugin brought, and a connection added later
  would be open to the run until someone listed it.
- **A personal token for the hooks, or sending the transcript to CoDNA.** Rejected in 0062, for
  the same reasons.

## What is open

- **How it reaches a person's computer.** An installer that adds the three entries, a Git
  repository Codex can add as a marketplace, or the instance serving the scripts as it serves the
  Claude Code plugin.
- **The ChatGPT desktop app,** which includes Codex and was not tried.
- **Whether the Claude Code plugin should learn the folders file,** so that both tools place a
  session the same way.
