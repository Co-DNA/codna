# Questions

Some work has to stop until a person decides: send this reply or not, refund this customer, is this
page still true. A **question** is how an agent, an automation or a person's AI tool asks. It goes to
people or groups with the answers they may give; one of them answers it, once, in CoDNA's web pages;
and the answer goes back unchanged to whoever asked. The decision is
[adr/0045](adr/0045-a-question-is-answered-once-and-the-answer-goes-back.md).

## What a question is

- **Who it is for:** people by email and groups (`group:support-leads`), up to 20. Not Everyone, and
  not agents. `not` names people who may not answer even in a group it is put to: whoever started
  the work, for four eyes. An address that is nobody's, or a switched-off account's, is refused in
  the same words; in `not`, an address that is nobody's is passed over.
- **What is being decided:** the text, in markdown, with links to the pages it rests on. Asking
  shares nothing: each person opens a link with their own access.
- **A draft,** if there is a thing to approve, such as a letter or an SMS. An answer marked
  `changes` carries the draft back as the person left it, corrected or not.
- **The answers they may give:** one to six, each at most 40 characters. An answer marked `comment`
  needs a word on why.
- **When it is due,** from an hour to 30 days ahead. The people asked are reminded once, a day
  before (or halfway, for a question due within two days), and at the due time it expires.
- **Data** for the asker alone, up to 16 KB of JSON: a run id, a ticket number. Nobody else sees it,
  and it comes back with the answer.

A question never changes. To change one, withdraw it and ask again.

## Answering

A question waits in the inbox of everyone it was put to, under **Waits for you**, and its page is
`/questions/<id>`. The page shows who asked and why, the draft in a plain text box when an answer may
correct it, the answers as a choice, and a comment. **Send answer** records it. From a group, the
first answer counts, and the question leaves everyone else's inbox.

Only a person signed in to the web pages can answer. No tool and no token answers for anyone: the
point of asking a person is that the person decides. Once answered, the page says who answered what
and when, and what they changed in the draft, word by word.

## How the answer goes back

What goes back is the same for every asker: the `status` (`answered` or `expired`), the `answer`,
who gave it (`by`: `email`, `name`) and when (`at`), the `comment`, the `draft` as they left it with
`changed`, `shown` (a hash of the text, draft and answers they saw) and the asker's `data`.

- **An automation's script** runs again, as its owner, with `event.type` `'question.answered'`,
  `event.answer` as above and `event.then`, what the script asked to be handed back
  ([automations.md](automations.md#putting-a-question-to-people)).
- **An agent account** reads it with `get_question`, or has it posted at once to a webhook or a
  Claude routine its responsible people choose ([agents.md](agents.md#hearing-its-answers)).
- **A person** is told in their inbox, and their AI tool reads it with `get_question`.

CoDNA carries out nothing: the asker acts on the answer. Before doing anything weighty, an asker
checks `shown` against what it asked.

## Asking

- **From an AI tool or an agent,** over MCP: `put_question`, then `get_question` for one question and
  its answer, `list_questions` for those you asked (`which: asked`) or that wait for you, and
  `withdraw_question`. `pending_decisions` lists the questions waiting for you beside suggested
  changes and links ([mcp.md](mcp.md)).
- **From a script:** `actions.putQuestion(question, { then })`; at most ten a run.
- **The limits:** 200 waiting from one asker, 20 from one asker on any one person or group.

A good question can be answered from its text alone, in the time it takes to read it:

- Say what happens on each answer: "Send it" sends the letter; "Don't send" stops it.
- Keep the answers few and plain, and make the cautious one need a comment only when the reason
  matters to what happens next.
- Link the page that holds the facts rather than pasting them, and put the thing to approve in the
  draft, not in the text.
- Give it a due time that matches the work, and decide beforehand what an expired question means.
  An agent that hears `expired` asks someone else; CoDNA does not escalate on its own.

## Reaching people outside CoDNA

CoDNA tells the people asked only in its own inbox. To reach them in Teams or Slack, an automation on
`question.put` and `question.reminder` posts a notice with a link to the question
([automations.md](automations.md#telling-people-a-question-waits)). It runs only when its owner may
see the question, and whether the notice carries the question's text or only the link is the
script's choice.

## Who sees a question

Its asker, everyone it was put to (except those it names in `not`), the owner of the asking
automation, and an asking agent's responsible people. Nobody else learns that it was asked. Questions
are not pages: they are not in search, the tree or an export. Management sees counts only, in the
usage report: how many were put, answered and expired, how quickly, and who asked and answered most
([permissions.md](permissions.md#how-the-instance-is-used)).

## When it ends without an answer

- **Withdrawn** by its asker while it waits. It leaves every inbox.
- **Expired** at its due time. The asker gets `status: "expired"` as it would an answer.
- **Its asker goes:** deleting the automation, disabling the agent account or deactivating the person
  withdraws the questions still waiting. A switched-off automation's questions stay answerable.
- **Someone asked goes:** they are taken off it. When nobody is left to answer, it expires at once.
