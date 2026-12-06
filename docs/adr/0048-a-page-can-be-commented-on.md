# 0048 · A page can be commented on, beside the text a comment is about, by people and their AI tools

**Status:** Accepted · 2026-11-16, the day it was proposed, and built the same day: steps 1 to 4
below, and step 5. An export of comments is not built. It revisits a call in [0024](0024-suggested-edits.md), which turned
comments down as editor work the 2026-10-25 decision had stopped. It amends
[0021](0021-agents-are-members.md): an agent account may comment on pages shared with it.

## Context

Most pages in CoDNA are now first drafted by an AI tool: a person asks their Claude to write a
runbook, a summary or a decision, and reads it afterwards. The 2026-10-25 decision that CoDNA sits
under the AI tools kept "checking, not writing" as the work for CoDNA's own pages. What the person
does next is the checking, and today there is no good way to do it:

- **Edit the page yourself.** Fine for a typo. For "this section is wrong, the cut-over happens before
  the DNS change", the reader has to rewrite what the AI wrote, which is the work they handed off.
- **Explain it in chat.** The person goes back to their Claude, quotes the passage, says what is
  wrong, and repeats this for each point. The feedback is gone once the chat ends, and a colleague
  reading the page never learns it was questioned.
- **Write notes in the page.** A "TODO: check this" in the text is read by everyone, and every AI
  tool that reads the page takes it as content.

Teams reviewing each other's pages have the same problem. A colleague who disagrees with one
sentence of a wiki page has to edit it, suggest an edit, or say so somewhere else.

What CoDNA already has is close, and none of it is discussion:

- **A suggested edit** (0024) is a change waiting to be accepted. It needs the reviewer to know the
  fix. "Is this still true?" is not an edit.
- **A question** ([0045](0045-a-question-is-answered-once-and-the-answer-goes-back.md)) is a decision
  made once, by someone allowed, and handed back. It is deliberately not a conversation.
- **A Jira connection** ([0047](0047-a-jira-connection-pages-its-own-search.md)) can comment on
  issues, in Jira.

0024 rejected comments because building them is editor work, which the 2026-10-25 decision had
stopped. This ADR takes that work on. Reviewing a page happens while reading it and while editing
it, and someone fixing one part of a page notices the next thing to raise. Comments that only work
while reading would make them stop editing to say so.

## Decision

**A comment is a thread attached to a passage of a page, or to the page as a whole. Anyone who can
read the page can read its comments and add one. A thread is resolved when its point is dealt with.
Comments are kept beside the page, never in its text.**

### What a thread holds

- **The quote:** the exact text it is about, as `edit_document` quotes text, with a little of the
  text before and after it to tell repeats apart. No quote means the thread is about the whole page.
- **The comments:** markdown, at most 8 KB each, each with its author and time. The first opens the
  thread, and the rest are replies. There is one level of replies, not a tree.
- **The version it was made against,** and the place in the text where its quote was found.
- **Its state:** open, or resolved with who resolved it and when. A resolved thread can be opened
  again.

There is nothing else: no types, assignees, priorities or due dates. A comment that needs a decision
is a question (0045). A comment that needs a change can be followed by a suggested edit (0024).

### Keeping a comment on its text

The page's text never holds a marker, so editing the page cannot break a comment, and every AI tool
reads the page as it was written.

- **On each save** CoDNA finds each open thread's quote in the new text, using the text around it
  when the quote appears more than once, and records where it now is.
- **When the quote is gone,** the thread becomes **detached**. It stays open, is listed after the
  others with the text it was about, and can still be replied to and resolved. CoDNA does not guess
  where the text went, as 0024 does not.
- A thread's quote never changes. It is what the commenter saw.

### Who may do what

- **Read and comment:** anyone who can read the page, except in `raw`, where pages are evidence and
  no one writes beside them either. This is the rule suggested edits and links follow: noticing
  needs read.
- **Reply:** the same people.
- **Resolve and reopen:** whoever opened the thread, and anyone who can edit the page.
- **Change or delete a comment:** its author. A changed comment says it was changed. Deleting the
  first comment of a thread that has replies leaves "deleted" in its place.
- **Delete a thread:** anyone who can edit the page. That is how a page's editors keep it tidy.
- **An agent account** may read, add and reply on pages shared with it. Its comments carry its name
  as an agent.
- **Losing access** to a page does not remove what someone wrote there. Their comments stay, under
  their name.

Comments are seen by the page's readers, because a reader may write one. A page that has not been
shared has one reader, so its comments are notes to yourself, and to your own AI tools.

### Mentions

`@name` in a comment, for a person or a group as sharing names them, tells them in their inbox, if
they can read the page. A mention of someone who cannot read the page is refused when the comment is
made, saying so: commenting shares nothing.

Whoever opened a thread is told when someone replies to it or resolves it.

### What it changes for AI tools over MCP

This is most of the reason to build comments.

- **Reading a page says it has comments.** `get_document` adds a line such as
  `open comments: 3 (1 detached)`. It does not print them unless asked
  (`comments: true`), so a long discussion does not cost tokens on every read.
- **`list_comments`:** a page's threads (open by default, resolved on request). With no page, the
  threads you opened that have new replies, and the comments that mention you.
- **`comment`:** opens a thread on a quote, or on the whole page, or replies to one, or resolves or
  reopens it, depending on what it is given. One tool rather than four, because the tool list is
  already long.
- **`pending_decisions`** lists comments that mention you, beside questions and suggestions.
- **An agent's tool list** gains `list_comments` and `comment`.
- **Reads are recorded** as reads of the page ([0033](0033-reads-and-edits-name-the-ai-tool.md)),
  and a comment an AI tool writes says which tool wrote it, as an edit does.

Two ways of working this makes possible:

- **"Go through the comments on this page."** A person leaves notes on a draft their Claude wrote,
  in the web page, then asks their Claude to deal with them. It reads each open thread, fixes the
  text with `edit_document`, replies with what it changed, and resolves the thread. Points it should
  not decide alone it leaves open, with a reply saying why.
- **"Review this, don't change it."** An AI tool is asked to check a page and comments instead of
  editing, for a person to read. Where it knows the fix, it suggests an edit (0024) and says so in
  the thread.

### Automations

- **A new trigger,** `comment.created`, with the page as its subject and the comment, thread and
  mentions in the event. It goes through the outbox like every other trigger, and joins the closed
  list in [automations.md](../automations.md#event-driven).
- **Mentioning an agent account** in a comment is how a person asks an agent about a page. An
  automation on `comment.created` that starts the agent's Claude routine (0023) does the rest. CoDNA
  adds nothing special for agents here: a mention of an agent is a mention.
- **Scripts do not comment yet.** `actions.comment` waits until someone asks.

### Where it shows

- **Reading view:** each passage with an open thread is marked, and the threads are listed beside
  the page on a wide window, or below it on a narrow one. Selecting text offers Comment. The page's
  header says how many threads are open, next to the icon for what an AI wrote.
- **Editor:** the same as reading. Passages with open threads are marked, the threads are beside the
  text, and selecting text offers Comment. Replying, resolving and reopening work there too.
  - **Marks follow the text as it is typed.** Between saves, the editor moves each mark through the
    person's own changes, so a thread stays on its sentence while the paragraph above it grows.
    On save, CoDNA finds the quote again as it does for any save, and the editor takes where it
    found it.
  - **Changing the text a thread is about** is allowed. Once the quote is gone the thread becomes
    detached, and the editor says so beside it at once rather than at the next save.
  - **A comment quotes saved text.** Commenting on a selection that holds text not saved yet saves
    first, since the editor already saves as you write.
  - **Marks are mark decorations, not widgets.** CodeMirror's line wrapping already leaks into the
    editor's widgets; a mark only styles text, so it is not affected.
  - Comments made by others while the page is open arrive live and are placed through the
    person's unsaved changes, as other people's saves are merged now.
- **Inbox:** a "Comments" group for mentions and for replies to your threads.
- **Live:** a new comment, reply or resolve reaches open tabs of the page, as saves do.

### Limits

- At most 200 open threads on a page, and 500 comments in one thread.
- At most 50 comments a minute from one author, and 1,000 a day from one agent account. An agent can
  comment faster than anyone reads.
- 8 KB a comment, and 1 KB of quote.

### Storage

Two new tables. `comment_threads`: the document, the quote and its surrounding text, the version it
was made against, where the quote is now (or detached), its state, and who resolved it and when.
`comments`: the thread, the author, the markdown, the AI tool that wrote it if one did, when it was
made, and when it was changed or deleted. A page's comments go when the page is deleted for good,
and come back with it when it is restored. The migration only adds.

Comments are not in search, and are not part of the page's text. An export leaves them out unless
asked for, and then writes them beside each page as JSON.

## Consequences

- Reviewing what an AI wrote becomes something a person does on the page, in a few minutes, and
  their AI tool does the rewriting. The feedback stays with the page, where colleagues see it.
- **Reading a page now shows other readers' words beside it.** Anyone given read can put text in
  front of everyone else who reads the page, under their own name. Editors can delete threads, and
  the limits keep it from being noise.
- **Read now lets you write something.** Sharing a page for reading used to mean the reader could
  only read, suggest edits and propose links, which only editors saw. Now readers' comments are seen
  by all readers. Teams that want a page read but not discussed have no switch for that; see the
  open questions.
- **An agent given read can now talk to a page's readers.** Sharing with an agent already meant
  trusting what it says to its audience (0021); a page's readers are now part of that audience.
- AI tools gain two tools, one line in `get_document`'s answer, and an option on it.
- Anchoring is the hard part. A comment on text that was rewritten becomes detached rather than
  silently moving, which is honest but means busy pages collect detached threads to resolve.
- **This is editor work again,** which 2026-10-25 stopped. The editor gains marks that move with
  typing, a margin of threads, and Comment on a selection. It is the largest step, and its own.

## Alternatives rejected

**Markers in the page's text,** as CriticMarkup or HTML comments. They survive edits for free, but
every AI tool reads them as content, every export carries them, an edit by an AI tool can drop them
silently, and a reader who can only read could not add one.

**Comments only on the whole page,** a discussion at the bottom. Much simpler, and anchoring is the
hardest part. But "this sentence is wrong" without the sentence makes the reader, or their AI tool,
work out which one, and that is most of what comments are for.

**Comments as suggestions with no edits.** Suggested edits are seen only by their suggester and the
page's editors, need a decision, and are rejected forever once rejected. A discussion is none of
these.

**Comments as questions.** A question is answered once, never changes and expires. A discussion goes
back and forth.

**Ranges by character offset.** Simple to store, and wrong after the first edit above them. Quoting
the text is what `edit_document` already does, and agents already know how.

**Moving a comment to where its text most likely went,** with fuzzy matching. It would detach fewer
threads, and sometimes attach one to the wrong sentence, which nobody notices.

## Settled before it was proposed

On 2026-11-16 Tornike settled one question:

1. **People comment in the editor as well as while reading,** with the same threads, marks and
   Comment on a selection.

## Settled when it was accepted

Five questions were open while this was proposed. On 2026-11-16 Tornike asked for it to be built
and deployed, and each was taken as proposed:

1. **Anyone who can read a page may comment.** There is no "can comment" level. A page shared
   widely for reading is open to discussion; one that should not be is shared with fewer people.
2. **Suggested edits keep their place** in the inbox and the note on the page, and are not shown as
   threads.
3. **Exports leave comments out.** Writing them beside each page as JSON, on request, is not built.
4. **The limits** are as above.
5. **The names** are `list_comments` and `comment` over MCP, and `comment.created` as the trigger.

## Building it

Each step can ship alone:

1. **Core and MCP:** the tables, the service, anchoring on save, the MCP tools, the line in
   `get_document`, mentions and inbox notifications, live updates, and the agent tool list.
   Built on 2026-11-16 (migration 00048, `internal/comment`). As built:
   - A thread's quote is found again in a newer version when that version is first read, not
     when it is saved: a save does not have to know about comments, and what a reader is shown
     is the same. Where it was found is kept, with the version, so the next look starts there.
   - The web pages send where a quote starts (`start`, with the `version` it is in, in UTF-16
     units); over MCP a quote must appear once on the page, or it is refused, naming how often it
     appears.
   - A comment's mentions are kept (`comment_mentions`) for `list_comments` and
     `pending_decisions`; agents are not sent inbox notifications.
   - The live signal is `comments doc:<id>`, heard as `event: comments` by the streams watching
     the page.
2. **Reading view:** marks, threads beside the page, Comment on a selection, the inbox group.
3. **Editor:** marks that follow typing, threads beside the text, Comment on a selection, replies
   and resolving, and comments arriving live while the page is open.
4. **Automations:** the `comment.created` trigger.
5. **Docs and skills:** a page for comments, docs/mcp.md, and the skill
   `work-as-a-proactive-agent`, which gains "answer a mention in a comment". The docs are written
   ([comments.md](../comments.md)), and the skill, a wiki page, was changed the same day.
