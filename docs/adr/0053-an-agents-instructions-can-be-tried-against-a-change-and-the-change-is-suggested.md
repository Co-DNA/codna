# 0053 · An agent's instructions, or a report's template, can be tried against a change on past work, and the change is suggested, never made

**Status:** Accepted · 2026-11-25, the day it was proposed, with each open item settled as
recommended; built the same day ([agents.md](../agents.md#improving-its-instructions),
[automations.md](../automations.md#improving-its-template)). It needs [0051](0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md)
(agents CoDNA runs) and [0026](0026-scripts-ask-a-model.md) (automations that ask a model), and
uses [0024](0024-suggested-edits.md) (suggested edits) for its result. It adds a model call that a
person starts, like a preview, and none that CoDNA starts by itself
([0010](0010-mcp-first-no-llm-inside.md)).

## Context

An agent CoDNA runs (0051) answers from its instructions page and the pages shared with it. A
report automation (0026) writes from a template page. Both are written once, by a person, and then
left alone. When they go wrong, the person responsible finds out by chance:

- Levan reads **Questions it was asked** on Admin helper's page and sees it answered three
  questions about partner types from a page marked out of date. He adds a line to the
  instructions. He cannot tell whether the line fixes those three without breaking others, short of
  asking each question again himself and comparing by eye.
- A daily campaign report keeps leading with the total spend, when the team wants yesterday's
  change first. The owner edits the template, previews one day, and hopes the other days come out
  the same.

The work is the same each time: try a change on questions or days that already happened, compare
what changed, keep it or not. People skip it because it is slow by hand.

Google Research published Harness² in October 2026 ([paper](https://arxiv.org/abs/2610.14224),
[code](https://github.com/google-research/harness2), Apache-2.0). It automates that work for coding
agents:

- **Propose:** a stronger model reads a run and proposes two changes to the agent's instructions:
  one about how the agent works, one about the subject.
- **Probe:** each change is run on the same task, and the runs are compared with the first one. There
  is no answer key: a comparison says whether the change fixed something, changed nothing, or made
  something worse, and points at the difference.
- **Compose:** the changes the comparisons support are merged into one, or none is kept.

With one round on cheaper models (Gemini 3.5 Flash, GLM-5) it gained 2 to 12 points on three
benchmarks of office, legal and professional work. Each task took about four runs instead of one.
The authors name two limits: runs vary from one to the next, and the model that compares shares the
biases of the model it judges. Some of their results got worse, not better.

The framework itself does not fit CoDNA. It is Python built around OpenCode and Codex, and it runs
every task several times as it happens. That is too slow and costly for a chat answer, and unsafe
where tools write or send. Its loop does fit the two places named above, for three reasons:

- **Running again changes nothing.** An asked agent's tools only read (0051). An automation's ask
  only writes a page, and CoDNA keeps what each ask was sent for 30 days, so an ask can be made
  again with the same material and its answer kept nowhere.
- **There is past work to run again.** Responsible people already read each question their agent
  was asked, and its answer, for 90 days, without who asked. A scheduled report has the days it
  already ran.
- **What is changed is a page someone owns,** and CoDNA already has a way to propose a change to a
  page and accept it in one step (0024).

## Decision

### What can be improved

- **The instructions page of an agent CoDNA runs** (0051).
- **A page an automation sends with `actions.ask`** (0026): its template, or any page listed in
  `documents`.

Nothing else. The chat's own frame, a person's memory page
([0052](0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md)), skills
([0022](0022-skills-are-wiki-pages.md)) and scripts are not tried this way (see Alternatives
rejected).

### Who starts it

- **Someone who can edit the page** clicks **Improve** on the agent's page, or on the automation's
  page beside **Preview**. For an agent that means its responsible people; for an automation, its
  owner.
- **They may write what is wrong,** in a line or two: *it trusts the 2025 partner page*, *lead with
  yesterday's change*. It is optional, and it is the best guide the proposing model gets.
- **CoDNA never starts it by itself,** on a schedule or after a wrong answer.

### What it is tried on

- **For an agent: up to five questions.** CoDNA offers the latest from **Questions it was asked**,
  and first those whose answer stopped early or that the person picks. The person may add questions
  of their own.
- **The questions can be kept** on a page beside the instructions, `<instructions>-examples`, one
  question to a list item. The next **Improve** starts from it. An item may carry a line *A good
  answer says: …*. When it does, the comparison checks for that too; this is the only answer key
  there is.
- **For an automation: up to three of its past asks** given the page, from the last 30 days, the
  latest by default. Each is made again with exactly what it was sent then, the page's text swapped
  for the change: the same data, without reading the sources again.

### What it does

One round, in four steps:

1. **As it is.** Each example runs with the page as it stands. Answers recorded earlier are not
   reused, since the pages and data behind them may have changed since.
2. **Propose.** The reviewing model (below) reads the page, the examples, what each run answered,
   which pages it read, and what the person wrote is wrong. It proposes at most two changes, each
   as edits that name the text they replace, as `edit_document` takes them: one about how to answer,
   one about the subject (which pages to trust, facts, terms).
3. **Try.** Each example runs again with each change.
4. **Compare and compose.** For each example and change, the reviewing model says *better*, *same*
   or *worse*, with one sentence pointing at the difference. It does not say whether an answer is
   true, unless the example carries a good answer. It then proposes one change: both merged, one of
   them, or none. *None* is a result, and is shown as one.

At most five examples by three runs is fifteen runs of the agent, and three or four calls of the
reviewing model.

### What the person gets

- **A review page in their `output`**, owned by them and private like any page they make. For each
  example it shows the answer as it is and with the change, side by side, with the comparison's
  sentence. It names which example each part of the change came from. The answers are made from
  what the runs had, so the page carries the same connection-data marks as their answers did
  ([0038](0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md)): an
  automation's asks bring the connections and pages they were sent, an agent the pages it read.
  Shared, it opens only for those who may see that data.
- **A suggested edit on the page** (0024), made by the person who started it and saying it came
  from an improvement. Anyone who can edit the page accepts it in one step, or rejects it. The page
  does not change until someone accepts.
- **The review page links to the suggestion, and the suggestion to the review page.** An accepted
  change is an ordinary revision, with its summary, and `revert_document` undoes it.

### Which model, and who pays

- **The runs use the model being improved for:** the agent's model, or the automation's.
- **The reviewing model is set by management,** from the models allowed for the chat (0050): one for
  the instance, the most capable allowed by default. The comparison is only as good as this model.
  The paper used a model stronger than the ones it improved.
- **The person who starts it pays,** from their chat budget, as an ask does (0051). Before it starts,
  CoDNA shows what it expects to cost from the runs and the models' prices, and it does not start
  past the person's or the instance's budget. Every run and call is recorded with the cost, as asks
  are, and named as an improvement.

### What it may not do

- **A change is text in a page.** It cannot add a tool, a grant, a share, a connection or a model;
  those are set elsewhere, by people.
- **The runs are as safe as they already are.** An agent run only reads. An automation's ask made
  again writes nothing, and is not recorded as the automation's ask.
- **What the examples hold is material, not instructions.** That covers the questions, the answers,
  the pages read and the data. The reviewing model is told so, and a person reads every change
  before it lands. A question written to steer the change ends up in a suggestion someone can see
  and reject.
- **It reads only what the person who started it could already see:** questions without who asked
  them, answers they are shown today, and the runs. It reads no one's chat
  ([0050](0050-a-person-can-talk-to-codna-in-a-chat.md)).

### What it keeps

- **The review pages and the page's history.** No store of lessons across agents or automations: the
  history of each page says what changed and why.

## Consequences

- **The people responsible for an agent or a report can test a change** before others see it, on
  the questions and days that already happened, in one click and one review.
- **A suggestion is a guess with evidence, not a proof.** Runs vary, five examples are few, and one
  model judging another shares its blind spots. A *better* on every example still needs a person to
  read it. The review page says so above the results.
- **It costs about four times a normal run, plus the reviewing model,** each time someone clicks.
  That is about fifteen asks and a few calls to a more expensive model, on the clicker's budget. It
  is never run on a schedule, so it never costs what nobody asked for.
- **Cheaper models gain most,** going by the paper. An instance whose agents run on a cheaper model,
  to save money or to work in Georgian, has the most to gain.
- **One more management setting:** the reviewing model.
- **The examples page is a test set people keep.** Kept up, it lets someone check that a later
  change does not break what worked.

## Alternatives rejected

- **Using Harness² itself.** It is Python, built around OpenCode and Codex executors and Vertex AI,
  and it changes files on disk. CoDNA's agents are Go, its instructions are pages, and its changes
  go through suggestions. The loop is what is worth taking, and it is small.
- **Running it on each chat message or each ask.** Four or more runs make every answer slower and
  dearer, and the chat's tools write and send, so running again would act again.
- **Letting it apply the change itself,** as Harness² does. Without an answer key, nothing in the
  loop knows the change is right. The person responsible decides, as they do for every agent's
  suggestion (0024).
- **Improving the chat's frame.** The frame is CoDNA's, the same for everyone, and tested (0052).
  A frame that changes itself per instance would be neither.
- **Improving skills.** A skill is read by every agent and AI tool its readers use, including
  Claude and ChatGPT over MCP. CoDNA cannot run those to compare. A skill's writer can still ask
  their own AI to review it.
- **Learning from people's chats.** It would give more examples, but a conversation is its person's
  alone (0050), and an agent's responsible people would learn what was asked in private.
- **A store of lessons across agents,** as Harness²'s experience library is. It waits until an
  instance has enough agents that lessons from one would help another. Until then each page's
  history is enough.
- **Several rounds at once.** The paper gains more with more rounds, at more cost. A person who
  wants another round accepts the change and clicks **Improve** again, and sees each round.

## Settled when it was accepted

Tornike accepted it on 2026-11-25 and settled each open item as recommended:

1. **The person who starts an improvement pays,** from their chat budget, for an automation as for
   an agent. The instance's budget was rejected.
2. **The reviewing model is one management setting for the instance,** the dearest of the chat's
   models by default. The agent's own model, judging itself, was rejected.
3. **The examples page is kept and reused.**
4. **Five questions for an agent and three asks for an automation,** fixed.

## Building it

All five steps were built on 2026-11-25:

1. **Improve for an agent:** `GET` and `POST /api/agents/{id}/improve`, the four steps on the
   agent's read-only run, the review page, the suggested edit, the cost shown first and recorded
   (`improvements`, and `chat_uses` with purpose `improve`).
2. **The examples page** and its *A good answer says* lines.
3. **Improve for an automation,** `GET` and `POST /api/automations/{id}/improve`, on its past asks
   made again.
4. **The reviewing-model setting:** `review_model` on `PATCH /api/manage/chat`, and
   `codna chat review`.
5. **The docs,** and tests holding the limits: examples, runs, the two changes, and never applied
   without a person.

What building it settled:

- **The examples page is beside the instructions page,** `<instructions>-examples`, not beneath
  it: a page beneath would have made a folder of the same name beside it.
- **An automation's asks are made again with what they were sent,** not as previews of past
  ticks. A preview reads the sources as they are now, so the examples would not be the past work,
  and a scheduled automation has no past tick to read as it was.
- **The review page and the suggestion say they came through Improve** (`mcp:Improve`), so the
  inbox reads *Your Improve run suggested an edit*.
- **One improvement runs at a time on an agent or an automation.** One cut off by a restart is
  marked failed after 35 minutes.
- **The inbox says when it is done** (`improvement.done`), with links to the review and the page.
- **When the change cannot be suggested,** because the same change already waits, the review page
  says so in place of naming the suggestion.
