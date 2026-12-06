# 0057 · An AI tool says whether a page it used helped, and the page's readers see it counted by tool

**Status:** Accepted · 2026-11-29, when Tornike asked for it to be built; built the same day.
Prompted by Mintlify, whose docs ask every visiting AI tool to post a verdict on each page it used
(in CoDNA's own knowledge base: `wiki:research/mintlify-what-codna-can-learn`, idea 2). It sits
beside the read audit ([0033](0033-reads-and-edits-name-the-ai-tool.md)) and keeps its rules on
who is named, and leaves a page that is wrong to its check
([0056](0056-a-page-can-be-marked-checked-until-a-date.md)).

## Context

CoDNA knows which pages AI tools read (0033), and since 0056 a page can be marked outdated. Between
those it knows nothing about how a page served the tools that used it:

- **A read is not a verdict.** A page read thirty times a week may answer every question, or send
  every tool looking elsewhere. Its owner can't tell which.
- **An outdated mark is for a page that is wrong.** It names who made it, tells the owner at once,
  and changes how every reader sees the page. Most pages that fall short are not wrong: they are
  incomplete, unclear, or missing the one fact a tool came for. Marking those outdated would be
  loud and untrue.
- **A comment is a person speaking.** A tool could comment, but a comment is named, sits on the page
  for everyone, and asks for an answer. A tool's "this didn't cover X" is none of those.

What is missing is a quiet signal: did the page help, and if not, what was missing, gathered across
everyone's tools so that a page that keeps falling short shows it.

One thing makes it different from a comment: an AI tool sends it **without its person asking**, as
it reads without asking. So it follows the read audit's rules on who is named, not a comment's.

## Decision

**After using a wiki or output page, a person's AI tool or an agent account may say whether it
helped, and when it fell short, what was missing. CoDNA keeps one verdict per person, tool, page
and day, for 90 days. Everyone who can read the page sees the verdicts counted by tool, and the
notes, with no names; the instance's names setting (0033) names them as it names readers. Nobody
is told: a page that is wrong is marked outdated instead.**

### A verdict

- **`helped`:** the page answered what the tool used it for.
- **`fell_short`:** it did not, or only in part. A **note** is needed, at most 1 KB: what was
  missing, unclear or hard to use, and what the tool was trying to find out, without personal data.
- **Wrong is not a verdict.** A page that says something untrue is marked outdated with
  `check_document` (0056), which names who marked it and tells its owner.
- **One verdict a person, tool, page and day.** A later one that day replaces it, so a tool that
  reads a page five times in a conversation counts once. It records the page's version.
- **Wiki and output pages.** Raw is evidence: what was said, whether it helps or not.
- **Only over MCP.** It comes from a person's AI tool (`via mcp:<tool>`) or an agent account. A
  person in the web pages comments instead; a script has no tool to speak for.

### Who sees what

As for reads (0033):

1. **Everyone who can read a page sees its verdicts by tool, with no names:** "Claude: helped 8
   times, fell short twice, for 4 people", and each note, with its day, tool and version.
2. **Each person sees their own tools' verdicts.**
3. **With `reads.names` on, the notes and counts also say who each tool spoke for.** It is the same
   setting, so an instance names readers and feedback alike or neither.
4. **Agent accounts are named,** since an agent is not a person.

### Where it shows

- **In `get_document`'s header,** a `feedback:` line when there is any in the last 30 days:
  `feedback: 30 days: helped 8, fell short 2; read the notes with feedback: true`. `get_document`
  with `feedback: true` lists the notes in place of the page.
- **The Activity panel's Reads tab** gains "What AI tools said": the month's verdicts by tool, then
  the notes, newest first.
- **Automations hear of each verdict** with a new trigger, `document.feedback`, and
  `event.feedback`: `{ verdict, note, tool, version }`, with `agent` for an agent account, and no
  person. A team that wants to hear of a page that keeps falling short builds it there.
- **Nothing else.** No inbox notice, no line on the page, no change to search.

### For AI tools

- **A new tool, `page_feedback`:** `{ document, verdict: 'helped' | 'fell_short', note? }`. Its
  description says when: once a page has answered, or failed to answer, what the person asked; once
  a page in a conversation; and that a page that is wrong goes to `check_document` instead.
- **The line in the connect instructions** about wrong pages becomes one about both, in the same
  room: "After using a page: page_feedback; if it is wrong, check_document."

### What is stored

```sql
CREATE TABLE document_feedback (
  document_id uuid    NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
  user_id     uuid    NOT NULL REFERENCES users (id) ON DELETE CASCADE,  -- a person, or an agent account
  via         text    NOT NULL,      -- mcp:<tool>, as reads keep it; 'agent' for an agent account
  day         date    NOT NULL,
  verdict     text    NOT NULL CHECK (verdict IN ('helped', 'fell_short')),
  note        text,                  -- fell_short only, and needed
  version     integer NOT NULL,
  at          timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (document_id, user_id, via, day)
);
```

Pruned with reads, at 90 days.

## Consequences

- **A tool may never send any.** Whether it does is up to the tool and its model; the instructions
  and the tool's description ask, and nothing makes it. Counts are a sample, not a census.
- **A note can say more than it should.** The description says no personal data, and readers see no
  names, but a note is text a model wrote about what its person asked. That is why it is kept 90
  days and named only where the instance names readers.
- **An extra tool call after an answer.** It costs the person's tool a little time each time it
  sends one.
- **The connect instructions keep their length:** the line changes; nothing is added.

## Alternatives rejected

- **A verdict for wrong, marking the page outdated.** Two ways to mark a page would make tools pick
  wrongly, and a silent verdict would turn into a named, loud mark. Wrong stays with `check_document`.
- **Comments.** Named, kept on the page, and asking for an answer: too much for "this didn't cover X".
- **Telling the owner of each verdict.** Most are "helped", and a tool can send many. A page that
  keeps falling short is for an automation to notice, or the owner to see in Reads.
- **Thumbs for people in the web pages.** People already comment, suggest edits and mark pages
  outdated. This is for what tools learn while using pages, which nobody else sees.
- **Naming who each tool spoke for.** The same reasons as reads (0033): it is what a person asked,
  told to a colleague without asking them. The instance may turn names on, for both.
- **Feedback from the public site's visitors.** codna.me's pages are not in an instance; asking
  visiting tools for feedback there is a change to the site, apart from this.

## Settled when it was built

1. **Two verdicts,** helped and fell short, with a note for the second; wrong is a check's.
2. **No names but where the instance names readers,** and agent accounts named.
3. **Nobody is told;** `document.feedback` is for automations that want to.
4. **Wiki and output pages, over MCP, kept 90 days.**
