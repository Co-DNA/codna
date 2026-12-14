# 0070 · Chat answers run on the server, a person keeps several sessions, and a session can start sub-sessions

**Status:** Accepted · 2026-12-14, with Tornike's two decisions on the plan: the web app gets several
conversations too, and sub-sessions change pages without asking by default. Amends
[0050](0050-a-person-can-talk-to-codna-in-a-chat.md). Built in phases; **phases 1 to 3 are built**: answers run on
the server, under a lease, and a window follows them again; a person keeps several open
conversations, up to three answering at once; a conversation starts sub-sessions and goes on with
their reports. Activity, the person's commands and notifications are built too (see below), and
phase 4's sessions over MCP, `/fork` and the `session.ended` trigger.

## Context

The chat of [0050](0050-a-person-can-talk-to-codna-in-a-chat.md) runs an answer inside the HTTP request
that sent the message. Close the window, put the laptop to sleep or lose the network, and the
answer stops "by the person". One answer at a time per person was held by a lock in the server's
memory, and one open conversation per person by a unique index.

People want the chat to work like the tools they run agents in: start something, look elsewhere,
come back to it finished; run several at once; and let one conversation hand pieces of a task to
others and gather what they found. Terminal multiplexers built for AI agents get this right with
three ideas: the server owns the sessions, every session reports one of a few states, and one view
sorts them by what needs the person.

## Decision

1. **An answer runs on the server.** Sending a message, or deciding on a change, starts the answer
   on a context of the server's own and follows it. Closing the request stops the following, not
   the answer. Stop is a call of its own (`POST /api/chat/conversations/{id}/stop`).
2. **A lease, not a lock.** The process running an answer holds a lease on its conversation in
   Postgres (`lease_holder`, `lease_until`), renewed every ten seconds for thirty. A second answer in
   the same conversation is refused while the lease holds; two servers never answer the same
   conversation; an answer whose process went without finishing it reads as failed at once and is
   marked so within a minute. Stop pressed at a server that does not run the answer is a flag the
   holder sees as it renews.
3. **A window follows an answer again.** Each event of an answer is numbered from 1, kept in memory
   until the answer ends, and sent with its number as the server-sent event's id.
   `GET /api/chat/conversations/{id}/stream?after=N` sends the events after N, then the rest as they
   come. A window that opens mid-answer reads the conversation up to where the answer began
   (`conversation.running` says one runs), then follows it from the first event.
4. **Every conversation has a state:** idle, working, waiting (on the person's Do it / Don't),
   failed or stopped, with a line saying why. Failed and stopped stay marked until the person has
   looked (`POST …/seen`). A change of state is a live signal, `chat`, on the stream every open
   page already has ([architecture](../architecture.md)), so pages and the desktop app
   ask again without polling.
5. **An answer runs at most 15 minutes,** tools included. A server shutting down stops the answers
   it runs and they say CoDNA restarted.
6. **Several sessions (phase 2).** "One conversation at a time" is replaced: a person keeps several
   open conversations, in the web app and the desktop app, with a cap on how many answer at once:
   three, and at most 20 open, the one left longest closed to make room. A message names its
   conversation, or asks for a new one; a client that names none means the latest open one, so old
   clients keep working.
7. **Sub-sessions (phase 3).** A conversation can start another with a brief, a model, a spending
   cap and a mode; the parent receives a short report when it ends, not the transcript. One level
   deep. Its mode defaults to **write**: it changes pages as its person, with their grants, without a
   Do it / Don't for each edit, and lists every page it wrote in its report (each kept in the page's
   history, so it can be reverted). Sharing, deleting and sending anything outside CoDNA still wait
   for the person, since a revert cannot undo them. The other modes: ask (every change waits, as
   the chat does now), suggest (as [0060](0060-a-run-nobody-watches-changes-nothing-people-wrote.md))
   and read.

   As built: the model has six tools, offered to a person's conversation and never to a
   sub-session: `start_session`, `list_sessions`, `wait_sessions`, `read_report`,
   `send_to_session`, `stop_session`. The first `start_session` in a conversation waits for the
   person's Do it; after that yes, the conversation starts them without asking. A conversation
   starts at most six; at most four of a person's sub-sessions work at once, apart from their three
   conversations answering, so a person's own conversation never waits for a slot behind its
   sub-sessions. A sub-session calls up to 60 tools a message, spends at most its cap (a dollar
   unless the start names one) and does not change its person's memory. `wait_sessions` does not
   hold a process: the conversation's turn is kept with the calls it waits on, its state is
   `waiting_sessions`, and the sub-session that ends last lets it go on, its wait answered with
   the reports. A report is the sub-session's last answer cut at 4,000 characters, the pages it
   read and changed, what it cost and how it ended. Stop on a conversation stops its sub-sessions;
   closing it closes them. A sub-session that ends is `done`; written to again, it works again.
   The nightly memory ([0052](0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md)) reads
   a person's conversations, not their sub-sessions, whose briefs the model wrote.

   Activity, commands and notifications, as built: the list of open conversations says, for each
   one waiting, what it asks (`asking`: each call's id and sentence), so Activity (⌘. in the web
   app and the desktop app) answers Do it / Don't without opening it. A sub-session that finished
   stays new (`unseen`) until its person looks, as a failed or stopped answer does. The person's
   commands are typed in the message box: `/spawn [--mode m] brief` starts a sub-session at once,
   as its person, without a card to answer (the person asked for it); `/open`, `/send`, `/stop`
   and `/sessions` act on the conversations directly; `/wait` and `/report` are said to the
   conversation as a message, for its model to carry out with its own tools, so the person and
   the model share one way of waiting. Notifications are the app's: the web app asks the browser,
   the desktop app the system, and each tells only of a change of state in a conversation the
   person is not looking at.

8. **Reach (phase 4), as built.** The six tools are on `/mcp` for every AI tool a person connects,
   so Claude Code can start CoDNA sessions and wait on them. They are sub-sessions of one open
   conversation per person and tool, made when first needed and titled "Sessions from" the tool
   (`origin` is `mcp:` and its OAuth client), so the person sees and answers them in their chat and
   in Activity; a tool sees only its own. `wait_sessions` holds its request at most 50 seconds and
   says what still works, as a client and the proxies between keep a request about a minute. Such
   a conversation keeps six open: a seventh closes the oldest that ended, seen first. CoDNA's own
   chat is not offered these tools over MCP, having its own. `/fork` copies a conversation into a
   new one up to its last whole turn (`origin` `fork:` and its id). A sub-session that ends
   appends `session.ended` to the outbox with its report; only its owner's automations without a
   scope hear it. Not built: saved briefs offered after `/spawn`, and reopening a stopped session.

## Consequences

- An answer finishes whether or not anyone is watching, and costs what it costs: a closed window no
  longer saves money. Stop does.
- The events of a running answer live in the memory of the process running it. A window whose
  request lands on another server sees the conversation's state, and the full answer once it is
  kept, but cannot stream it; with one server per instance, as today, this never happens.
- Old clients keep working: the send and decide streams are unchanged but for a first `started`
  event and numbered events. Closing them no longer stops the answer.
- A previous binary running beside a new one during a deploy ignores the new columns and logs the
  `chat` signal as one it does not know.
- 0050's "every change asks first" still holds for a person's own conversations. It does not hold
  for sub-sessions in write mode, which is the point of them.

## Alternatives rejected

- **Keep the answer in the request and reconnect to nothing.** The answer would still die with the
  window, which is the problem.
- **Keep every event in Postgres.** Durable streaming across servers, at the cost of a row per text
  delta. The conversation's messages are kept anyway; the deltas matter only while someone watches.
- **A job queue for answers.** A queue suits work nobody watches. An answer is watched most of the
  time, and the lease gives the one thing a queue would add: no two servers on one conversation.
