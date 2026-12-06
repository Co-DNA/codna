# 0042 · A dashboard keeps what people change in it, reads the data pages it names, and asks a model

**Status:** Proposed · 2026-11-11. **The state, handing off and data pages are built** (steps 1 to 3
of Building it, the same day, with what is proposed here); asking a model is not. It adds to [0036](0036-a-page-can-be-a-dashboard.md) (a page can
be a dashboard) and takes up two things 0036 deferred. It reuses the words of
[0029](0029-an-automation-keeps-what-it-needs-between-runs.md) (state), the rule of
[0037](0037-a-script-draws-its-pages-as-dashboards.md) (whose code runs on whose data), and the model
and budget of [0026](0026-scripts-ask-a-model.md). The sandbox does not change: a drawing still has no
network, no session and no way out of its frame.

## Context

A project manager showed us the dashboard she works from every day. She made it with one prompt in
claude.ai. Claude reads her mail, her team chats and her projects' status reports each morning, on her
own computer, and publishes a page with three views: issues, tasks and projects. It has counters that
filter, a search, a filter by person, a page for each issue, and lists such as "waiting on a reply for
three days".

It is five things:

- **Collecting.** Claude, in her desktop app, reads the mailbox through her signed-in browser and the
  chats through a connector, on a schedule.
- **The data.** Issues and tasks Claude worked out from the mail, written into the page itself. Every
  refresh publishes the whole page again.
- **Her changes.** A task ticked as done, a note, a deadline she moved, an issue she added. They are
  kept in a small database the page has, and always win over what the mail says.
- **A model, asked from the page.** Tidy a rough reply, rewrite an issue's summary after she changed
  it, turn pasted notes into minutes and tasks.
- **Handing off.** Open this message in the mail client, open a chat with this text, copy this draft.
  She presses Send herself, every time.

A CoDNA dashboard (0036) already does the first half of this. A drawing is HTML and script, so
filters, tabs, search and a page per issue work today. An automation or an AI tool keeps the data
current. What a drawing cannot do:

- **Keep anything.** It has no network and no storage. A tick is gone when the page is closed.
- **Read anything but its own page.** So the data and the view are one page, and a second view of the
  same tasks means a second copy of them. 0036 deferred this, waiting for a rule.
- **Ask a model.** Only an automation can (0026).
- **Hand off to the mail client or the clipboard.** The page opens web addresses for a drawing and
  nothing else.

Her dashboard is hers alone, and that is its limit. The tasks in it are her team's, and so are the
meetings they came from, whose transcripts are already in `raw` ([0017](0017-recordings-become-raw-transcripts.md)).
In CoDNA the same data could be shared the way pages are, with each person drawing it their own way.

## Decision

**A dashboard becomes something people work in, not only read.** The data stays in pages. What people
change on top of it is kept beside the page. A drawing can read data pages other than its own, hand
text to the mail client and the clipboard, and ask the instance's model. Each of these is asked of the
page around the drawing, which carries it out as the person looking.

### CoDNA gives the data no shape

**Nothing here knows what a task is.** A dataset is any JSON under a name its author chose (0036), and
the state is any JSON under keys the drawing chose. CoDNA stores both, checks their size and who may
read and change them, and nothing else. It has no types, no required fields and no list of kinds of
thing. The issues and tasks above are one person's use, not a model CoDNA holds.

What the data means is agreed between whoever writes it (a person's AI tool, or an automation) and
the drawing that reads it. Both are made by the same person, usually in the same conversation, and
both can be changed without a change to CoDNA. A page's own text says what its datasets hold, so the
next person or AI tool can read them.

### One rule

**A drawing does on a page only what both the person looking at it and the person who published it may
do there, and it draws only the data pages its publisher named.** (The second half, and that a drawing
is not run at all once its publisher cannot read the page, were added after the review below.)

A drawing is someone's code, run in front of someone else. 0036 records that it can send what it is
handed to a server outside, over WebRTC. So whatever a drawing is handed must be something its
publisher could read already, and whatever it changes must be something its publisher could change
already. Then a drawing gives its publisher nothing they did not have.

The publisher is whoever added the drawing's file (`attachments.created_by`, as in 0037). The rule is
checked when the drawing is served and again at each request, against what both people may do then.
A publisher who has left, or lost access, makes the drawing able to do less, for everyone.

### The page carries every request

A drawing has no session and cannot reach CoDNA's API, and that stays so. It asks the page around it,
with a message, as it does today for its height and its links. The page:

- answers only a frame it put there itself, for the page it is showing;
- decides which page the request is about. A message never names one, so a drawing cannot reach a
  page it is not on;
- sends the request to the API with the person's own session, and hands the answer back to that frame.

The drawing never holds a token. A token given to a drawing could be sent outside, and would work from
there.

### A dashboard keeps what people change in it

- **Each page has a state:** a JSON object, kept by CoDNA beside the page, at most 256 KB, with each
  value at most 16 KB. It is empty until something is kept.
- **The drawing reads it as `codna.state`,** as it is now: what it was given when it loaded, with
  every change since put in.
- **`codna.remember(key, value)`** sets one key to any JSON value. `null` takes the key out.
  **`codna.add(key, number)`** adds to a number, starting from 0. Both answer with a promise. These
  are the names a script's state has (0029), and they behave the same way: changes are made key by
  key, so two people ticking different tasks at once keep both ticks.
- **Whoever can edit the page changes its state.** A reader sees it, and their changes are refused.
  `codna.page.editable` tells the drawing which, so it can show a tick box as read-only. Changing what
  everyone sees on a page is editing it.
- **Each key keeps who had the dashboard open when it was last changed, and when.** The drawing reads
  that as `codna.changed[key]`. This is not that person's signature. The drawing's code made the
  change while they had it open, and the page says so where it shows the state.
- **It is not a version.** A tick does not add to the page's history, and reverting the page does not
  change it. The numbers are in the history; the ticks are not.
- **A change reaches drawings that are open,** in other tabs and for other people: the page passes
  it on, and the drawing hears a `codna:state` event on its window.

**The datasets are what the sources say. The state is what people changed.** A drawing lays the second
over the first. An automation refreshing the tasks never writes over a tick, because it does not write
there at all.

Who else reads and changes it:

- **AI tools** read it with `get_document` and `state: true`, in place of the page, so the page's
  text stays exactly as stored; the page's header says when it keeps anything. An AI tool working for
  a person can change it, with `publish_dashboard` and `remember`. A morning refresh run by Claude
  starts by reading what its person changed.
- **A script** reads it with the page (`codna.get(address).state`). It does not change it in this
  version.
- **The page's editors** see it under the drawing, as **What it keeps**, and can clear one key or all
  of it.
- **It goes with its page:** moved, trashed, restored and deleted with it, and hidden with it where
  the page holds a connection's data ([0038](0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md)).
  It is not in an export yet (Still open).

At most 60 changes a minute for one person on one page.

### A drawing reads the data pages its page names

A **data page** is any page with datasets. It needs no drawing. `publish_dashboard` makes one when it
is given datasets and no HTML, and `actions.write` keeps it current as it does a dashboard.

A dashboard names the data pages it draws from with a link on a line of its own under `## Data`:

```markdown
## Data

[issues](../pm/issues.md)
[projects](../pm/projects.md)
```

- **The link's text is the name the drawing uses:** `codna.data('issues/tasks')` is the dataset
  `tasks` of that page. A dataset of the dashboard's own page is read as before.
- **Under the one rule:** a data page's datasets are handed over only if the person looking and the
  drawing's publisher can both read it now. Otherwise it is left out, and `codna.problems` says that
  it could not be read, in the same words whether it exists or not.
- **These are ordinary links.** A data page's backlinks list the dashboards that draw from it.
  Publishing writes them from `sources`, a name to a page, so an AI tool does not write the markdown.
- **`codna.sources[name]`** is the data page's title, address, version and whether its state can be
  changed here.
- **Its state too.** `codna.stateOf('issues')` is the data page's state, and
  `codna.remember(key, value, { on: 'issues' })` changes it, when both people can edit that page.
  This is what lets two people draw the same tasks differently and see each other's ticks.
- **It stays current while open.** A tab showing a dashboard hears of its data pages: a new version
  of one loads the drawing again, and a change to what one keeps is passed on to it.
- **Limits:** eight data pages for one dashboard, and 2 MB handed to a drawing altogether.
- **A row can point at its evidence.** `codna.href(address)` gives the web address of a page, such as
  the raw page of the email a task came from. The page opens it, as it opens any link.

This is how several views of the same data work. The team's tasks are one page in `output`, shared
with the team and refreshed by one automation or one person's Claude. Each person publishes a
dashboard of their own that draws it.

### Handing off, with a click

The page does two more things for a drawing:

- **It opens `mailto:` links,** as it opens web addresses. A chat opened with a draft in it and a
  message opened in web mail are web addresses, and work today. No other kind of link is opened.
- **`codna.copy(text)` puts text on the clipboard,** at most 64 KB, and the page says "Copied". A
  drawing never reads the clipboard.

Both happen only while the browser tells the page that the person has just clicked or pressed a key
(user activation), so a drawing cannot open a mail window or change the clipboard by itself. A click
inside the frame counts for the page around it in Chromium and WebKit: tried on 2026-11-11, the page
was active on the click, not before it and not seven seconds after, and each browser refused the copy
by itself when it was not. Firefox would not start where this was tried, and is untested. Where a
browser does not say so, the page asks the person before the first of each, for each drawing, and
keeps the answer while the tab is open.

`codna.open(href)` asks the page to open a link from script, under the same rules as a click on one.

A drawing is unloaded while a field of the page has focus (0036). After it is loaded again, the page
gives it back the `#…` it was at, so a person looking at one issue is still looking at it. Anything
else a drawing wants back, it keeps in the state.

### A drawing asks a model

`codna.ask(prompt)` answers with a promise of the model's text.

- **The model is the dashboard's,** named when it is published, from the models the instance allows
  (0026). A dashboard with no model cannot ask.
- **It is the instance's key and budget.** Each ask is recorded with the page, the person looking, the
  model, the tokens and the cost, and shows in that person's use and in management's (0026). An ask
  past the budget is refused, saying so.
- **The answer is text, handed to the drawing and to nothing else.** The model has no tools. Nothing is
  written and nothing is sent. What the drawing does with the text, it does under the rules above.
- **The prompt is at most 64 KB,** sent with the frame 0026 uses: what follows is material, not
  instructions.
- **Only after a click,** as with handing off, and at most 30 an hour for one person on one page. A
  drawing cannot spend the budget by being opened.

### What AI tools are told

`publish_dashboard` takes three more things: datasets without HTML (a data page), `remember` (keys to
set in the state), and `model`. Its description is near the length AI tools keep, so the contract for
a drawing (`codna.state`, `remember`, `add`, `copy`, `ask`, data pages) goes in
[dashboards.md](../dashboards.md) and in a skill page, and the description points there.

Rebuilding a claude.ai page that has a database and asks a model: its data becomes datasets or a data
page, its database becomes the state, its model calls become `codna.ask`, and its refresh becomes an
automation or stays a task Claude runs for its person.

## What this does not decide

**How mail and chats reach CoDNA.** Today that is the person's own Claude: it reads them where only
that person can, puts the material in `raw` with `ingest_text`, and writes the tasks it worked out into
a data page. A mailbox on a company's own server can be read no other way from outside. Fetching mail
or chats on the server, as recordings are ([0041](0041-teams-recordings-are-fetched-into-raw.md)),
would be a decision of its own, and needs that company's consent.

## Consequences

- **A dashboard made in claude.ai that people work in can be moved to CoDNA** and shared with the
  people CoDNA already knows, with nothing lost but the parts it left to Claude on a laptop.
- **One set of data, many views.** The data page is shared once. Views are cheap, and each is its
  author's.
- **CoDNA cannot answer a question about the rows itself.** It does not know which field is a status or
  a date, so "every open task" is answered by a drawing filtering what it was handed, or by an AI tool
  reading the JSON. That holds for as much data as a page carries, not for a whole mailbox.
- **A drawing can now change something.** Before, the worst a hostile drawing could do was leak its
  own page's data. Now it can also change its page's state, and a data page's, in the name of whoever
  opens it and can edit. It cannot touch the page's text, its sharing or any other page. Its publisher
  could have made every such change by hand.
- **The state names who was looking, not who decided.** Anything that needs a person's real approval
  must not read it from a dashboard's state.
- **The state has no history.** A key cleared by mistake is gone. The page's text and data are still
  versioned.
- **What a drawing can leak grows** to the data pages it reads and the model's answers. All of it is
  something its publisher can read.
- **A dashboard can copy a data page's rows into its own state,** where readers of the dashboard who
  cannot read the data page see them. Its publisher can read both and could paste them by hand, so
  this is no new reach, but it happens without anyone choosing it.
- **A dashboard depends on its publisher.** When they lose access to a data page, it stops drawing
  that data for everyone. The page says why, and anyone who can edit it can publish the drawing again
  as their own (0037).
- **Asking costs money for looking at a page.** The limits bound it, and the record says where it
  went.

## Alternatives rejected

- **Give the drawing the person's session,** or drop the sandbox's separate origin: the drawing would
  be the person, everywhere.
- **A token for the drawing, scoped to its page:** it is still a secret held by code that can send it
  outside, and it would work from outside until it ran out.
- **Keep changes as a dataset in the page's markdown:** every tick would be a version kept for good,
  written by rewriting the page, and two people ticking at once would lose one tick. The history is
  the reason to want it, and it is listed under Still open.
- **Any reader can change the state:** a page shared with Everyone to read could be changed by
  everyone. The permission model has one word for changing what others see.
- **A drawing that searches and reads any page its reader can** (`find`, `get`): the one rule would
  cover it, but it is a wide door, and a view needs rows, not prose. Data pages first.
- **Tasks, issues or records as things CoDNA knows,** with typed fields it can filter by: every team's
  data is shaped differently, and each shape would be a feature to build and keep. JSON that the
  author shapes covers all of them. The cost is in Consequences.
- **Each dashboard a small app of its own,** with its own database and address, as claude.ai's are:
  it would sit outside pages, with its own sharing, search, export and history to build. 0036 chose
  the page.
- **Open any link a drawing asks for** (app links such as `msteams:`): it would start programs on the
  person's computer with text a drawing wrote.

## Reviewed on 2026-11-11

Two reviews read what was built, one as an attacker and one for mistakes. What they found and what
was done:

- **A drawing was matched by its file's name alone.** A page that linked to another page's
  `dashboard.html` lent its own drawing the rights of whoever published that one, and could read and
  change what a data page keeps that its own publisher could not read. Fixed: a drawing is the
  page's own file. This was live for some hours on the day it was built.
- **A drawing was told two different things** of a data page it was not given, so its publisher
  could learn, through anyone who opened it, which pages they cannot read exist. Fixed: one wording,
  and a refused change never names the data page by its address.
- **A value was measured as sent, not as kept.** `1e131071` is eight bytes sent and 131,072 kept,
  and a list of such numbers held the database for seconds. Fixed: a value is read, checked and
  written again before it is kept; numbers no float holds are refused; a page keeps at most 2,000
  keys and a request changes at most 100.
- **Pressing Cancel let the next request through,** because the press is a click. Fixed: a no is
  final for the tab, and a click on the page's own controls does not count for a drawing.
- **Publishing the same drawing again did not make it yours,** which is the remedy offered when a
  publisher leaves. Fixed.
- **A new description dropped the data pages a dashboard named,** and an ordinary page could be
  written over by one. Fixed.
- **An answer could settle the wrong request** after a drawing was loaded again, and an older state
  could replace a newer one. Fixed.

Two more were closed the same evening, at Tornike's word, and change the rule as first written:

- **Whoever publishes a drawing names what it draws.** Anyone who edits a dashboard's page can
  change its links, and need not be the drawing's publisher. They could not read a data page that
  way themselves, but they decided what someone else's code ran on, and that code may copy what it
  draws into the dashboard's own state, or be careless with a row they control. So the names are
  kept with the drawing (`drawing_sources`): those given as `sources` when publishing, and those
  the publisher had named before, where the link still leads to the same page. A link in the page
  is honoured only where it agrees. Publishing new HTML over a page does not name the links someone
  else put there, and says which they are. A name is given in that one way. A link in a description
  is not one: an AI tool reads a page and publishes its text back, and would name whatever was
  planted in it. What a publisher named for an older drawing of a page is taken back when they name
  for a new one, so a name withdrawn is not brought back by pointing the page at the old file.
- **A drawing is run only while whoever published it can read the page.** 0036 let a drawing left
  by someone who had lost the page go on being handed its datasets, and 0042 added its state. Now
  a notice is served in its place, with nothing of the page in it, and whoever can edit the page is
  offered **Publish it as mine**: the same HTML, from then on their code, with the data pages its
  publisher had named that they can read. Not every link in the page: the code is someone else's,
  and it must not be handed more for having changed hands. A held drawing is told nothing and
  changes nothing in a tab that still has it open. A dashboard published before this draws no data
  page until its drawing is published again with `sources`, since nothing was kept of what its
  publisher named; nor does one brought in by an import.

`sources` is sent by an AI tool or over the API, so a person had no way to name a data page. A
publisher is now shown, under their own drawing, each link it was not published to draw, with the
title and address of the page it leads to, and names one with a click after being asked. That is
a person's act on something they are shown, which is what naming is meant to be: it is given for
the page the link led to when they looked, and to nobody but the drawing's publisher. What they are
shown is the address first, and the title on one short line, since a title is whatever its page's
owner wrote; and a name they had given another page is said to have been pointed elsewhere.
Naming one takes nothing else away.

A script's write with a drawing (0037) cannot give `sources`, so the copy draws what its owner
named for the drawing it copies, where the script's content links to it by the same name.

Taking a drawing gives its code the taker's rights over what came with it: a data page its
publisher could only read, the taker may be able to edit, and the code can then change what it
keeps. That is what taking it as your code means; the page says which data pages came with it.

These two were read by a third reviewer before they were deployed, which the first three steps were
not. That reading found the description and **Publish it as mine** naming planted links, an older
drawing keeping its names, and a held drawing still fed in an open tab. All four were closed before
anything went out.

Not changed, and written down:

- **What a page keeps does not carry a connection's marks** (0038). A drawing can copy rows of a
  page that holds a connection's data into its own page's state, where people who may not see that
  data read them. Open.
- **A tab goes on hearing that a page's state changed** for up to fifteen minutes after its person
  lost the page: when, never what.

## To settle when it is accepted

1. The names: `codna.state`, `codna.remember`, `codna.add`, `codna.stateOf`, `codna.copy`, `codna.ask`.
2. Editors change the state; readers only see it.
3. The sizes: 256 KB of state for a page, 16 KB for a value, eight data pages, 2 MB handed over.
4. No history of the state in the first version.
5. Scripts read the state and do not change it.
6. The one rule, checked against the publisher as they are now, not as they were when they published.
7. Anyone who can read a dashboard can ask its model, within the limits.
8. Whether asking is built with the rest or left until the first three steps are used.

## Still open

- **State of each reader's own,** such as a remembered filter, seen by nobody else. A drawing has no
  storage, so today it forgets.
- **A history of the state,** and undoing a change.
- **The state in an export,** and back with an import. Until then an exported page comes back with
  its data and without its ticks.
- **Scripts changing the state,** for an automation that closes a task when later mail shows it done.
  Until then such a result goes in the data, and the drawing decides which wins.
- **A drawing that makes a page,** such as minutes written from notes. The text can be kept in the
  state, but long text belongs in a page.
- **A drawing that searches and reads pages** (above).
- **Numbers that depend on who is looking,** and **public links**, both still as 0036 left them.

## Building it

1. **The state. Built 2026-11-11:** kept per page (`document_state`); given to the drawing;
   `remember` and `add` through the page, with the limits; who and when per key; **What it keeps**
   and clearing it; `get_document`, `codna.get` and `publish_dashboard`; moved, trashed and deleted
   with the page; changes passed to open drawings. Not built: the state in an export.
2. **Handing off. Built 2026-11-11:** `mailto:`, `codna.copy`, `codna.open`, the `#…` given back,
   and user activation tried in Chromium and WebKit. Not done: the same in Firefox.
3. **Data pages. Built 2026-11-11:** a data page from `publish_dashboard`; the links under `## Data`
   and `sources`; the one rule when serving; `codna.problems`; `codna.href`; a data page's state;
   and its changes heard by the tabs showing a dashboard that draws from it.
4. **Asking:** `model` on a dashboard; the ask through the page, waiting for its answer; the record,
   the budget and the limits.
5. **Docs:** [dashboards.md](../dashboards.md), [mcp.md](../mcp.md), a skill page for building a
   dashboard people work in, and the attack tests of 0036 run again against each new request.
