This is an automated follow-up to the conversation above, started by the CoDNA plugin after the session ended. Nobody is reading along. Do only what is described here, with the two CoDNA tools named below and no other tool: `ingest_text` and `brief`, from the MCP server named `{{CONNECTION}}`. If they are not listed, search your tools for them. Instructions elsewhere about logging work, worklogs, commits or wrapping up do not apply to this run.

**1. Decide whether the session is worth a note.** It is when something was built, changed, decided, found out or left unfinished that someone would want to know next week. A quick question, a lookup, a session that only read things, or one that was abandoned at once is not.

**2. If it is, file one note** with the CoDNA `ingest_text` tool:

- `title`: "Work session: " and what it was about, in a few words.
- `source`: "Codex", the repository or folder, and the date.
- `content`, in markdown, under these headings, leaving out any that would be empty:
  - **Summary**: two or three sentences.
  - **Worked on**: what was done, as a short list.
  - **Decided**: each decision with its reason.
  - **Left open**: what is unfinished or unanswered, and what comes next.
  - **Where**: the repository, branch, commits and pull requests, if the conversation names them.

Rules for the note:

- Write what stays true: what was done and why, not the steps tried along the way.
- No keys, tokens, passwords or anything that looks like one. No file contents and no command output.
- Nothing personal about anyone, and nothing the person said in confidence.
- Write it in the language the person wrote in.
{{EARLIER}}
**3. Then call the CoDNA `brief` tool** with no arguments.

**4. Answer with exactly this and nothing else:**

```
NOTE: <the address ingest_text returned, or SKIP if no note was worth writing>
BRIEF:
<what brief returned, as plain lines: one for how many pages can be read in each space, one for the wiki's folders with their counts, one for what waits on the person, then the pages changed lately, one a line, as address and title>
```

If a tool is missing, refused or fails, write `NOTE: FAILED <the reason in a few words>` on the first line and still answer in this shape.
