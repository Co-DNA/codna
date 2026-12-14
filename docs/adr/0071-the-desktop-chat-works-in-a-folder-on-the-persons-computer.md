# 0071 · The desktop app's chat works in a folder on the person's computer

**Status:** Proposed · 2026-12-14. Amends [0050](0050-a-person-can-talk-to-codna-in-a-chat.md) and
[0070](0070-chat-answers-run-on-the-server-and-a-person-keeps-several-sessions.md). Built: the server's
side and the desktop app's.

## Context

People use CoDNA Desktop beside Claude, Codex and other assistants that work in a folder: they
read a project's files, change them and run its commands. They want the CoDNA chat to do the
same, so one conversation can use what the company knows (CoDNA's pages) and what is on their
computer (a repository, a folder of drafts) together.

The chat runs on the server (0070). The server cannot reach the person's computer, and must not
be able to: the folder is theirs, the server is the company's.

## Decision

1. **A message sent from a folder says so.** The desktop app lets the person pick a folder for a
   conversation (Work in a folder…, over the message box). Each message sent from it carries,
   in its context, `local`: the folder's name and where it is, the folder's own instructions file
   (the first of `CODNA.md`, `CLAUDE.md`, `AGENTS.md`, `.claude/CLAUDE.md`, at most 16,000
   characters) and its files near the top (two levels, at most 200 lines, as `.gitignore` leaves
   them). The model is told of the folder in its frame, the instructions file as the person's
   instructions and the files as material.
2. **Local tools, run by the app.** While the person's latest message came from a folder, the
   model has seven more tools: `local_list`, `local_read`, `local_find`, `local_search` (which only
   read), `local_write`, `local_edit` and `local_run` (which change files or run a command in the
   person's shell). The server does not run them. A call is handed to the app (`local` event, with
   what it was given), the turn is kept with its calls as a decision's is, and the answer ends with
   `device`; the conversation is `waiting`, and asks nothing of the person. The app runs the calls
   in the folder and sends what they answered to `POST /api/chat/conversations/{id}/local`, which
   streams the answer going on, as a decision does. A message sent from the web has no folder, and
   no local tools.
3. **A change in the folder waits for the person first,** as a change to a page does: the sentence
   ("Edit src/main.go", "Run “go test ./...”"), with the diff, the new file or the command. Do it
   hands the call to the app. The desktop app can be told to say yes to edits and new files in the
   folder by itself (Edits: without asking); a command always asks.
4. **The app keeps the person's folder theirs.** Every path is relative to the folder: `..`, an
   absolute path or a link that leads out is refused. `.git` and what `.gitignore` names are left
   out of lists and searches. A command runs in the folder, in the person's login shell, stopped
   after its timeout (120 seconds, at most 600). An answer is cut at 38,000 characters, a
   command's keeping its end. Which folder each conversation works in is kept by the app, not
   the server, which knows only the name and path the person's messages carried.
5. **More calls.** A message in a conversation with a folder may call up to 100 tools, not 25:
   reading code takes more calls than reading pages. Sub-sessions never have the local tools.
6. **Written again before the app answered,** a call handed to it is answered "not run", as a
   change the person did not decide on is.

## Consequences

- The chat can work on a repository or any folder with CoDNA's pages beside it, as other
  assistants do, without CoDNA's server ever reaching the person's computer.
- Every round trip to the app ends one answer and starts another. No extra call to the model is
  made (the results go into the next turn as any tool's do), but each step is a little slower than
  a tool the server runs.
- A conversation that waits on the app waits until the app is open again with the folder; Activity
  and the web show its call as waiting for the desktop app. The web app cannot run it.
- What the files say goes to the model's provider, as pages do. The person chose the folder.

## Alternatives rejected

- **Run the chat on the desktop.** The model's keys and the budget are the server's (0050); a
  second chat loop in the app would split the chat in two.
- **Hold the answer open while the app runs the call.** Simpler for one process, but the app's
  answer may reach another server, and an app closed mid-call would leave an answer holding a
  slot. The waiting turn already survives both.
- **Upload the folder.** A repository is too big, changes as the person works, and is not the
  company's to keep.
