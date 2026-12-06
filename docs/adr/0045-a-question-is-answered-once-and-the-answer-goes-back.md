# 0045 · A question is put to people, answered once by someone allowed, and the answer goes back

**Status:** Accepted · 2026-11-12, the day it was proposed. All five steps are built: the core, the web pages, posting to an agent, the docs and skills, and the notices. It amends
[0021](0021-agents-are-members.md): an agent account may put questions to people. It keeps to the call of 2026-11-11 to keep CoDNA general, as
[0042](0042-a-dashboard-keeps-what-people-change-in-it.md) does ("CoDNA gives the data no shape"):
CoDNA knows only what it must enforce about a question, never what the question is about.

## Context

On 2026-11-12 a pilot team that builds its own agents, in LangGraph and similar frameworks, asked
CoDNA for a place where an agent's work waits for a person. An agent drafts a reply to a customer's
complaint, and someone must approve it before it is sent. An agent pulls fields out of a scanned
form, and someone must check them. An agent prepares a payment, and someone must confirm it. In
each case the agent does the work and carries out the action, and a person decides in between.

The team's request described a task inbox: approval and review task types, statuses, assignees,
deadlines, escalation, and filters on all of them. That is a workflow engine. It models each team's
process inside CoDNA, which is what the 2026-11-11 call ruled out: CoDNA stores and guards data, and
does not decide its shape.

Several pieces CoDNA already has come close, and none of them is enough:

- **A dashboard can draw Approve and Reject buttons** and keep the click in its page's state (0042).
  But 0042 says plainly that a change "is not that person's signature". The state has no history,
  only the page's editors can change it, and no script hears the change.
- **A suggested edit is a question with an answer** ([0024](0024-suggested-edits.md),
  [0035](0035-a-script-suggests-changes.md)), and so is a suggested link. Both have one built-in
  effect inside CoDNA: apply the edit, keep the link. Only the page's editors decide, and the only
  answers are accept and reject.
- **A call's answer runs the next step** ([0030](0030-a-calls-answer-runs-the-next-step.md)). That is
  another system's answer, not a person's.
- **An agent account** (0021) reads what it was given and writes its own pages. It cannot ask anyone
  anything.

An approval needs four guarantees that only CoDNA can give, because only CoDNA knows who is signed
in:

- the answer comes from someone allowed to give it;
- it is given once;
- it is recorded, and never changes;
- it is tied to exactly what was shown.

Free markdown or JSON in a page can promise none of these: whoever can edit the page can change it.
So a small structure is justified here. It covers the guarantees, and nothing else.

The same request asked for two more things, neither taken up. Its agents would have read CoDNA as
the person who started them; they read with their own agent accounts (0021), and none needs to read
something different for each person. It also asked for a chat with each agent; CoDNA has no chat. (Since
[0050](0050-a-person-can-talk-to-codna-in-a-chat.md), accepted 2026-11-17, each person has one,
and it asks agents for them through [0051](0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md).)

## Decision

**A question is put to people or groups, with the answers they may give. One of them answers it,
once, in CoDNA's web pages. CoDNA keeps the answer unchanged and hands it back to whoever asked.**
CoDNA carries out nothing: the asker acts on the answer.

### What a question holds

```json
{
  "to": ["group:support-leads"],
  "text": "A customer says they were charged twice on 3 November. Their message: [complaint](/raw/2026/11/complaint-4471.md). Policy: [refunds](/wiki/policies/refunds.md).",
  "draft": "Dear Ms Beridze, thank you for telling us…",
  "answers": [
    { "label": "Send it", "changes": true },
    { "label": "Don't send", "comment": true }
  ],
  "not": ["dana@example.com"],
  "due": "2026-11-13T17:00:00Z",
  "data": { "run": "lg-8812" }
}
```

- **`to`:** people by email, and named groups as `group:slug`, as sharing names them. Not Everyone,
  and not an agent account: agents don't answer. A group is expanded into its members when the
  question is put.
- **`text`:** markdown, at most 64 KB. It says what is being decided. Links in it are the evidence:
  a person opens each page under their own permissions. Asking shares nothing.
- **`draft`:** optional markdown, at most 64 KB. It is the thing being approved, such as a letter.
- **`answers`:** one to six, each with a label of at most 40 characters.
  - `comment: true` means that answer needs a comment. A comment is always possible.
  - `changes: true` means that answer carries the draft as the person left it (see below).
- **`not`:** people who may not answer, even if a group includes them. This is how a team gets two
  people on one decision ("four eyes"): an agent lists the person who started its run. The people
  listed don't get the question. A question that leaves nobody to answer is refused.
- **`due`:** optional, from one hour to 30 days ahead.
- **`data`:** any JSON, at most 16 KB, handed back with the answer as it was given. It is the
  asker's own context, and nobody is shown it.

What a question is about (approval or review, amounts, accounts, the team's own status names) is in
its text and data, where CoDNA does not look. A question never changes once it is put: an asker that
wants to change one withdraws it and asks again.

### Who may ask

- **People, through their AI tools,** over MCP. Someone tells their Claude "ask Ana and Levan to
  confirm November's numbers before I send them", and their Claude puts the question as them.
- **Scripts,** as their automation (`automation:<name>`), as 0035 suggests changes:
  `actions.putQuestion(question, { then })`.
- **Agent accounts,** over MCP. This amends 0021: an agent's tool list gains the question tools.

Anyone may ask any active person, and any named group.

### Answering

- **Only in CoDNA's web pages, by the person signed in.** The answer route takes a browser session,
  never an MCP or API token. An AI tool can tell its person that questions are waiting, but cannot
  answer for them: the point of asking a person is that the person decides.
- **From a group, the first answer counts.** The others see who answered, and what. A second answer
  is refused, naming the first. There is no claiming.
- **An answer that carries changes** shows the draft in a plain text box, with a preview; it is not
  the page editor. The answer holds the draft as the person left it, changed or not. The question
  keeps both versions, and its page shows the difference once it is answered.
- **An answer is final.** A wrong answer is put right by the asker asking again.
- **A question is not passed on.** An asker that expects "this isn't mine" offers it as an answer,
  and decides who to ask next.

### What the asker gets back

```json
{
  "question": "01a1b2c3-…",
  "status": "answered",
  "answer": "Send it",
  "by": { "email": "nino@example.com", "name": "Nino" },
  "at": "2026-11-12T14:03:11Z",
  "comment": "Softened the second paragraph.",
  "draft": "Dear Ms Beridze, thank you for telling us…",
  "changed": true,
  "shown": "sha256:9f2c…",
  "data": { "run": "lg-8812" }
}
```

`shown` is a hash of the text, draft and answers as stored. Since a question never changes, this is
what everyone saw, and an asker can check it against what it sent. `status` is `answered` or
`expired`.

Where it goes depends on who asked:

- **A script:** the same automation runs again with `event.type` `'question.answered'`,
  `event.answer` as above and `event.then`, by the rules of 0030: same owner, current script,
  vetted and recorded. A switched-off automation's step doesn't run, and the question's record says
  so.
- **An agent account:** CoDNA posts the answer to the connection set on its agent account, by its
  responsible people or by management, with that connection's credentials, and retries as calls are retried. The post is a signal,
  and the record is CoDNA's: an agent about to do something weighty reads the answer back with
  `get_question` first. An agent with no connection chosen reads its answers over MCP.
- **A person:** they are told in their inbox. Their AI tool reads the answer over MCP.

### Ending without an answer

- **Withdrawn:** the asker may withdraw a question that is waiting. It leaves every inbox, and its
  record says who withdrew it, and when.
- **Expired:** at its due time it expires, and the asker gets `status: "expired"` as it would an
  answer. **Escalation is the asker's:** an agent that hears "expired" asks someone else.
- **Reminded:** the people who can answer are reminded once, a day before it is due, or halfway
  through for a question due within two days.
- **The asker goes:** deleting an automation, disabling an agent account or deactivating a person
  withdraws their waiting questions. A switched-off automation's questions stay answerable.
- **A person asked goes:** they are taken off the question. When nobody is left to answer it, it
  expires at once.

### Who sees it

The asker, everyone it was put to (except the people it names in `not`), the owner of the asking
automation, and an asking agent's responsible people. Questions are not pages: they are not in
search, the tree or an export.

### Where it shows

- **MCP:** `put_question`; `list_questions`, for questions put to you and questions you asked, with
  their status; `get_question`, for one question with its answer; `withdraw_question`.
  `pending_decisions` lists questions waiting for you, beside suggested changes and links. No tool
  answers.
- **Web:** the inbox gets a **Questions for you** group, and lists the questions you asked that are
  still waiting. A question's page shows the text, the draft, the answers as buttons, and a comment
  box. An agent account's page lists its questions.
- **Live, and told:** a trigger beside the table wakes the inboxes of the people asked, and of the
  asker once it ends, as 0024 does for suggestions.

### Limits

- At most 200 questions waiting from one asker in all, and 20 from one asker to any one person or
  group. Anyone can now put text in front of colleagues, and an inbox that fills up gets ignored.
- At most 10 questions a run for a script, within its 50 actions.
- At most 20 entries in `to`, and 50 in `not`.

### Storage

A new table, `questions`. It holds:

- the asker, and the automation when a script asked;
- whom it was put to, the people excluded, the text, the draft, the answers, the due time, `data`,
  `then` and `shown`;
- its status: waiting, answered, expired or withdrawn;
- for an answer: who, when, which answer, the comment and the draft returned.

A row beside it for each person the question reached serves the inboxes. Once a question has ended,
a trigger refuses any change to its row. The migration only adds. Questions are kept as page history
is kept: they are not pruned.

## Consequences

- An agent, a script or a person's AI tool can stop for a person's decision, and carry on with the
  answer. CoDNA never knows what the decision was about.
- A team's process (who to ask, what happens on "expired", what happens after "Send it") stays in
  its agent, where its rules already live. LangGraph, for one, pauses a run for a person and resumes
  it with their answer.
- **Anyone can put text in front of a colleague.** It appears as a question with its asker named,
  and changes nothing until a person answers. The limits keep it from turning into noise.
- **An agent account can now reach people with what it was given.** A question's text can quote
  pages the people asked cannot open. Sharing with an agent already meant trusting it with its
  audience (0021); the people it asks are now part of that audience.
- **Evidence is only as good as access.** A person asked who can't open a linked page sees that, as
  with any link. The agent's responsible people decide what is shared with whom.
- People answer in CoDNA, not in Teams, Slack or mail. Being told elsewhere is not decided here.
- Suggested edits and links stay as they are. They could later become questions with a built-in
  effect; this does not decide it.

## Alternatives rejected

**A task system:** task types, statuses, assignees, deadlines, escalation chains and filters by
field. It models every team's process inside CoDNA, which the 2026-11-11 call ruled out, and the
agent holds that process already. A question gives the agent the one thing it cannot do itself: get
a decision from a named person that nobody can later change.

**Buttons on a dashboard, kept in its state (0042).** It works today, but it is not a signature, it
has no history, only editors can press, and nothing hears the click.

**A suggested edit on a draft page in `output`.** Whoever approves would have to edit that page, the
only answers are accept and reject, and the effect is a page edit rather than a decision handed back.

**Claiming a group's question before answering.** It saves two people reading the same question at
once, but needs releasing, and taking back from someone on holiday. If double work turns out to be
real, claiming can come later.

**Passing a question on.** It needs rules for whom to pass it to, the `not` list, and access to the
evidence. An asker that offers a "this isn't mine" answer and asks someone else needs none of them.

**Answering from an AI tool over MCP.** It would let one agent approve another agent's question, in
a person's name.

**The pilot's own contract:** CoDNA starts the agent (`invoke`), which reads as the person who started
it, and reports its progress (`run.update`). Agents read with their own accounts (0021), and an
agent's run is the agent's to show. Only the decision has to be CoDNA's.

## Settled before it was proposed

On 2026-11-12 Tornike settled four questions:

1. **From a group, the first answer counts.** No claiming.
2. **A question is not passed on.**
3. **A person's AI tool may put questions,** within the limits.
4. **An answer may carry a corrected draft** in the first version, for the draft's text only.
   Correcting structured fields can come later.

## Settled when it was accepted

Tornike accepted it on 2026-11-12, the day it was proposed. Six questions were open, and each was
settled as proposed:

1. **Answers are given only in CoDNA's web pages,** by the person signed in.
2. **An agent's answers are posted to one connection,** set on its agent account by its responsible
   people or by management. An agent without one reads its answers over MCP.
3. **The limits:** 200 questions waiting from one asker, 20 from one asker to any one person or
   group, and 10 a run for a script.
4. **The reminder:** once, a day before it is due, or halfway through for a question due within two
   days.
5. **Keeping:** questions are kept as page history is kept, and are not pruned.
6. **The names:** `put_question`, `list_questions`, `get_question` and `withdraw_question` over MCP,
   and `actions.putQuestion` in scripts. "Ask" was taken: `actions.ask` asks a model (0026).

## What this does not decide

- A catalogue of agents that people start from a form in CoDNA, which the same pilot asked for.
- Being told about a question in Teams, Slack or mail. Amended on 2026-11-17: see "Notices are an
  automation's" below.
- Correcting structured fields in an answer.
- Automations that trigger on other people's questions. Only the asking automation's own next step
  runs. Amended on 2026-11-17: an automation hears that a question was put, or is coming due, when
  its owner may see that question, and only then.

## Notices are an automation's (amended 2026-11-17)

Nobody at the pilot bank had answered a question, because nothing told them one waited: the people asked
get no notification, and the reminder only goes to the inbox. Their answers stay in CoDNA's web
pages, but the notice has to reach them where they work: Teams at the bank, Slack at another company.

CoDNA does not send it. Two triggers do the work instead:

- **`question.put`**, raised in the same transaction that puts the question, and
  **`question.reminder`**, raised once with the reminder, in the sweeper's claim.
- **Who hears:** an automation on either one runs only when its owner may see the question. That
  is the asker, the asking automation's owner, an asking agent's responsible person, or someone it
  waits on. Nobody else learns that a question was asked, or of whom. There is no instance admin
  who hears everything, so one notifier covers the questions its owner asks, and those their agents
  ask. Anyone may route the questions put to them.
- **What it is given:** `event.question`: `id`, `url` (the instance's address and
  `/questions/<id>`), `text`, `answers` (labels), `who`, `asked_by`, `to`, `waiting_on` (each
  `email` and `name`, people still here), `due`, `status`, `asked_at`, `draft` (whether there is
  one; the draft itself is not given), and on the asker's side `data`. A question that has ended by
  the time the event is handled starts nothing.
- **The channel and the wording are the script's.** It posts with `actions.post` to a Slack,
  Teams (below) or webhook connection, or calls a chat API with `actions.call`. Whether the notice
  shows the question's text, or only "a question waits for you" with the link, is a line in that
  script. It is not an instance setting.
- **Loops:** a script's question is as deep as the run that put it, so an automation on
  `question.put` that asks again stops at the cascade limit.
- **Try it** runs one on a question by id (`question` in `run_automation` and the run route).
- **A `teams` connection** (migration 00049), beside `slack`, because a plain webhook would have
  every script draw an Adaptive Card by hand. Its URL is the workflow a channel's owner makes in
  Teams (Post to a channel when a webhook request is received), at `*.logic.azure.com` or
  `*.powerplatform.com` only, with no header. A string, or `{ title, text, url, button }`, is
  posted as a card with a button that opens `url`; a message with its own `attachments` goes as it
  is. Direct messages in Teams (Graph or a bot) are not decided.

Rejected: notices sent by CoDNA through channels the instance chooses. That would mean a setting per
instance, a Teams sender in core, and a wording CoDNA picks for every company. The script already
has all three. Rejected too: every member's automation hearing every question, without the text.
It would cover a whole instance with one notifier, but anyone who wrote an automation would learn
who asks whom.

## Building it

Each step can ship alone:

1. **Core:** the table, the service, the MCP tools for people and agent accounts, the answer route,
   expiry and reminders, and `actions.putQuestion` with its next step.
   Built on 2026-11-12 (migration 00046, `internal/question`). As built:
   - The people asked are not sent a notification when it is put: the questions table is their
     inbox, as suggested changes are, and `/api/me/inbox-counts` counts them as `questions`. The
     reminder, and a person asker's news that their question ended, are notifications.
   - A script's question always runs its next step, `then` or not, and so does one that expires.
   - The answer route (`POST /api/questions/{id}/answer`) takes a browser session; a token, a
     person's own included, is refused.
   - Deactivating a person withdraws everything they asked, their automations' questions
     included, since its step could not run.
   - `then` and `data` come back as the same JSON value, not the same bytes: Postgres keeps
     neither the spacing nor the order of keys.
2. **Web:** the inbox group, the question page with the draft box and comments, the questions you
   asked, and live updates.
   Built on 2026-11-12. The inbox has a Questions filter: questions put to you lead "Waits for
   you", and the ones you asked that still wait are under "You asked". Each opens
   `/questions/<id>`, where the answer is given: the text, the draft in a plain text box when an
   answer may carry it, the answers as a choice, a comment, and Send answer, which stays off until
   an answer needing a comment has one. Once answered, the page says who answered what and when,
   shows the draft as they left it and what they changed, and to the asker, what went back. The
   reminder and "your question ended" notices are worded, and link to the question. An agent
   account's page lists its questions since step 3.
3. **Posting to an agent:** the agent account's connection (the manage API, the CLI, a console's
   agent page), and delivery with retries.
   Built on 2026-11-18 (migration 00054, `internal/question/agent.go`). As built:
   - The connection is a webhook or a Claude routine. Slack and Teams are for people, whom a notice
     reaches.
   - Whoever sets it lends it: a responsible person one of the connections they may use, management
     one of the instance's. Answers stop being posted when that person no longer answers for the
     agent, leaves, or may no longer use the connection; the agent's page says why, and each such
     answer is recorded as not posted. Nothing falls back to another connection. (Since
     2026-12-06 this is asked again when the outbox sends a waiting answer, which also stops one
     queued before the connection was changed or taken away.)
   - The post is the reply above, with `type` (`question.answered`), `agent` (its slug) and `url`
     (the question's page). It is recorded with the end of the question, in the same transaction,
     and carried out by the outbox as a script's posts are: tried again when the far end fails, not
     when it refuses.
   - The web's agent account page has **Questions it puts to people**: where answers go, and each
     question it asked with how it stands and how its answer's post went. That is the page listing
     an agent's questions that step 2 left. Management sets it through
     `/api/manage/agents/{id}/answers` (capability `agent_answers`), `codna agents answers`, or the
     console's Agents tab ("Where its answers go").
4. **Docs and skills:** a page for questions, the guide to agents that report back, and the skills
   `set-up-an-automation` and `work-as-a-proactive-agent`.
   Built on 2026-11-18: [questions.md](../questions.md); a section on asking a person and hearing
   the answer in [agents-that-report-back.md](../agents-that-report-back.md); the skill
   [ask-a-question](../skills/ask-a-question.md), when to ask, whom, and how to word the answers;
   and the two skills on the codna instance, which gain a section on questions. The usage report
   counts questions (put, answered, expired, withdrawn, the median time to an answer, who asked and
   answered most), and the console's Usage tab shows them: how to tell whether people answer.
5. **Notices:** the `question.put` and `question.reminder` triggers, as amended above. Built on
   2026-11-17.
