# 0037 · A script draws the pages it writes as dashboards, with a drawing its owner published

**Status:** Accepted · 2026-11-06. It adds `drawing` to `actions.write`
([0026](0026-scripts-ask-a-model.md), [0036](0036-a-page-can-be-a-dashboard.md)). It also lets a
dashboard's description say where its drawing goes.

## Context

[0036](0036-a-page-can-be-a-dashboard.md) made a page a dashboard and let an automation keep one
dashboard's numbers current. A script cannot make a dashboard. The drawing is HTML, and only
publishing adds one, which a person's AI tool does. So:

- **A report written every day is a page each day, plus one dashboard showing the latest day.** A
  customer's daily campaign report is written this way. Yesterday's numbers are in yesterday's page
  as tables, but nothing draws them.
- **A dashboard for each campaign has to be published by hand, one at a time.** A campaign that
  first appears this morning has none until someone publishes it.

The script already has the numbers. What it lacks is a drawing it may use. The drawing is the part
of a dashboard that needs a person's judgment, and it is the same for every page of a kind.

## Decision

**A write may name a page whose drawing it copies.** The page it writes becomes a dashboard of its
own:

```js
actions.write({
  into: 'output:campaigns/daily/' + day, title: 'Campaigns, ' + day,
  content: intro + '\n\n![Campaigns](dashboard.html)\n\n' + tables,
  data: { summary, sends },
  drawing: 'output:campaigns/dashboard',
})
```

The page is written as `publish_dashboard` writes one with a description: the content, the drawing,
then `## Data` and the datasets.

### Only a drawing its owner published

A drawing is code that is handed the data of the page it is on. 0036 records that it can tell
someone outside what it was handed, over WebRTC. 0036 accepts that because a drawing only ever runs
on the page it was published on, and whoever published it could edit that page, so could read its
data already.

A copy would break that bound. The page a script writes may hold data that the drawing's author
cannot read. So **a script copies only a drawing its owner published themselves**
(`attachments.created_by`). Their own code then runs on their own pages' data.

- The page named by `drawing` must be one the owner can read now.
- The drawing copied is the one that page shows now, not an older file of it.
- The copy is added as the owner, so a page written this way can be copied from in turn.
- To use a colleague's drawing, read it with `get_file` and publish it as your own. Choosing to run
  someone else's code is then a person's act, not a script's.

### Copied, not shared

The drawing becomes the written page's own file, under [0015](0015-page-files.md)'s rules: it never
changes, and it is kept as long as the page is.

- When the source page gets a new drawing, a page written after that gets it as a new file
  (`dashboard-2.html`). The page's earlier versions still point at the old file.
- A daily page keeps drawing what it drew.

The cost is storage: one copy of the bytes for each page that has it. A 20 KB drawing on a daily
report is about 7 MB a year.

### Where it is drawn

An image of an `.html` file on a line of its own in `content`, such as
`![Campaigns](dashboard.html)`, is pointed at the copy. That is how a report puts its dashboard
after its first paragraph and before its tables. Without one, the drawing goes after the content.

`publish_dashboard`'s description now follows the same rule. Before, a description that already had
such an image got a second drawing line after it.

### The rest is as publishing

- `content` is needed, because a dashboard's page says what it shows. It replaces the page's text.
- `data` is optional. A dataset given replaces the block of that name, `null` takes one out, and one
  not given stays as the page has it.
- A page that holds all of this already gets no version. The run and a dry run say so.
- The rules for every write still hold:
  - only in `output`
  - a page the owner can edit
  - at most 256 KB
  - "Written by the automation “…”" in the history
  - the automation recorded on the version, so the dashboard says what refreshes it

## Consequences

- A daily report can be a dashboard every day. A page per campaign can be drawn the same way, and a
  new campaign gets its drawing on its first run.
- To change how every page of a kind is drawn, publish the source page once. Each page gets the new
  drawing the next time it is written; pages not written again keep the drawing they had.
- Each page that copies a drawing stores its own copy.
- A run whose actions are undone leaves the copy's bytes in storage, with no file row. They are
  small, and nothing reads them.

## Alternatives rejected

- **Scripts write HTML.** That is code no person looked at, built from data read from elsewhere: a
  source that answered with HTML would have it run in front of the people reading the page.
- **A page shows another page's drawing, by reference.** Nothing would be copied, and there would
  be one place to change. But 0036 serves only a page's own drawing, so that a drawing whose author
  has lost access is not run on later numbers. And old pages would change whenever the source did.
- **Any drawing the owner can read.** That would run someone else's code on data they may not be
  able to see.
