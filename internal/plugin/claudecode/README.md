# CoDNA for Claude Code

A plugin that connects Claude Code to your CoDNA and does two things the connection alone does not:

- **At the start of a session** Claude is told that your CoDNA is connected, and what its `brief` said when your last session ended: what you can read there, what waits on you, what changed.
- **When a session ends** your own Claude writes a short note of it into CoDNA's `raw` space: what was worked on, what was decided and why, what is left. The note is private to you until you share it.

It holds no token. CoDNA gives people none, so everything the plugin sends goes through Claude Code's own connection, signed in as you.

## Install

Your CoDNA's **Connect an AI agent** page shows these two commands with your address in them:

```sh
claude plugin marketplace add https://acme.codna.me/plugin/marketplace.json
claude plugin install codna-acme@codna-acme
```

Then, in Claude Code, run `/mcp`, choose the CoDNA connection, and sign in when your browser opens.

If you had already added your CoDNA with `claude mcp add`, that connection keeps being used, and the plugin works through it.

Installed like this, the plugin notes every session on your computer, in whichever folder you worked. If you work for more than one company on it, install the plugin in that company's folders only: run the second command there with `--scope local`.

## What happens when a session ends

- Only sessions you typed in are noted, and only when they had more than one prompt or lasted five minutes. Scheduled `claude -p` runs are left alone.
- The plugin starts a second Claude run in the background. It resumes a copy of the session, with no tools but CoDNA's `ingest_text` and `brief`, writes the note, and saves nothing else. A small model is tried first.
- That run reaches this CoDNA and nothing else. It refuses any other tool, whatever your settings allow, and your other connections are closed to it, another CoDNA's included.
- That run is your Claude, on your plan: it costs about what one more question at the end of the session would.
- The transcript never leaves your computer. CoDNA receives the note and nothing else.
- When the session held nothing worth a note, none is written.
- A session resumed and ended again gets a second note, of what happened since the first.

`/codna:log-session` (the name follows your plugin's) writes the note now, without waiting for the end.

## Turning it off, and seeing what it did

- Set **Keep a note of each session** to `off` under `/plugin` → the plugin → configure. The start-of-session context stays.
- The plugin is made for one CoDNA: its address is written in when that CoDNA serves it.
- To keep one session from being noted, add its id on a line of its own to the file `hold` in the plugin's data folder.
- The plugin prints nothing. What it did is in `capture.log` in its data folder, `~/.claude/plugins/data/<plugin>/`. The log holds only the plugin's own lines: what Claude Code prints during the background run is not kept.

The scripts need only bash, sed, grep and the `claude` command.
