# 0056 · A person can mark a wiki page checked until a date, and CoDNA says when the check runs out or the page is found wrong

**Status:** Accepted · 2026-11-29, when Tornike asked for it to be built as proposed; the three
questions it left were settled as proposed. Built the same day; how it was built differs from the
proposal in the places marked *Built:* below, and [checks.md](../checks.md) is how it works now.
Proposed 2026-11-28. Prompted by a look at Mintlify's knowledge bases,
which mark a page verified for a period and tell its owner when that ends (in CoDNA's own knowledge
base: `wiki:research/mintlify-what-codna-can-learn`). It keeps to the call of 2026-11-11 to keep
CoDNA general, as [0045](0045-a-question-is-answered-once-and-the-answer-goes-back.md) does: CoDNA
records only what it must guarantee (who said a page was current, on which version, until when),
never what a page is about. It adds a key CoDNA owns to the frontmatter an export writes
([0049](0049-frontmatter-is-written-at-the-top-of-a-page.md)).

## Context

AI tools read a wiki more than people do, and they read every page as equally true. A runbook
checked last week and one nobody has opened since March look the same to Claude: same kind of
address, same markdown, no sign of which one a person still stands behind. A person reading the
wiki notices dates and names; an AI tool quotes the stale page with full confidence.

What CoDNA has comes close, and none of it says "this is still true":

- **`updated_at`** says when the text last changed. A correct page nobody needed to touch looks
  stale, and a typo fix makes a wrong page look fresh. [automations.md](../automations.md)'s own
  example flags runbooks "not reviewed in six months" with `updatedBefore: '-180d'`: an edit stands
  in for a review.
- **`status`** (draft, active, archived) says whether a page is in use, not whether it is right.
- **Frontmatter** could carry `verified: 2026-11-28` today. But anyone who can edit the page can
  write it, nothing records who did, nothing happens when the date passes, and neither search nor
  scripts see frontmatter: the search collection and `scriptDoc` leave it out.
- **Comments** ([0048](0048-a-page-can-be-commented-on.md)) and **suggested edits**
  ([0024](0024-suggested-edits.md)) let a reader say a page is wrong, beside the text, to whoever
  opens the page. A reader who gets the page through search or `get_document` sees neither in the
  text, and nothing about the page's standing changes.
- **Questions** ([0045](0045-a-question-is-answered-once-and-the-answer-goes-back.md)) can ask an
  owner "is this page still true?". The answer goes back to whoever asked, and stays there. The next
  reader of the page never sees it.

Two things only CoDNA can promise, because only CoDNA knows who is signed in and what time it is:

- **who** said the page was current, and on which version of it;
- **that the check runs out** when they said it would, and someone hears about it.

So a small record is justified here, as it was for questions. It covers those two promises and
nothing else.

## Decision

**A person who can edit a wiki page can mark it checked, until a date. Anyone who can read it, and
their AI tools, can mark it outdated, with a reason. CoDNA keeps who did each and on which version,
shows the page's check wherever the page is read, and tells the page's owner and whoever last
checked it when the check runs out or the page is marked outdated.**

### A page's check

A wiki page is in one of four states:

| State | Meaning |
|---|---|
| **Checked** | A person said it is current, and the date they gave has not passed. |
| **Expired** | It was checked, and the date has passed. |
| **Outdated** | Someone said it is wrong or out of date, and why, and nobody has checked it since. |
| **Unchecked** | Nobody has checked it, or the check was taken off. |

- **Checking takes a date:** 30, 90 or 180 days from now, a date up to two years ahead, or no end.
  90 days is offered first. No end is for a page that records something fixed, such as a decision,
  which stays true as a record of what was decided.
- *Built, then fixed on 2026-11-30:* **a date is a day where the person checking is.** At first a
  date ran to the end of that day in UTC, and the page, which shows dates where its reader is, said
  the next day east of UTC: a check until 31 May made in Tbilisi read "until 1 June". Now the web
  sends the checker's time zone (`time_zone`, as a planned meeting does), the check runs to the end
  of that day there, and the zone is kept with it (`until_zone`), so the page, `get_document` and
  the export all say the day they gave, wherever they are read. A check made through the API or MCP
  without one, and every check from before, keeps UTC's day, and is said as that day too.
- **A check names the version it was made on.** Editing the page does not take the check off: a
  fixed typo should not cost a review. The page and its readers are told when it has changed since
  (`checked at version 12, now 14`), and the person who checked it can open the difference.
- **Marking a page outdated needs a reason:** markdown, at most 2 KB, saying what is wrong and where.
  The page stays outdated until someone checks it again or takes the mark off.
- *Built:* **taking a mark off takes the page's latest mark off.** On an outdated page that is the
  outdated mark, and the page goes back to how it was before it, checked if it was; on a checked
  or expired page it is the check. So a mistaken outdated mark costs no one their check.
- **Only wiki pages.** Raw is evidence of what was said, true or not, and is never edited. Output is
  made for a task, and ages with it.

### Who may do what

| | Check | Mark outdated | Take a mark off |
|---|---|---|---|
| A person who can edit the page | yes | yes | anyone's |
| A person who can read it | no | yes | their own |
| A person's AI tool, over MCP | as that person | as that person | as that person |
| An agent account ([0021](0021-agents-are-members.md)) | no | yes | its own |
| A script, as its automation | no | yes | its own |

- **Only people check.** A check means a person looked. An AI tool acting for a person checks as
  that person, and the record says which tool, as every edit does
  ([0033](0033-reads-and-edits-name-the-ai-tool.md)): a reader sees "checked by Nino, through
  Claude". Agent accounts and scripts never check, since nobody looked.
- **Anyone who can read the page can mark it outdated.** A false alarm costs the owner a look. A page
  that is silently wrong costs everyone who trusts it. The reason, and who gave it, are shown, and
  an editor can take the mark off.

### When a check runs out

- **The maintenance loop finds checks that ran out,** on its hourly run, and handles each once
  (`expired_notified_at`).
- **The page's owner and whoever last checked it are told** in their inbox (`notifications`, type
  `check.expired`), with a link to the page and "Check again for 90 days". A page marked outdated
  tells the same people at once (`check.outdated`), with the reason. Nobody is told of their own
  marks. *Built:* the notice links to the page, whose check line offers **Check again** to its
  editors; the inbox has no button of its own.
- **Automations hear of it.** A new trigger, `document.checked`, fires whenever a page's check changes
  state, the hourly run included, with `event.check` (below). That is how a team gets the notice into
  Slack or Teams, or asks a group instead of the owner, as question notices are sent (0045).
- **Nothing else happens to the page.** It is not hidden, archived or moved. An expired page may
  still be right.

### Where the check shows

- **On the page,** a line under the title: "Checked by Nino on 28 November, until 26 February",
  "Expired on 26 February; checked by Nino", or "Marked outdated by Levan on 3 December: the deploy
  now goes through hosting/deploy.sh". "Changed since it was checked" is added when the version moved
  on. An unchecked page shows nothing, so a team that never checks sees no change.
- **In `get_document`'s header,** a `check:` line after `frontmatter:`:

  ```
  check: checked by nino@example.com via mcp:claude-ai, 2026-11-28, until 2027-02-26, at version 12 (now 14)
  ```

  or `check: outdated by levan@example.com, 2026-12-03: the deploy now goes through hosting/deploy.sh`.
  An unchecked page has no line.
- **In search, list and backlink results,** over MCP, the API and the web pages: `check` on each hit
  (`checked`, `expired`, `outdated`, or nothing), and a `check` filter on `search` and
  `list_documents`. Search ranking does not change. *Built:* the field is added to the live search
  collection when the server starts, with no rebuild, so pages indexed before carry no state until
  they are next indexed. `search` therefore filters on checked, expired and outdated, which only
  pages with marks have, and `list_documents`, which asks Postgres, on all four.
- **In scripts,** `codna.get` and `codna.find` give `check` on each page, and
  `codna.find({ check: 'expired' })` finds them, within the owner's permissions as every read is.
- **In an export,** a `checked:` key in each file's frontmatter, with who, when, until and the version.
  It joins the keys CoDNA owns (0049): written on export, dropped when a page is saved, and not read
  on import, because a check is a person's word in this instance. *Built:* only a `checked:` that is
  a map with a `state`, as an export writes it, is dropped; an author's own `checked: true` is kept,
  so no page written before loses a key.
- **In the page's history,** each check and mark, beside the versions. *Built:* in a list of their
  own, **Marks**, opened from the check line, newest first, rather than mixed into the versions.

### For AI tools

- **A new tool, `check_document`:** `{ document, state: 'checked' | 'outdated' | 'unchecked', until?,
  reason? }`. It is a write tool, not read-only, so a client that asks before writing asks here too.
- **The instructions sent when a client connects gain a line:** prefer checked pages; say so when an
  answer rests on a page that is expired or outdated; mark a page outdated, with the reason, on
  finding it wrong. Those instructions are near the 2048 characters Claude Code keeps
  ([0022](0022-skills-are-wiki-pages.md)), so the line must make room for itself. *Built:* the line
  is "Found a page wrong? Mark it outdated (check_document), saying why.", room made by tightening
  four others; reading the `check:` line is left to the line itself and to the skill
  [keep pages checked](../skills/keep-pages-checked.md).
- *Built:* a script marks a page with `actions.markOutdated(reason, { document })`, the subject when
  no document is given, as the other actions take it; at most twenty a run.
- **A check stays a person's word.** CoDNA compares the page with nothing, and no AI tool is told to
  check pages on its own.

### What is stored

```sql
CREATE TABLE document_checks (
  id                  uuid PRIMARY KEY,
  seq                 bigint NOT NULL GENERATED ALWAYS AS IDENTITY,
  document_id         uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
  state               text NOT NULL CHECK (state IN ('checked', 'unchecked', 'outdated', 'cleared')),
  by_user_id          uuid REFERENCES users (id) ON DELETE SET NULL,        -- a person, an agent account, or a script's owner
  by_automation_id    uuid REFERENCES automations (id) ON DELETE SET NULL,  -- the script's automation
  via                 text,          -- web, api, mcp:<tool>, automation:<name> (0033)
  version             int  NOT NULL, -- the page's version when the mark was made
  until               timestamptz,   -- checked only; NULL is no end
  reason              text,          -- outdated only, and needed
  created_at          timestamptz NOT NULL DEFAULT now(),
  expired_notified_at timestamptz,   -- checked only; set by the hourly run
  until_zone          text           -- built later: the checker's IANA zone, which the day is in; NULL is UTC
);
```

*Built:* four marks, not three: `cleared` takes an outdated mark off. Marks are ordered by `seq`,
not by time. A page's base is its latest `checked` or `unchecked` mark; its latest `outdated` mark
after the base is a flag on top of it, unless a `cleared` mark came after. `codna_check_state(doc,
at)` says where a page stands in SQL, for the list filter and the hourly run, and a test holds it to
the same answers as the Go.

- **Rows are added, never changed,** but for `expired_notified_at`. A page's check is read from its
  rows as above, `checked` read as expired once `until` has passed. So a page keeps the whole story of who checked it and who
  found it wrong.
- **The search index gets `check_state`,** set when a row is added and when the hourly run finds a
  check ran out, through the outbox as every derived change is
  ([0009](0009-transactional-outbox.md)).
- The migration only adds. Nothing existing is rewritten.

## Consequences

- **One more idea on a wiki page,** though an unchecked page shows nothing.
- **Notices can pile up.** An owner who checked a hundred pages on one day hears of a hundred expiries
  on one day. *Built:* one notice a page; grouping them is left until it is seen to matter.
- **An AI tool can check for a person who did not look.** The record names the tool, and a reader
  weighs "through Claude" as they like. If that proves too weak, checking can be limited to the web
  pages later, as answering a question is, without changing what is stored.
- **A typo fix keeps the check, and so does a rewrite.** "Changed since it was checked" is the only
  sign. The person who checked can open the difference; CoDNA does not judge how big a change was.
- **The search collection gains a field,** so every instance re-indexes once when this ships.
- **It is the hook for what may come next.** Feedback from AI tools on the pages they read is a page
  marked outdated, with the reason. Gaps found in questions nobody could answer can go to the owner of
  the nearest checked page.

## Alternatives rejected

- **A convention in frontmatter** (`verified`, `owner`, `until`), a skill telling AI tools to respect
  it, and an automation to chase the dates. This is what Mintlify writes to Git. Anyone who can edit
  the page can write it, nothing says who did, search and scripts cannot see frontmatter, and only AI
  tools that read the skill would respect it. It would also put a key CoDNA depends on into the part
  of the page that belongs to its author.
- **Typed page properties:** owner, dates, people and choices, as Mintlify's knowledge bases have. That
  is the shape CoDNA does not give data (the 2026-11-11 call). An owner other than the page's creator,
  a team, a review cycle: those stay free frontmatter, for automations to read.
- **`updated_at` as the measure.** An edit is not a review, as the Context says.
- **Taking the check off at every edit.** It would punish small fixes, and people would stop fixing
  typos in checked pages. The version on the check says what was checked.
- **Checking only in the web pages,** as answering a question is. "Checked" would mean the most, and it
  would be rare: people work in their AI tools, and nothing acts on a check the way an agent acts on
  an approval. Kept as the way back if checks through AI tools prove careless.
- **A question to the owner instead of a check** (0045). The answer stays with whoever asked. Questions
  remain the way an automation asks someone other than the owner to check a page.
- **Ranking checked pages higher in search.** It would change every search on every instance at once.
  The label and the filter come first; ranking can follow once checks are common.
- **Checks on output and raw pages.** Neither has a "current" for a person to vouch for.

## Settled when it was accepted

1. **A person's AI tool may check for them,** named, as proposed.
2. **Readers, agent accounts and scripts may mark a page outdated,** as proposed.
3. **The periods offered are 30, 90 and 180 days, a date, and no end,** as proposed.

## Building it

1. The record, the rules and `check_document`; the `check:` line in `get_document`.
2. The line under the title, the menu to check a page or mark it outdated, and checks in the page's
   history.
3. The hourly run, the inbox notices and `document.checked`.
4. The search field and filter; `check` in search, list and backlink results, and in scripts; the
   `checked:` key in exports.
5. The docs ([mcp.md](../mcp.md), [automations.md](../automations.md),
   [data-model.md](../data-model.md), [export.md](../export.md),
   [permissions.md](../permissions.md)), the line in the connect instructions, and a skill on keeping
   pages checked.
