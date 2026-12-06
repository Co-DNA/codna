# CoDNA for Codex

The Codex twin of the [plugin for Claude Code](../claudecode/README.md): hooks that connect a Codex session to your CoDNA and do two things the connection alone does not.

- **At the start of a session** Codex is told that your CoDNA is connected, and what its `brief` said when your last session ended: what you can read there, what waits on you, what changed.
- **When a session ends** your own Codex writes a short note of it into CoDNA's `raw` space: what was worked on, what was decided and why, what is left. The note is private to you until you share it.

It holds no token. CoDNA gives people none, so everything goes through Codex's own connection, signed in as you.

**This is a prototype** ([ADR 0068](../../../docs/adr/0068-codex-files-a-note-of-each-session-through-the-persons-own-hooks.md)). No CoDNA serves it and the web app's Connect page does not offer it: it is set up from a copy of this repository, as below and in [Connect your AI agent](../../../docs/connect.md#notes-of-your-codex-sessions). It was tried on one computer, with Codex CLI 0.173.0.

## How it differs from the Claude Code plugin

- **The hooks are your own, not a plugin's.** Codex 0.173 does not run the hooks a plugin brings, so the three hooks go into your own `~/.codex/hooks.json`, and you trust each of them once in Codex.
- **A session is noted in the CoDNA of its folder.** One set of hooks serves every CoDNA you work with. A file says which folders belong to which, and a folder can be switched off.
- **The note run starts from nothing of yours.** It ignores your Codex settings altogether, and is given one connection: the CoDNA the session belongs to.

## Set it up

1. **Connect Codex to your CoDNA and sign in**, under any name. The scripts find the connection by its address.

   ```sh
   codex mcp add acme-codna --url https://acme.codna.me/mcp
   codex mcp login acme-codna
   ```

2. **Build the hooks for your CoDNA**, into a folder that will stay where it is. The hooks run the scripts from there.

   ```sh
   internal/plugin/codex/build.sh https://acme.codna.me codna-acme ~/codna-codex
   ```

3. **Add the three hooks to your own.** `~/codna-codex/hooks.json` holds them, with the scripts' paths written in. If you have no `~/.codex/hooks.json`, copy the file there. If you have one, add each of the three entries to the list of its event (`SessionStart`, `UserPromptSubmit`, `SessionEnd`), beside what is already there.

4. **Trust them.** In Codex, type `/hooks` and trust the three entries that point into `~/codna-codex`. Until you do, Codex lists them and runs none.

5. **Optionally, add the skill.** `codex plugin marketplace add ~/codna-codex` installs the plugin made beside the hooks, which brings the `log-session` skill: it writes the note now, when you ask. The plugin also brings a connection named `codna`, which a connection of that name you added yourself hides.

Building again into the same folder replaces the scripts and keeps the hooks working. A hook whose command changed has to be trusted again.

## More than one CoDNA

The file `folders`, in the data folder (`~/.config/codna-plugin-codex/`), says which CoDNA a session belongs to by the folder it runs in. One line each: an instance's address, or the word `off`, then the folder.

```
https://acme.codna.me /Users/me/work/acme
off /Users/me/private
```

- Everything under a folder goes with it, and the longest folder that fits wins.
- A folder of `/` is every folder. To note only the folders you list, begin with `off /`.
- A folder the file does not cover goes to the CoDNA the hooks were built for.
- There are no patterns: each folder is written out.
- Each CoDNA named here needs its own connection in Codex, signed in (step 1).

Each CoDNA keeps its own data on your computer: the brief it last gave, and which sessions it has noted. A session is shown the brief of its own CoDNA and no other's.

A folder that is off is told nothing at the start, its prompts are not counted, and nothing is written when it ends.

## What happens when a session ends

- Only sessions you typed in are noted, and only when they had more than one prompt or lasted five minutes. A `codex exec` run is left alone.
- The hook returns at once and starts a second Codex run in the background. It works on a copy of the session, saves no session of its own, and leaves yours as it was.
- That run has two tools, CoDNA's `ingest_text` and `brief`, and nothing else: no shell, no web, no file changes, no helpers, no ChatGPT apps, none of your other connections, plugins or hooks.
- It is your Codex, on your ChatGPT plan, with the model you were using: it costs about what one more question at the end of the session would.
- The transcript never leaves your computer. CoDNA receives the note and nothing else.
- When the session held nothing worth a note, none is written.
- A session resumed and ended again is noted again, as what happened since the first note.
- A session that never ends cleanly leaves no note: a closed terminal, a computer that slept.

## Turning it off, and seeing what it did

- **For a folder:** an `off` line in `folders`.
- **For everything:** an empty file named `off` in the data folder. The start-of-session lines stay.
- **For one session:** its id on a line of its own in the file `hold` in the data folder.
- **To remove it:** take the three entries out of `~/.codex/hooks.json`.
- The hooks print nothing but the start's few lines. What they did is in `capture.log` in the data folder, each line with the CoDNA it is about. A session that could not be noted says why there: no connection to that address, not signed in, or the reason the run gave. A session left alone for being too short is named there too.

The scripts need only bash, sed, grep, awk and the `codex` command.

## What has been tried, and what has not

Tried, by real runs on Codex CLI 0.172.0 and 0.173.0, with the hooks passed to each run or read from `~/.codex/hooks.json`:

- The three hooks fire, and the start's lines reach the model.
- A one-prompt session and a `codex exec` run are left alone; a prompt count carries across a resumed session.
- The note run filed a real note and read `brief`, the next session was shown that brief, and an unchanged session was not noted twice.
- The note run's limits hold: web search, the shell, a file write, a helper agent and image generation each failed when the model was made to try them.
- Folders map to the right CoDNA, and a folder that is off is told nothing and counted nowhere.

Not tried:

- A session in the ChatGPT desktop app.
- A whole session in the Codex window with the hooks trusted, as a person would work.
- A second note for a session that went on.
- A smaller model for the note.
- The `log-session` skill, installed from the marketplace.

## For whoever changes it

Each of these cost a real Codex run to find.

- **Codex does not run a plugin's hooks** (CLI 0.173.0, and the desktop app's 0.173.0-alpha.4.1), though OpenAI's documentation describes them. `codex features list` shows `plugin_hooks` as removed. `hooks/hooks.json` and the line for it in `plugin.json` are kept for the day it does.
- **A plugin's `mcp.json` must not carry `extensions`:** Codex then refuses the connection ("unknown field `extensions`").
- **Every session ends for the reason `other`.** A run nobody typed in is told apart by the first line of the session's own file, which says `"source":"exec"`.
- **The hook at the end is not told the model.** The hook at each prompt is, and saves it.
- **The end hook has three seconds,** whatever its timeout says, so the work is started with `nohup` and outlives it.
- **In the note run,** `--sandbox` goes before `fork`, and stdin has to be closed or `codex exec` waits on it.
- **Do not switch off `code_mode_host`** in the note run: finding a tool that is loaded late needs it.
- **What a model says its tools are is not evidence.** Make it call them.
- **Which hooks Codex has found, and whether each is trusted,** can be asked without running a model: `codex app-server` answers `hooks/list` over stdio.
