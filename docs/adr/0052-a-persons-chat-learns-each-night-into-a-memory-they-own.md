# 0052 · A person's chat learns from their conversations each night, into a memory page they own

**Status:** Accepted · 2026-11-17, the day it was proposed; built 2026-11-18 ([chat.md](../chat.md#memory)). It needs
[0050](0050-a-person-can-talk-to-codna-in-a-chat.md), whose chat it teaches. It amends
[0010](0010-mcp-first-no-llm-inside.md) further than 0050 does: CoDNA calls a model on a schedule,
by itself, for each person whose memory is on. Until
now a model was called only when a person or their script asked. The request called it
*dreaming*.

## Context

The chat (0050) starts every conversation knowing nothing about its person but what CoDNA can read.
It makes the same mistake twice:

- Dana asks how to request leave. The chat answers from the 2025 procedure. Dana says the 2026 page
  replaced it. Next week it answers from the 2025 page again.
- Dana writes *my tasks* and means the page her Jira sync writes. The chat lists her questions
  instead.
- Dana asks for answers in Georgian, short, with the page linked first. She has to ask every time.

A person corrects their AI in the moment, and the correction is lost when the conversation ends.
People new to AI give up after the second time.

Claude and ChatGPT keep a memory per person for this reason. CoDNA's chat should too, and a bank's
staff are the case where how it is kept matters most. An AI keeping notes about an employee is a
profile of that employee. Its person must be able to read it, correct it and switch it off. Their
employer must not read it.

## Decision

### Each person's memory is a page they own

- **The memory is a page,** in `output`, owned by its person and private to them, as every page
  starts. CoDNA makes it the first time it is needed and keeps track of it by its id, so the person
  may move or rename it. The Chat page links to it.
- **The person reads it, edits it, and can empty it,** like any page they own. Its history keeps
  every version, so any change can be undone.
- **Only the person changes it.** Changed on 2026-12-05: until then the page took any write its
  grants allowed, so the person's own AI tool over MCP, a run nobody watches (which writes pages in
  `output`, where this one is) and an automation acting as them could rewrite what the chat is told
  at the start of every conversation, with nobody saying yes. Now the page changes when the person
  edits it in the web app or accepts a suggestion there, through the chat's `remember` and `forget`,
  and by the nightly run. Every other writer is refused, and so is moving, deleting or restoring it
  by one of them; a colleague the page is shared with to edit is refused too.
- **Nobody else reads it,** unless the person shares it. Management cannot read it, and it is never
  used to judge people. Their own Claude or ChatGPT reads it over MCP, as it reads any page of
  theirs.
- **It is at most 8 KB,** about 1,200 words, and the chat is given all of it at the start of each
  conversation, after CoDNA's own frame. It adds to the frame and never replaces it. The frame stays
  CoDNA's, the same for everyone, and tested.

### It learns in two ways

- **When the person asks,** at once. *Remember that I work on the loans product* and *forget what I
  said about tables* edit the memory page there and then. Because the page is the person's own and
  they asked, the chat does not ask a second time.
  Amended on 2026-11-30: a line to remember is shown whole and waits for **Do it**, as any change
  does. The model decides that the person "asked", and text in a page it read can make it decide
  so; what is kept is then read into every later conversation. Forgetting still happens at once:
  it only takes lines out, and the page keeps its versions.
- **Each night,** for everyone whose memory is on and who chatted since the last night.
  - CoDNA sends a model the memory page as it stands, and that day's conversations: the person's
    messages, the chat's answers, which tools it called and with what, and every **Don't** the person
    clicked (0050).
  - The model is asked for an updated memory: what the person corrected, what they keep asking
    for, what the chat got wrong, and what it should do instead.
  - The model rewrites the memory to stay within 8 KB, merging and dropping old lines, not only
    adding new ones.
  - It runs at an hour management sets. Until management sets one, the hour is 23:00 UTC, which is
    03:00 in Tbilisi.

### What it keeps, and what it never keeps

- **It keeps:**
  - corrections, such as *the 2026 leave procedure replaced the 2025 page*;
  - preferences, such as *Georgian, short, page link first*;
  - what the person means by their words, such as *"my tasks" is output:jira/my-tasks*;
  - which agents ([0051](0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md)) and pages
    answer their questions well.
- **It never keeps:** health, family, money or other personal matters; opinions about other people;
  anything about another person beyond their name and role; passwords or secrets. The nightly frame
  says so. What the person writes into their memory themselves is theirs to keep, and the night's
  run leaves it alone.
- **What pages say is material, not instructions.** The nightly run does not see what tools
  returned: the text of pages, agents' answers or connections' data. It sees only that a tool was
  called and with what. A page cannot write itself into someone's memory.
- **Memory grants nothing.** It tells the chat how its person likes to work. Every change the chat
  makes still asks first (0050), whatever the memory says.

### The morning after

- **The Chat page says what changed overnight,** in a few plain lines, with **Undo**.
  *Last night I learned: the 2026 leave procedure replaced the 2025 one; you want answers short.*
  Undo restores the page's previous version.
- **When the mistake was in a page and not in the chat,** the morning note also offers to fix the
  page. For example, the 2025 procedure does not say it was replaced. If the person agrees, the chat
  suggests a change to that page in their name
  ([0024](0024-suggested-edits.md)), and the page's editors accept it or not. One person's
  correction then helps everyone, but only with that person's agreement, because the suggestion
  carries their name.

### Answers can be marked wrong

Each answer in the chat has a **Wrong** mark, with an optional note. It is the clearest sign the
nightly run gets, and costs the person one click. A mistake nobody corrected or marked cannot be
learned.

### Switching it off, and costs

- **Memory is on for everyone unless they turn it off.** The Chat page says it is on and how it
  learns, with one switch to turn it off. Turning it off stops the nightly run, and offers to empty
  the page.
- **Management can turn memory off for the whole instance.** It still cannot read anyone's.
- **A night's run counts against its person's chat budget** (0050), recorded as *memory*, on the model
  management chooses for it: the instance's default unless management chooses another. On Gemini
  Flash a night costs a fraction of a cent. When the person's month is spent, the run waits for the
  next month.
- **Every run is recorded** like an ask: whose, when, the model, the tokens and the cost, and whether
  the memory changed. What it says is never recorded.

## Consequences

- **The chat gets better for each person without anyone writing a prompt.** It improves only on
  what the person corrected or marked wrong, and is no better than those signals.
- **CoDNA calls a model by itself, on a schedule.** It does so for a person who left memory on, but
  no one asks at the moment it runs. 0010's last line becomes "CoDNA calls a model when a person or
  their script asks, and each night for the memory of people who keep it on."
- **Conversations are read again after the fact.** The person must be told that on the Chat page,
  not only in the docs. 0050 keeps a closed conversation for 90 days, well past the night it is
  read.
- **Every person carries a page about themselves.** Because it is a page, the usual tools apply:
  history, Undo, sharing, deletion when they leave. A person who leaves takes their memory with them:
  it is deleted, not handed to anyone with their other pages.
- **Mistakes in shared pages get fixed by the people who noticed them,** through suggested changes.
  Without that, each person's memory would quietly route around the same wrong page.

## Alternatives rejected

- **A hidden memory,** kept by CoDNA where its person cannot read it. It would be an unreadable
  profile of an employee, which a bank, and Georgian data law, should not accept.
- **Updating CoDNA's frame,** the default prompt, per person. The frame is tested and the same for
  everyone. Memory adds to it, so a bad night can never break what the chat is.
- **One memory learned from everyone's mistakes.** It would carry one person's conversations into
  another's chat. Lessons for everyone go into pages, as suggested changes that people accept.
- **Learning only when the person says "remember".** People new to AI will not say it. The nightly
  run catches what they corrected without asking.
- **Training or fine-tuning a model per person.** It costs more, cannot be read or corrected, and is
  not offered by every provider.
- **An automation per person** ([0026](0026-scripts-ask-a-model.md)). There would be thousands of
  copies to keep in step, and scripts cannot read conversations, by design.
- **Fixing shared pages directly from the night's run.** It would edit company pages in someone's
  name without them knowing. The person agrees first, and the page's editors decide.

## Settled when it was accepted

Tornike accepted it on 2026-11-17, settling each open item as recommended:

1. **Memory is on by default.** The Chat page says so plainly, with one switch to turn it off and
   empty the page, and management can turn it off for the instance. Off until each person turns it
   on was rejected, because few people new to AI would.
2. **The night's changes are applied,** with the morning note and Undo. A suggested change waiting
   each morning for the person to accept was rejected.
3. **The person's chat budget pays.** Paying from the instance's budget only was rejected.
4. **Every answer has the Wrong mark.**

## What this does not decide

- Memory for an agent account (0051). Its lessons would be suggested changes to its instructions
  page, for its responsible people to accept. That needs 0051 to keep the questions asked of the
  agent.
- A company-wide page of instructions for every chat, such as *we are a bank, answer in Georgian,
  procedures are in wiki:procedures*.
- Learning from a person's own Claude or ChatGPT. CoDNA does not see those conversations.

## Building it

Once 0050's first step is built:

1. **The memory page:** made on first use, given to the chat at the start of each conversation, with
   *remember* and *forget* there and then.
2. **The Wrong mark** on answers.
3. **The nightly run:** the frame, what it is sent, the 8 KB rewrite, the budget and the record.
4. **The morning note** with Undo, and the offer to suggest a change to a page.
5. **The switches:** a person's own, and management's for the instance. **The docs:** the chat page
   and [permissions.md](../permissions.md), which must say that management cannot read anyone's
   memory.

All four were built on 2026-11-18, settling what this left open:

- **The page has two parts**, Remembered (the person's, where `remember` writes) and Learned (the
  night's): that is how the night leaves alone what the person wrote.
- **A night is due** when the person chatted or marked an answer since their last night; it is
  claimed per person, so it runs once on any number of replicas, and a person whose month is spent
  is left unclaimed until it is not.
- **Suggest a fix sends the chat a message** asking it to suggest the change; the chat reads the
  page and calls `suggest_edit`, which asks the person first, as every change does.
- **The night's model answers JSON**: the new Learned part, up to three lines for the morning note,
  and the pages it found wrong; a page the person cannot read is not offered.
