# 0038 · A connection's data is seen only by whom its owner shares it with, in any page it reaches

**Status:** Accepted · 2026-11-06. It amends [0025](0025-people-own-connections.md), whose
connections were shared for use only, and the rule for reading a page
([permissions.md](../permissions.md#who-sees-what)): sharing a page no longer always lets someone
read it.

## Context

A dashboard ([0036](0036-a-page-can-be-a-dashboard.md)) can now show what an automation read from
a database, an API or another app, through its owner's connection. Whoever can read the page sees
the numbers.

0025 made a connection its owner's: they share it with the people who should use it. But the data
that comes through it went wherever the automation wrote it, and from there to whoever the page
was shared with. Levan shares the campaign database with Dana so her report can read it. Dana's
dashboard is then shared with the whole company, and Levan never agreed to that. The connection's
owner decided who could query the data, and nobody decided who could see it.

0025 accepted this ("it stays out of pages unless the script writes it into one"), on the grounds
that an owner could already copy out what they read. A dashboard that refreshes itself every day
puts that copy back each morning, under nobody's eye.

## Decision

**A page that holds data an automation got through a connection is read only by those who may see
that connection's data**, besides being shared with them. That holds for the page's owner too, and
for every way a page is read: opening it, its history and files, search, folder lists, backlinks,
suggestions, exports, an AI tool, another automation.

### Who may see a connection's data

- its owner;
- whoever it is shared with, a person or a group, Everyone included;
- for the instance's connections, made by management for everyone, every person. An agent is not,
  as it is in no group: it may be shared a person's connection to see, but not the instance's.

A connection is shared for one of two things:

- **to see its data**: they read the pages holding it, and nothing more. This is new.
- **to use it**: their scripts may name it as well. Every share made before was this.

An executive can read the dashboard on a database without their own scripts being able to query
it. The web form offers *see* first. The API, the MCP tool and every share made before mean *use*,
so nothing that worked stops.

### Which pages hold a connection's data

When an automation writes a page, CoDNA marks it with every connection whose data the run may have
had:

- the sources it read before running ([0025](0025-people-own-connections.md)), each read it tried;
- the incoming connection whose request started it ([0027](0027-other-apps-start-automations.md));
- the connection a call's answer came from, for the step that answer runs
  ([0030](0030-a-calls-answer-runs-the-next-step.md));
- the marks of the pages it was handed: its subject, those it read with `codna.get` and
  `codna.find` with their content, and those an ask gives the model;
- the marks its automation carries in its state.

A script can keep what it read in its state ([0029](0029-an-automation-keeps-what-it-needs-between-runs.md)) and write it days
later in a run that read nothing. So a run that had data marks its automation too, and every page
the automation writes after carries those marks. Clearing all of its state clears them.

A model's answer ([0026](0026-scripts-ask-a-model.md)) is written after the run. The ask keeps the
run's marks and passes them to the page.

Only content counts: writing a page, its text or its title, and a dashboard's data. Tagging a page,
sharing it or moving it carries no data and marks nothing, so an automation started by another app
can still tag wiki pages without hiding them.

A mark stays as long as the page. Its earlier versions still hold the data, and so does its search
entry. Pages written before this shipped are marked the next time an automation writes them.

### Removed connections

A removed connection's shares go with it, so nobody but its owner may see its data any more. A page
holding it is then its owner's alone, and the instance's stays everyone's. Removing a connection
says first how many pages hold its data.

### Saying so

- **The share preview** names the connections whose data the page holds that the recipient may not
  see. In the web dialog: *Erin will not see this page until dana@acme.ge/campaign-db is shared with
  them to see its data.* Sharing is still allowed: the share takes effect as soon as the data is
  shared too.
- **Who can see this** lists the connections whose data the page holds, with their owners, who alone
  can widen it.
- **The inbox** tells someone given a connection to see that the pages holding its data now open
  for them. Someone it is taken back from is told that they are hidden.
- Open pages hear when a connection is shared or taken back, as they hear a page's share.

A page hidden this way is not found, as any page someone may not read
([permissions.md](../permissions.md#a-denied-read-looks-like-a-missing-document)): not listed, not searched, not
linked to. One thing still names it. Someone it is shared with is told so in their inbox, by its
title, and finds it is not there until the data is shared with them too. The sharer was warned
first.

### In code

- `domain.DocumentFacts.Sources`, with `Source.Sees`, is the rule for the policy. Read, write, move,
  share and restore are refused with `connection_data`. A delete is not: it shows no data.
- `codna_hidden_documents(actor, groups)` is the same rule in SQL: the pages someone may not read
  for their data. Every query that lists what someone may read asks it once, not once a page.
- `document_sources` holds a page's marks, and `automation_sources` an automation's.
  `connection_access.permission` is `see` or `use`.
- Search confirms each page of hits with the policy, as it already did when an index lagged behind
  a share. The index itself does not change.

## Consequences

- **The owner of the data decides who sees it.** Sharing a dashboard is no longer enough. Whoever
  shares it needs its connection's owner to share that too, and the preview says so.
- **A page can be hidden from its own owner,** when the connection is unshared from them.
- **A daily report written from what another app sends** is hidden from the colleagues it is
  shared with from its next run, until the incoming connection is shared with them to see.
- **Marks spread conservatively.** A run that read a connection for one page marks every page it
  writes, and its automation, until its state is cleared. A page wrongly marked is hidden from too
  many people, never shown to too many.
- **Search counts can include pages a person will not see,** as they could while an index caught
  up with a revoked share. The hits themselves never do.

What this does not cover:

- **What a person copies by hand.** Anyone who can read a page can still pass it on, as with any
  page.
- **What an automation sends out:** posts, emails, notifications, calls and suggested edits. Those
  go where its owner chose, as 0025 accepted. A suggested edit lands in a page only when an editor
  accepts it.

## Alternatives rejected

- **Hide only the drawing.** A dashboard's numbers are in its page, under `## Data`. They are also
  in its history, its search entry and what an AI tool reads. Hiding the chart would hide nothing.
- **Check when a page is shared, not when it is read.** It would refuse to share a page with
  someone who may not see its data. But a group's members change, a connection's shares change
  later, and a page shared with Everyone before it was marked would keep showing the data. Only a
  check on each read follows the connection's owner as they change their mind.
- **Use only.** Seeing a dashboard would let a person query the database behind it with its owner's
  credentials.
- **Mark only with what a run read itself.** A script that remembers yesterday's numbers would write
  them, unmarked, the day after.
- **Copy the shares into the page.** A page's readers would be grants intersected with a
  connection's users. Groups make that impossible to write down, and it would go stale as either
  side changed.
