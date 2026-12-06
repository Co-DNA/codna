---
name: log-session
description: Use when the person asks to save, log or note this work session in CoDNA now ("note this session", "log what we did"), without waiting for the session to end. It files a short note of the session in CoDNA's raw space, private to them.
---

# Note this session in CoDNA

File one note of this session with the CoDNA `ingest_text` tool, then tell the person its address.

Where more than one CoDNA is connected, the note goes to the one this session was told about when it started, which is the one its folder belongs to. If the session was told of none, ask the person which.

- `title`: "Work session: " and what it was about, in a few words.
- `source`: "Codex", the repository or folder, and the date.
- `content`, in markdown, under these headings, leaving out any that would be empty:
  - **Summary**: two or three sentences.
  - **Worked on**: what was done, as a short list.
  - **Decided**: each decision with its reason.
  - **Left open**: what is unfinished or unanswered, and what comes next.
  - **Where**: the repository, branch, commits and pull requests, if known.

Rules for the note:

- Write what stays true: what was done and why, not the steps tried along the way.
- No keys, tokens, passwords or anything that looks like one. No file contents and no command output.
- Nothing personal about anyone, and nothing the person said in confidence.
- Write it in the language the person wrote in.

The note lands in raw, private to the person until they share it. What it concludes belongs in the wiki: offer to add it to the page on the subject, linking to the note, if there is one.
