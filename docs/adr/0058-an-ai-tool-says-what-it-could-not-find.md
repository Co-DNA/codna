# 0058 · An AI tool says what it could not find, and the readers of the folder it belongs in see the gap

**Status:** Accepted · 2026-11-29; built the same day. Tornike chose, on 2026-11-29, that a gap
is only what a tool reports, never a search CoDNA kept, and that only the readers of the folder a
gap belongs in see it. Prompted by Mintlify, whose assistant lists the questions it could not
answer and drafts the missing pages (in CoDNA's own knowledge base:
`wiki:research/mintlify-what-codna-can-learn`, idea 3). It sits beside feedback on pages
([0057](0057-an-ai-tool-says-whether-a-page-helped.md)) and keeps the read audit's rule
([0033](0033-reads-and-edits-name-the-ai-tool.md)): what a person asked is never recorded.

## Context

Since 0057 an AI tool can say a page fell short. But the commonest failure has no page to attach to:
the tool searched, found nothing, and answered from elsewhere or not at all. Nobody learns that the
knowledge base is missing a page people keep needing.

Two ways to learn it were weighed:

- **Keep the words of every search that found nothing.** It catches everything, and records what
  people typed: exactly what 0033 ruled out, and what management may not learn ([permissions.md](../permissions.md#management)).
- **Let the tool say so.** After it searched and found nothing, it names the topic in general words,
  and the folder where the answer belongs. What is kept is the tool's summary, chosen to share,
  not the person's words.

And who should see a gap: what people look for can be sensitive (pay, a reorganisation, a
customer). Shown to everyone, a gap would tell the whole company what one person is working on.

## Decision

**After searching and finding nothing that answers what its person asked, a person's AI tool or an
agent account reports a gap: a topic in general words, and the wiki folder where the answer belongs.
Only people who can read a page in that folder see the gap, with no names, and the reporter must be
one of them. Anyone who sees it may mark it answered by a page, and a person may dismiss it. Nobody
is told; automations hear of each report.**

### A gap

- **A topic:** what was missing, in general words, at most 200 characters, with no names or personal
  data: "Refunds for annual plans cancelled mid-year". The tool writes it, not the person.
- **A folder:** a wiki folder, never the top of the wiki, which the reporter can read a page in.
  It says where the answer belongs, and so who sees the gap.
- **One gap per folder and topic.** The same topic, lower-cased and with its spacing collapsed,
  reported again in the same folder adds to the gap. Each person and tool counts once a day.
- **Open, answered or dismissed.** Reported again after it was closed, a gap opens again: the
  answer did not reach the tool.
- **Not for a page that falls short.** That is feedback on the page (0057); a wrong page is marked
  outdated (0056).

### Who sees what

- **Everyone who can read a live page in the folder, or beneath it,** sees its gaps: the topic, how
  many people's tools reported it and which tools, and when. Nobody is named, whatever the
  instance's names setting: unlike a read, a gap is not about a page someone was given.
- **A page only its maker can read does not make them a reader** of a folder other people keep
  pages in. Changed on 2026-12-05: until then any page a person could read counted, their own
  private one included, so putting a page in a folder showed its gaps and let them be closed. A page
  now counts when someone else made it and shared it with the person, when it is theirs and shared
  with someone, or when it is theirs and the folder holds nobody else's pages (a folder of one's
  own).
- **Agent accounts report in their own name,** but are shown only as "an agent", for the same reason.
- **Closing a gap is named:** "answered by wiki:ops/refunds, by Nino". It is a deliberate act, like
  a comment.
- **Management sees no gap,** as it sees no page.

### Closing a gap

- **Answered:** anyone who sees the gap names the wiki page that now answers it, which they must be
  able to read.
- **Dismissed:** a person who sees it, with a reason ("not something we write down"). Agent
  accounts may mark a gap answered, not dismiss one.

### Where it shows

- **The folder's page in the web app,** under its pages: "Asked here and not found", each open gap
  with **Answered by…** and **Dismiss…**, then those closed lately.
- **`list_gaps`** over MCP: the gaps the caller may see, in a folder or everywhere, open or all.
- **The `search` tool,** when it finds nothing, ends by suggesting `report_gap`.
- **Automations:** a new trigger, `gap.reported`, with `event.gap` `{ id, topic, folder, reports,
  people, reopened }` and no person. It runs only for automations whose owner can read the folder,
  and their scope's space and folder apply. Scripts read gaps with `codna.gaps({ pathPrefix,
  status, limit })`, as their owner. A weekly report of what a team's folders lack, or a question to
  a folder's owner, is built there.
- **Nothing else.** No inbox notice.

### For AI tools

- **`report_gap`:** `{ folder, topic }`. Its description says when: after searching and finding
  nothing that answers the person; once a topic in a conversation; general words and no personal
  data; and `page_feedback` instead when a page exists but falls short.
- **`list_gaps`:** `{ folder?, status? }`, and **`close_gap`:** `{ gap, answer? | dismiss? }`.
- **The connect line on feedback** names `report_gap` too, at the same length.

### What is stored

```sql
CREATE TABLE knowledge_gaps (
  id          uuid PRIMARY KEY,
  space       text NOT NULL,          -- 'wiki'
  path        text NOT NULL,          -- the folder, never ''
  topic       text NOT NULL,          -- as first reported
  topic_key   text NOT NULL,          -- lower-cased, spacing collapsed
  status      text NOT NULL DEFAULT 'open',   -- open | answered | dismissed
  answer_id   uuid REFERENCES documents (id) ON DELETE SET NULL,
  reason      text,                   -- dismissed only
  closed_by   uuid REFERENCES users (id) ON DELETE SET NULL,
  closed_at   timestamptz,
  first_at    timestamptz NOT NULL DEFAULT now(),
  last_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (space, path, topic_key)
);
CREATE TABLE gap_reports (            -- one per gap, person, tool and day
  gap_id  uuid NOT NULL REFERENCES knowledge_gaps (id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  via     text NOT NULL,              -- mcp:<tool>, or 'agent'
  day     date NOT NULL,
  PRIMARY KEY (gap_id, user_id, via, day)
);
```

`codna_sees_folder(actor, groups, space, path)` says whether someone can read a live page in a
folder, by the same rules as listing pages. Reports go after 90 days, with reads; a gap nobody
reported for 90 days goes too, whatever its state.

## Consequences

- **Gaps are a sample.** Only tools that report them are heard, and only when they choose to.
- **A topic can still say too much.** The tool is told to keep it general; the folder limits who
  sees it; nobody is named. A tool that writes a person's words anyway is the risk accepted.
- **A gap whose folder empties is seen by nobody** until a page is there again, and goes after 90
  days.
- **A folder's readers may include people who could not have asked:** a gap is seen by everyone who
  reads the folder, not by whoever asked. That is the point: they can write the page.
- **The connect instructions keep their length.**

## Alternatives rejected

- **Keeping empty searches.** Records what people typed; ruled out by Tornike, 2026-11-29.
- **Gaps for everyone in the instance,** or for a group management names. The first tells everyone
  what one person looks for; the second bends the rule that nobody sees everything. Ruled out by
  Tornike, 2026-11-29.
- **Gaps on the nearest page.** That is feedback on the page (0057), and the gap is often that no
  page is near.
- **Telling the folder's owners of each gap.** Folders have no owner, and a gap reported once is
  noise. A team that wants a weekly list builds it with `gap.reported` or `codna.gaps`.
- **Naming who reported, where the instance names readers.** A read is about a page someone was
  given; a gap is about what they were looking for. It stays unnamed.
