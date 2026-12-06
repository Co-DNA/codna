# Gaps

> Status: built ([adr/0058](adr/0058-an-ai-tool-says-what-it-could-not-find.md)).

A **gap** is something people's AI tools searched for in CoDNA and could not find. After searching
and finding nothing that answers its person, a tool reports the topic in general words, and the wiki
folder where the answer belongs. The people who read that folder see what is missing there, and can
write the page.

## What is kept

- **A topic and a folder, as the tool puts them.** Never the person's question: CoDNA keeps no
  searches ([adr/0033](adr/0033-reads-and-edits-name-the-ai-tool.md)). The tool is told to write the
  subject in general words, at most 200 characters, with no names or personal data.
- **One gap per folder and topic.** The same topic in the same folder, whatever its capitals,
  spacing or closing punctuation, adds to the gap. Each person and tool counts once a day.
- **Open, answered or dismissed.** A gap reported again after it was closed opens again.
- Reports go after 90 days; a gap nobody reported for 90 days goes too.

## Who sees what

- **Everyone who can read a live page in the folder, or beneath it,** sees its gaps: the topic, how
  many people's tools reported it, which tools, and when. Nobody is named, whatever the instance's
  names setting, and agent accounts show as "an agent".
- **A page only you can read does not make you a reader.** A page counts when someone else made it
  and shared it with you, when it is yours and shared with someone, or when it is yours and the
  folder holds nobody else's pages. Otherwise anyone could put a private page in a folder and see
  what colleagues' tools failed to find there.
- **The reporter must be one of them:** a gap can only be reported in a folder where the reporter can
  read a page. The top of the wiki is not a folder here.
- **Closing is named:** anyone who sees a gap may mark it answered by a wiki page they can read; a
  person may dismiss it with a reason. Agent accounts may answer, not dismiss.
- **Management sees no gap,** and nobody is told of one.

## Where it shows

- **A wiki folder's page,** under its pages: "Asked here and not found", each open gap with
  **Answered by…** (a page's address or link) and **Dismiss…**, then the closed ones.
- **Over MCP:** `report_gap` `{ folder, topic }`, `list_gaps` `{ folder?, status? }` and `close_gap`
  `{ gap, answer? | dismiss? }` ([mcp.md](mcp.md)). A `search` that finds nothing ends by suggesting
  `report_gap`. CoDNA's own chat reports gaps the same way.
- **Over the API:** `GET /api/gaps?folder=wiki:ops&status=open|all` and `POST /api/gaps/{id}/close`
  with `answer` or `dismiss`.
- **In automations:** the `gap.reported` trigger, given `event.gap` `{ id, topic, folder, status,
  reports, people, tools, reopened }` and no person, for automations whose owner can read the folder
  and whose scope's space and folder take it; and `codna.gaps({ pathPrefix, status, limit })`
  ([automations.md](automations.md)). A weekly list of what a team's folders lack is built there.

## Storage

`knowledge_gaps` (one row per folder and topic) and `gap_reports` (one per gap, person, tool and
day), with `codna_sees_folder` saying who can read a folder ([data-model.md](data-model.md)).
