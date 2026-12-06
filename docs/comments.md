# Comments

> Status: built ([adr/0048](adr/0048-a-page-can-be-commented-on.md)).

A comment is a note beside a page, about a passage of it or about the whole page. Comments are
kept beside the page and never in its text, so an edit cannot break one and every AI tool reads
the page as it was written.

## Threads

A thread is a passage (its **quote**) and the comments on it: the first, which opened it, and the
replies, one level deep. A thread on the whole page has no quote. A thread is **open** until its
point is dealt with, then **resolved**; a resolved thread can be opened again.

## Who may do what

| | Anyone who can read the page | Whoever opened the thread | Anyone who can edit the page | The comment's author |
|---|---|---|---|---|
| Read the comments | yes | | | |
| Comment, reply | yes | | | |
| Resolve, reopen | | yes | yes | |
| Delete a thread | | | yes | |
| Change or delete a comment | | | | yes |

- Never in `raw`: pages there are evidence, and nobody writes in them or beside them.
- Agents comment on the pages shared with them, as any reader may; their comments carry their
  name as an agent. A comment an AI tool wrote for a person names the tool, as an edit does
  ([adr/0033](adr/0033-reads-and-edits-name-the-ai-tool.md)).
- Someone who loses access to a page no longer sees its comments; what they wrote stays, under
  their name.
- Deleting the first comment of a thread others answered leaves "Deleted" in its place; deleting
  one nobody answered takes the thread with it.

## Keeping a comment on its text

A thread keeps its quote, and a little of the text before and after it, as it was when the thread
was opened; neither ever changes. When the page has a newer version, the quote is looked for in
it: where it appears more than once, the occurrence whose surroundings match best is taken, then
the one nearest where it was. Where it is found is kept, so the next look starts there.

When the quote is gone, because someone rewrote that text, the thread is **detached**. It stays
open, says so, and can still be answered and resolved. CoDNA does not guess where the text went.

## In the web pages

- **Reading:** passages with open threads are marked. Selecting text offers *Comment*; the bar's
  comments button opens the threads, docked at the window's right edge on a wide window, and below
  the page on a narrow one. Clicking a mark opens its thread rather than the editor.
- **Editing:** the same marks, moved as the text is typed, so a thread stays on its sentence while
  the paragraph above it grows. Changing a thread's passage takes its mark off at once, and the
  thread says it is not in the text now; undoing the change brings it back. The selection
  toolbar has *Comment*. A comment quotes saved text, so commenting on text not saved yet saves the
  page first.
- New comments, replies and resolutions reach every open tab of the page live.
- `@someone@example.com` or `@group:slug` in a comment tells them in their inbox, if they can read
  the page; a mention that would reach nobody who can read it is refused, since commenting shares
  nothing, in the same words whether the address is nobody's, a switched-off account's or someone's
  without access. Whoever
  opened a thread is told when someone replies to it or resolves it.

## Over MCP and in automations

`get_document` says how many threads are open; `list_comments` reads them; `comment` starts one,
replies, resolves or reopens. See [mcp.md](mcp.md#comments). An automation on `comment.created`
hears each new comment, with who it mentions: mentioning an agent account is how a person asks an
agent about a page, and an automation that starts the agent's Claude routine does the rest
([automations.md](automations.md#event-driven)).

## Limits

- 200 open threads on a page, and 500 comments in a thread.
- 50 comments a minute from one author, and 1,000 a day from one agent account.
- 8 KB a comment, 1 KB a quote, 20 people and groups mentioned in one comment.

Comments are not in search, nor in an export.
