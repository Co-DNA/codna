# Checks

> Status: built ([adr/0056](adr/0056-a-page-can-be-marked-checked-until-a-date.md)).

A wiki page's **check** says whether a person still stands behind it. A person who can edit a page
marks it **checked** until a date; anyone who can read it marks it **outdated**, saying what is
wrong. Readers and their AI tools see where every page stands, and the page's owner hears when a
check runs out or the page is found wrong. AI tools read a wiki more than people do, and without
this they quote a page nobody has opened since March as readily as one checked last week.

## Where a page stands

| State | Meaning |
|---|---|
| **Checked** | A person said it is current, and the date they gave has not passed. |
| **Expired** | It was checked, and the date has passed. |
| **Outdated** | Someone said it is wrong or out of date, and why, and nobody has checked it since. |
| **Unchecked** | Nobody has checked it, or the check was taken off. |

- **A check runs for 30, 90 or 180 days, until a date up to two years ahead, or with no end.**
  90 days is offered first. No end is for a page that records something fixed, such as a decision.
- **A date is a day where the person checking is.** The web sends their time zone with the check:
  a check until 31 May made in Tbilisi runs to the end of 31 May there, and says 31 May on the page
  and to AI tools wherever it is read. One made through the API or MCP without a time zone runs to
  the end of that day in UTC, and says the same day.
- **A check names the version it was made on.** Editing the page does not take it off, so fixing a
  typo costs no review; the page says "changed since" until someone checks it again.
- **An outdated mark needs a reason,** at most 2 KB: what is wrong, and where. It stays until
  someone checks the page again or takes the mark off. Taking it off puts the page back as it was:
  checked, if it was checked before.
- **Only wiki pages.** Raw is evidence and output is made for a task; neither has a "current".
- **Wrong is a check's; falling short is feedback's.** A page that says something untrue is marked
  outdated. One that is merely incomplete or unclear gets an AI tool's `page_feedback`, which is
  quiet and counted by tool ([adr/0057](adr/0057-an-ai-tool-says-whether-a-page-helped.md)).

## Who may do what

| | Check | Mark outdated | Take a mark off |
|---|---|---|---|
| A person who can edit the page | yes | yes | anyone's |
| A person who can read it | | yes | their own outdated mark |
| A person's AI tool, over MCP | as that person | as that person | as that person |
| An agent account | | yes | its own outdated mark |
| A script, as its automation | | yes | its own outdated mark |

- **Only people check.** A check means a person looked. An AI tool checks for its person, and the
  mark names the tool, as an edit does ([adr/0033](adr/0033-reads-and-edits-name-the-ai-tool.md)):
  "checked by Nino, through Claude". Agent accounts and scripts never check.
- Management sees no page's content, so marks none.
- One account makes at most 120 marks an hour.

## When a check runs out, or a page is found wrong

- **The hourly maintenance run finds checks that ran out,** and handles each once.
- **The page's owner and whoever made its check are told** in their inbox: `check.expired` when a
  check runs out, `check.outdated` at once when the page is marked outdated, with the reason.
  Nobody is told of their own mark, and agents get no notices.
- **Automations hear of every change:** the `document.checked` trigger, the hourly run's included
  ([automations.md](automations.md#triggers)). That is how a team sends the notice to Slack or
  Teams, or asks a group to check the page with a question ([questions.md](questions.md)).
- Nothing else happens to the page: it is not hidden, archived or moved.

## Where the check shows

- **On the page,** a line under its title: who checked it and until when, that the check ran out,
  or who marked it outdated and why. **Marks** opens the page's marks, newest first. An unchecked
  page shows nothing. The page's menu has **Mark checked…**, **Mark outdated…** and **Take the
  check off**, as the reader may.
- **In `get_document`'s header,** a `check:` line after `frontmatter:`, and in the web's **As AI reads
  it**:

  ```
  check: checked by Nino <nino@example.com> via mcp:Claude, 2026-11-28, until 2027-02-26, at version 12 (now 14)
  check: outdated by Levan <levan@example.com>, 2026-12-03: the deploy now goes through hosting/deploy.sh
  ```

  An unchecked page has no line.
- **On search, list and backlink results:** `check` is `checked`, `expired` or `outdated`, and absent
  for an unchecked page. In the web pages' lists and search results, an outdated page is tagged
  "outdated" and one whose check ran out "check ran out". `list_documents` (and `GET /api/documents?check=`) filters on all four
  states; `search` on checked, expired and outdated. A check running out reaches the search index
  with the hourly run, so a search can lag it by up to an hour.
- **In scripts,** `doc.check`, `codna.get` and `codna.find` give each wiki page's check, and
  `codna.find({ check: 'expired' })` finds them.
- **In an export,** a `checked:` key in each wiki page's frontmatter: its state, who checked it, when,
  until when and at which version, and who marked it outdated and why. It is never read back: a
  page saved or imported with one drops it. A `checked:` of the author's own that is not a map with
  a `state`, such as `checked: true`, is kept like any other key ([export.md](export.md)).

## Over MCP and the API

- **`check_document`** `{ document, state, until?, time_zone?, reason? }`: `state` is `checked` (with
  `until`: a date, a number of days such as `90d`, or `none`; 90 days if left out; and `time_zone`, the
  person's IANA zone such as `Asia/Tbilisi`, which a date is a day in; UTC if left out), `outdated`
  (with `reason`), or `unchecked` to take the page's latest mark off. Agent accounts have it, to mark
  pages outdated.
- **`GET /api/documents/{id}/check`** is where the page stands, its marks newest first, and what the
  caller may do (`can.check`, `can.outdate`, `can.clear`). **`POST`** to it makes a mark, with the
  same fields as `check_document`.
- Every single-document response and list row of a wiki page carries `check`. A check's `until` comes
  with `until_zone`, the zone its day is said in, absent for UTC.

## Storage

Each mark is a row in `document_checks`, added and never changed but for when a check's running out
was handled ([data-model.md](data-model.md)). Where a page stands is read from its rows:
`codna_check_state` in SQL, for filters and the hourly run, and `internal/check` in Go, for
everything shown; a test holds the two to the same answers.
