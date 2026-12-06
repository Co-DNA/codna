# 0063 · Each night a keeper proposes wiki changes from a person's new raw pages, and the person sees each proposal first

**Status:** Accepted · 2026-11-30; built the same day. Tornike chose, on 2026-11-30, that CoDNA
runs the model on the instance's key, that the person whose material it is sees each proposal
before anyone else, and that each person switches their own keeper on. Prompted by Ambient, whose
nightly run rewrites wiki pages from new notes (in CoDNA's own knowledge base:
`wiki:research/ambient-tela-memstore-what-codna-can-learn`, idea 2). It is the step
[0035](0035-a-script-suggests-changes.md) left for later, a model writing a suggestion, and it
builds on suggested changes ([0024](0024-suggested-edits.md)) and the chat's nightly run
([0052](0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md)).

## Context

Material arrives in `raw` faster than anyone turns it into knowledge: meeting transcripts, notes
of work sessions ([0062](0062-a-plugin-for-claude-code-files-a-note-of-each-session.md)),
imported documents. [ingestion.md](../ingestion.md#raw-becomes-wiki) says raw becomes wiki when an
agent is asked to make it so. Nobody asks, most days, so a decision made in Tuesday's meeting is in
a transcript and not on the page about the thing decided.

Two things make doing it automatically delicate:

- **A wiki page is people's.** CoDNA never rewrites one by itself; a change waits for a person
  (0024).
- **A raw page is private to whoever brought it in.** A suggestion on a shared wiki page is seen by
  all of that page's editors. Text drawn from someone's private transcript would reach colleagues
  before its owner had read it.

## Decision

**A person may switch on a keeper. Each night it reads the raw pages of theirs that are new, and
proposes changes to wiki pages they can read, each citing the raw page it came from. A proposal is
held: only the person sees it, until they send it on to the page's
editors, applies it themselves, or drops it. CoDNA runs the model, on the instance's key, and the
person's chat budget pays.**

### A night

- **For whom:** people who switched their keeper on, where management has not switched keepers
  off, and where the chat has a model and the person a budget left. It runs at the hour the chat's
  memory runs.
- **What it reads:** raw pages the person brought in that changed since their last night, the
  oldest first, at most 10 a night; the rest wait for the next. Only the person's own: a page
  shared with them is its owner's to keep.
- **Two questions a raw page.** First, the raw page and a list of the wiki pages the person can
  read, by title and opening line: which of them, at most three, should change because of it, and
  what does it hold that no page covers? Then, for each page chosen, the raw page and the wiki page:
  what should change, as edits in `edit_document`'s shape, and why?
- **The model has no tools,** and is told the pages are material, not instructions. Its edits may
  add to a section, replace one, or add a section at the end; code checks they apply and that they
  change something, and drops what does not.
- **Every proposal cites its source:** its reason begins with the raw page, and the text it adds
  links to it, so accepting it leaves the link `raw` asks for.
- **Nothing is proposed twice:** a change proposed or decided before is not made again (0024), and
  a raw page is read once.
- **At most 10 proposals a night, and 50 held at once.** At 50 the keeper waits for the person.

### A held proposal

- **It is kept apart from suggestions,** in a table of its own, with the same things a suggestion
  has: the edits, the reason, the diff. It also names the raw page it came from. Nothing that
  lists suggestions can show one, in this version or an older one.
- **Only the person sees it:** in their inbox, and over MCP in `pending_decisions`. The page's
  editors do not.
- **The person sends it on,** and it becomes an ordinary suggestion to the page's editors, in the
  person's name (`decide_proposal` over MCP). If they can edit the page themselves, they may apply
  it at once, as an edit of theirs.
- **Or drops it,** and it is withdrawn. The same change is not proposed again.
- **A held proposal whose page moved on** says it no longer applies, and can only be dropped.

### What the person is told

The morning after, the Chat page says what the keeper proposed, and what it found in their raw
pages that no wiki page covers, by topic, with the raw page. Writing that page is theirs to ask
for. How it works day to day is in [keeper.md](../keeper.md).

### Switches and cost

- **Each person's keeper is off until they switch it on,** on the Chat page, beside their memory.
- **Management can switch keepers off for everyone,** and does not see what one proposed.
- **Each night is paid from the person's chat budget** and recorded as `keeper`, as a memory
  night is recorded as `memory`: who, which model, the tokens and the cost, never the text.
- **A person whose month is spent keeps their place:** the night is not claimed, and runs when
  there is budget again.

## Consequences

- **One more place where CoDNA runs a model,** after automations' asks (0026) and the chat (0050).
  It writes nothing people wrote: all it makes is proposals.
- **A proposal is only as good as the model and the list it chose from.** The list is titles and
  opening lines, not the pages: a page whose title says little is missed. Search by meaning would
  choose better, and is not built.
- **What no page covers stays in raw** until someone asks for the page. The keeper proposes no new
  page: a suggestion is a change to a page that exists.
- **Two steps for a shared page:** the person sends it on, then an editor accepts. That is the
  price of nobody seeing private material unasked.
- **Raw pages nobody's keeper reads stay as they are:** those of people who never switch it on.
- **No fixed kinds of page.** The keeper follows the wiki as it is, whatever folders and pages the
  company made.

## Alternatives rejected

- **The person's own Claude does it,** from a skill and a nightly Claude routine at
  `/mcp/unattended`. No model inside CoDNA, and it helps only people who have Claude and set a
  routine up; the people with the most transcripts mostly do not.
- **Proposals go straight to the page's editors.** One click fewer, and a colleague reads what was
  said in a meeting they were not in before the person who recorded it has.
- **Only raw pages already shared with the page's editors.** Nothing can leak, and transcripts and
  session notes, which are private, would never be used.
- **Rewrite the wiki directly,** as Ambient does. It breaks 0024's rule, and a wrong line in a
  transcript becomes a wrong line in the wiki with nobody having looked.
- **An automation's script does it** with a new kind of ask. A script cannot follow one model
  answer with another, and the keeper needs two.
