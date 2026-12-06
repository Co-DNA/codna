# 0061 · An AI tool is told what is particular to its connection, and asks for a brief of where to look

**Status:** Accepted · 2026-11-30, when Tornike asked for it to be built; built the same day.
Prompted by reading two products that do the same job: Ambient, which builds part of its connect
instructions per person and has a `brief` tool, and MemStore, whose `checkin` an AI tool calls at
the start of a session (in CoDNA's own knowledge base:
`wiki:research/ambient-tela-memstore-what-codna-can-learn`, idea 6). It keeps the read audit's
rule ([0033](0033-reads-and-edits-name-the-ai-tool.md)): a page is read with `get_document`, and
nothing else opens one.

## Context

An AI tool that connects to CoDNA is told the same thing whoever it acts for: the three spaces, the
rules, and the skills it can read. It is told nothing of what is here. So it does not know that
the wiki has a `sales` folder with forty pages, and it searches only when the person's words make
it think of searching. And it learns what waits on its person only if it calls `pending_decisions`,
which nothing prompts it to do.

Finding the pages on a subject also takes several calls: a search, another in `raw`, `backlinks`
on the best hit. A tool that stops after the first has half the picture.

## Decision

**A tool `brief` says where to look, in one call. And the instructions a caller is given on
connect end with what is particular to its connection: who it acts for, what it can read, and how
much waits on them.**

### `brief`

- **With no subject, where things stand for the caller:**
  - who the session acts for;
  - how many pages they can read in `wiki`, `raw` and `output`;
  - the wiki's top folders with their page counts, the fullest first, fifteen at most, and how
    many were left off;
  - how much waits on them, by kind: links to fix, proposed links, suggested changes, questions,
    comments that mention them. `pending_decisions` lists them; a brief only counts, up to fifty of
    a kind;
  - the eight wiki pages changed most lately, with their checks.
- **With `about`, a subject in a few words:**
  - the five best wiki pages on it, each with the matching line and its check;
  - the three best in `raw` and the three best in `output`;
  - up to five pages that link to the best wiki page.
- **It shows no page's text beyond the matching line,** which `search` shows already. So it opens
  no page and counts no read: the tool reads what it needs with `get_document`.
- **When nothing is about the subject it says so,** tells the tool not to guess, and points at
  `report_gap` ([0058](0058-an-ai-tool-says-what-it-could-not-find.md)).
- **It is read only,** and an agent account and a run nobody watches
  ([0060](0060-a-run-nobody-watches-changes-nothing-people-wrote.md)) may call it. Each sees what
  it could see anyway.

### What a caller is told on connect

After the skills and the agents it may ask, one paragraph, made when the client connects:

> This connection, as of when you connected: you act for Dana (dana@acme.test). Readable here: 64
> pages in the wiki, 12 in raw and 9 in output. The wiki's folders: decisions (41), sales (12),
> skills (7). Waiting on them: 2 questions, 1 suggested change. brief says this again as it stands
> now, or what is here on a subject; when nothing here answers, say so rather than guess.

- **An agent account** is told it is an agent and what was shared with it. Nothing waits on an
  agent: it has no inbox.
- **It comes last.** Claude Code keeps the first 2048 characters of a server's instructions, and
  the rules and the skills' names fill them. So Claude Code usually loses this paragraph, and loses
  nothing else by it. What other clients keep was not measured. `brief` gives the same to any
  client.
- **The rules name `brief` once,** where they say to search the wiki first, so a client that
  loses the paragraph still learns of it.
- **What cannot be made is left out,** and the client connects without it.

## Consequences

- **Folder names reach the model before the person asks anything.** They are folders the person
  can read, in a conversation that is theirs. A folder that holds nothing they may see does not
  exist for them, as in the tree.
- **A connect costs a few more queries:** three tree listings and the counts of what waits. They
  run only on a real `initialize`, as the skills list does.
- **The paragraph goes stale** in a long conversation: it says "as of when you connected", and
  `brief` is the current answer.
- **A brief on a subject is a search by words,** three times. It finds what `search` finds, and
  no more, until search goes by meaning.
- **The connect instructions keep their length:** the test that holds the skills' names inside
  2048 characters passes with two characters to spare.

## Alternatives rejected

- **Put the paragraph before the skills,** where Claude Code would keep it. There is no room: the
  rules and twelve skill names end at character 2026 of the 2028 the test allows. Making room means dropping rules every
  client needs for a paragraph one tool can ask for.
- **Return the best page's text in a brief.** One call would then answer many questions, but a
  page would be read without `get_document`, and the read audit would have to count a brief as a
  read of whatever it happened to rank first.
- **Fixed kinds of page** (people, projects, decisions) with a brief per kind, as Ambient has. CoDNA
  models nobody's work: a subject is whatever the person names.
- **Tell each caller which folders they read most.** It needs the read audit's counts per person
  and folder at every connect, and says less than the folder list does.
