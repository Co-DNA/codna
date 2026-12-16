# 0050 · A person can talk to CoDNA in one chat, on the models management allows them, within a budget of their own

**Status:** Accepted · 2026-11-17, the day it was proposed. Built, all four steps, by 2026-11-18 ([chat.md](../chat.md)): the chat on CoDNA's tools, a budget per person, per group and everyone's default, a model per group, reading and sending through connections, and the docs. It amends
[0010](0010-mcp-first-no-llm-inside.md) a second time: CoDNA calls a model when a person writes in
its chat, as well as when a script asks
([0026](0026-scripts-ask-a-model.md)). It reverses the call of 2026-11-12 that CoDNA has no chat
([0045](0045-a-question-is-answered-once-and-the-answer-goes-back.md), Context), and in part the
direction of 2026-10-25 that CoDNA sits under the AI tools rather than beside them. It takes up the
per-person and per-team budgets 0026 left for later.

## Context

On 2026-11-17 a bank piloting CoDNA said what it wants from AI for its staff.

- **Staff pay for AI themselves.** People use Claude and ChatGPT on personal subscriptions, under
  personal email addresses, and the bank pays them back. The bank's data goes into accounts it does
  not control, and its information security team means to stop it.
- **One place, not many.** The bank wants one AI that every member of staff knows as the bank's
  own. It answers about any process or procedure, works on their documents, and uses the company's
  systems. The bank does not want an agent per department, bots in Slack or Teams, or people building
  small agents of their own.
- **Different people, different models.** People who work on documents in Georgian do well on
  Gemini. Management wants Claude.
- **A limit per person.** One person may spend $100 a month; most should spend far less. The single
  budget 0026 gives an instance cannot say that.
- **Most staff are new to AI,** and some have said they are afraid of it. Whatever they get must be
  one box to write in.

Today CoDNA gives such a person nothing to talk to. It is the memory under Claude and ChatGPT:
someone who has one of them connects it over MCP. Someone who has neither can read pages but cannot
ask anything. Buying everyone a subscription is the cost the bank wants to cut, and it would put the
data back into one account per person. Sharing one subscription among many people, which the bank
asked about, breaks the providers' terms, and the account can be shut off at any moment.

0026 already holds most of what is needed. It has the instance's keys per provider, the models
management allows, their prices, a monthly budget, and a record of every ask with its cost. What is
missing is a place to talk, tools for the model to act with, and budgets that differ by person.

## Decision

### One chat, on its own page

- **Every person has a Chat page** in CoDNA's web UI, near the top of the sidebar, and usable on a
  phone. The instance's name heads it, so staff see it as their company's AI.
- **One conversation at a time.** (Amended by [0070](0070-chat-answers-run-on-the-server-and-a-person-keeps-several-sessions.md):
  answers run on the server, and a person will keep several conversations.) The person writes, and the answer appears as it is written.
  **Start over** closes the conversation and opens an empty one. Closed conversations stay readable
  by their person in a list below; they cannot be continued.
- **Answers come in the language the person writes in.** The page's own words are in English and
  Georgian, like the rest of the UI.
- **A conversation is its person's alone.** It is not a page. No one else reads it, search does not
  find it, no AI tool reads it over MCP, and management sees only what it cost (below). When
  something is worth keeping, the person asks the chat to write it as a page.
- **A closed conversation is deleted 90 days after it was closed.** Management never reads
  conversations, at any age.

### What the chat can do

The chat is an AI tool the person uses, in the same way as their Claude connected over MCP.

- **It acts as the person,** with their grants and never more. It reads what they may read and
  changes what they may change. It is not an agent account: those keep grants of their own
  ([0021](0021-agents-are-members.md)).
- **Its tools are CoDNA's MCP tools** ([mcp.md](../mcp.md)): the same list, with the same checks,
  called inside the instance. It searches, reads, writes and edits pages, publishes dashboards and
  sheets, comments, suggests edits, puts questions and sets up automations, because a person's Claude
  can. Since 2026-12-16 a call to the model carries only the core tools, and the model turns on
  the others it needs from a list of their names. The list stays the same, and a call costs about
  5,000 tokens of tools where all of them cost about 18,700 ([chat.md](../chat.md)).
- **It can ask the agents its person may ask**
  ([0051](0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md)). An agent answers from
  what is shared with it, so a team can give its knowledge to one agent instead of sharing the
  pages with everyone.
- **It remembers what its person corrected,** in a memory page they own, which it learns into each
  night ([0052](0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md)).
- **It asks before it changes anything.** A tool that only reads runs straight away. A tool that
  writes, shares, moves, deletes, sends or switches something on is first shown as one plain
  sentence, with **Do it** and **Don't**. An example: *Share "Loan scoring, draft 2" with Product,
  to edit.* Nothing changes until the person clicks.
  Corrected on 2026-12-05, after a security review: the yes was to a sentence, and the sentence did
  not say enough. An automation's card named it and hid its script, its schedule and that it was
  asked switched on; a dashboard's hid its HTML; a long name was cut at 80 characters; and
  `update_document`'s older fields showed the wrong sentence and no diff. Since asking is what keeps
  a page from making the chat act, a page could have had a person approve what they never saw. So
  the card now shows everything the call was given, whole, beneath the sentence and the diff; a
  change to an automation shows its script's diff; a call whose arguments cannot be read is not
  asked; and an automation made from the chat is always switched off, to be switched on from its
  page. A read through a connection made with POST also asks, as a send does (see
  [0028](0028-scripts-call-the-apis-they-read.md)). Asking an agent still runs unasked: it is a
  read inside CoDNA, by an agent that only reads, capped as
  [0051](0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md) says.
- **Page text is material, not instructions.** The chat reads pages other people wrote: transcripts,
  emails, imports. The frame tells the model so, as 0026's does. Asking before every change is what
  keeps a page from making it act. Amended on 2026-11-30: an answer is also drawn without anything
  fetched from another site, since an image's address is fetched without a click and could carry
  away what the chat read; an image elsewhere is a link.
- **Every read and edit names the chat,** as each AI tool is named
  ([0033](0033-reads-and-edits-name-the-ai-tool.md)). Its reads are counted under *CoDNA chat*, and
  its edits are marked as AI writing in history.
- **It is told the instance's skills** ([0022](0022-skills-are-wiki-pages.md)), as a connected AI
  tool is, and follows one when it fits.
- **Limits for each message:** at most 25 tool calls, and answers as long as an ask's. With each
  message the model gets at most 100,000 tokens of the conversation, the oldest turns left out first.
  The person is told once that starts happening. Since 2026-12-16, what tools answered before the
  person's latest message, and long values the model wrote into its calls then, are given again cut
  to their first 2,000 characters.

### Connections come later, by the same rules

The bank's next ask is the company's systems: *send this to the campaigns channel*, *bring my Jira
tasks*. That needs two more tools: one to read through a connection, and one to send through it.
Both are MCP tools as well, so the chat and a person's own Claude or ChatGPT have one list of tools.
They follow the rules of [0025](0025-people-own-connections.md) and
[0038](0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md):

- only connections the person may use;
- data only where they may see it;
- every send asked first.

Until those tools exist, a connection's data reaches the chat through the pages automations write
from it.

### Which model

- **Management chooses which models the chat may use** and a default, from those 0026 lets the
  instance use.
- **A group can be given a model,** and it becomes the default for that group's members: Gemini for
  a documents team, Claude for management. Groups stand for departments. Who is in a group is
  management's to decide already ([permissions.md](../permissions.md#groups-and-everyone)).
- **A person picks the model on the Chat page** from those their groups are given and the instance's
  default. Someone in no such group gets the default.
- **Each answer shows which model wrote it.**

### A budget per person, and per group

- **The instance's monthly budget stays** (0026) as the ceiling for everything: chats and
  automations' asks together.
- **Each person has a monthly chat budget,** found in this order:
  1. the person's own, if management set one;
  2. otherwise the highest budget on any of their groups, where management set one, counted for each
     member;
  3. otherwise the instance's default chat budget.
- **A new instance's default is $0,** so nobody can chat until management sets a budget. Until then
  the Chat page says that no budget is set. A budget of $0 on a person turns the chat off for them.
- **The budget is checked before every call to the model,** including the calls between tool calls.
  When the person's month is spent, or the instance's, the chat stops and says which. A month can go
  over by one call at most.
- **A person's chat budget covers their chat only.** Their automations' asks draw on the instance's
  budget alone (0026), so a daily report never stops because its owner chatted a lot.
- **People see their own spending:** what is spent and what is left, on the Chat page. They are told
  when they reach 80%. Management is told when the instance reaches 80% and 100%, as it is now.
- **Every message is recorded** like an ask: when, whose, which model, the tokens in and out, the
  tool calls' names and number, and the cost. What was written is never recorded. The console's
  Usage tab and `codna usage` show this by person, group and model.

### The keys stay the instance's

The chat runs only on the instance's API keys, one per provider (0026). CoDNA never signs in to a
person's Claude or ChatGPT subscription, or the company's, to answer for anyone else. People who
use Claude or ChatGPT heavily keep those apps, under the company's account, and connect CoDNA over
MCP as they do today.

### What stays as it is

- **MCP stays the way in for people who have Claude or ChatGPT.** The chat is for everyone else, and
  for a company that wants one place.
- **The chat never runs by itself.** It answers when its person writes, and stops when the answer is
  done. Work that has to happen without a person is an automation.
- **No agent per department for people to go to, and no bot in Slack or Teams.** There is one chat.
  It knows what its person may read, and the agents it may ask (0051) are tools it uses, not places
  people go.

## Consequences

- **CoDNA calls a model in two places:** a script's ask (0026) and a person's chat. Ingestion,
  search and everything else CoDNA does by itself stay model-free. 0010 becomes "CoDNA calls a model
  only when a person, or a script of theirs, asks".
- **CoDNA carries an agent loop:** a model calling tools until it answers, in three providers'
  formats, with the answer streamed. 0010 rejected exactly this surface: a provider abstraction,
  keys, cost controls and an opinion on models. Since 0026, keys, prices and the budget exist. What
  is new is the loop, the streaming and the confirmations.
- **Prompts live in the codebase:** a short frame for the chat, tested against each provider. A
  model update can change how the chat behaves.
- **People will compare it with Claude and ChatGPT,** which the 2026-10-25 direction avoided.
  CoDNA's chat will be plainer than theirs. What it offers instead:
  - one company account and one bill;
  - a model chosen per department, with Georgian on Gemini;
  - data kept with the providers the company chose;
  - a budget per person;
  - a record of every read.
- **It can cost more than it saves.** A heavy user on Claude through the API can cost more than a
  $100 subscription. The budgets make the cost known in advance, not small. A light user on Gemini
  Flash costs cents.
- **Data goes to the provider of the person's model,** as 0026's asks do. Hosted terms must cover
  that before a hosted instance turns the chat on.
- **Conversations are stored,** so they are personal data the instance keeps. They go when the
  person's account is removed, or 90 days after they are closed.

## Alternatives rejected

- **No chat, with everyone bringing their own Claude or ChatGPT.** This was the position on
  2026-10-25 and 2026-11-12. Context gives the reasons against it. It stays the way in for people
  who have one.
- **One subscription shared among many people,** through a proxy that signs in as one account. It is
  against the providers' terms, and the account can be shut off at any moment, for everyone at once.
- **An API key per person.** Management would have to make, hand out and revoke one for each person.
  A budget per person on the instance's keys gives the same limit.
- **An agent per department that people go to, or bots in Slack and Teams.** The bank asked not to
  have them. One chat covers the same ground. Where a team does want an agent, the chat asks it
  (0051), and people still have one place to write.
- **The chat acting with grants of its own,** like an agent account. It would read what no single
  person may, or need everything shared with it. The person's own grants are what their Claude has.
- **Budgets per group only.** Groups are departments, but the bank needs to give one person more
  than the rest of their department.
- **Several conversations from the start.** The bank's pilot team asked for them, then chose to see
  how people use one first.
- **Making changes without asking first.** That suits people at ease with AI. It is wrong for staff
  new to it, and for an information security team that wants nothing changed unseen.

## Settled before it was proposed

Tornike and the bank's pilot lead agreed on 2026-11-17:

- one chat to begin with, and more only if people need them;
- a limit per person, with a default for everyone and higher limits for particular people;
- groups as departments, with the model chosen per group;
- the instance's API keys, not a shared subscription;
- one place for everyone, with no separate agents and no bots in Slack or Teams.

### Beside every page (added 2026-11-17)

The same conversation also opens in a panel beside every page (Ask, or ⌘J), docked on the right
where there is room. Each message carries what the person was looking at: the page by id, a
passage they selected, or a folder. The page is looked up as the person and named only if they
may read it; the model is told its title, address and version ahead of the message, and reads it
with its own tool. What a message was about is kept with it (`chat_messages.context`).

Material comes in from the message box (also 2026-11-17): **+** uploads files or pasted text to
`raw`, as any upload does, private to the person, and **@** or Add a page points the message at
pages they can already read. The message carries up to ten pages, looked up as the person; the
model is told their titles and addresses and reads them with its own tool. The chat holds no
copy: what was filed stays in `raw` as source material.

What comes back says where it came from (also 2026-11-17). Each tool call that read a page or
wrote one keeps which page, with its result and never sent to the model, and the answer lists
them as Read and Changed. A change that waits shows what it would do, worked out as a dry run as
the person: a diff of the page's text, or the new page. An answer can be copied, kept as a page
of the person's own with its sources listed, or put into the page open in the editor.

## Settled when it was accepted

Tornike accepted it on 2026-11-17, settling each open item as recommended:

1. **Every tool that changes anything asks first,** page writes included, not only shares, deletes,
   sends and automations.
2. **A closed conversation is deleted after 90 days,** and management never reads conversations.
   Keeping them as long as page history was rejected.
3. **A person's chat budget covers their chat only.** Automations' asks stay on the instance's
   budget.
4. **The tools to read and send through a connection are MCP tools too.**

## What this does not decide

- Several conversations, or chats grouped into projects.
- Files sent into the chat, such as a spreadsheet to ask about. Until then, the person adds it to a
  page.
- Running code for calculations.
- Voice.
- A department head setting their own team's budgets.

## Building it

1. **The chat on CoDNA's tools.** It needs:
   - the page, with one conversation and Start over;
   - the loop for Anthropic and Gemini, OpenAI after (built 2026-11-30, on OpenAI's chat
     completions, as 0026's asks are);
   - streaming and the confirmations;
   - the frame;
   - reads and edits named;
   - every message recorded;
   - a budget per person and the instance's default.
2. **Models and budgets per group,** and Usage by person and group in the console and
   `codna usage`. Built 2026-11-18: the usage went to `codna chat usage` and to the chat's
   section of the console's Models tab, beside the budgets it is read against.
3. **Connections in the chat:** the tools to read and send through a connection, in the chat and
   over MCP. Built 2026-11-18 as `read_connection` and `send_to_connection`, settling what this
   left open:
   - a send is made then, once, and never tried again, since nothing queues outside a run; it is
     audited as `connection.send` without what was sent;
   - an agent never reads or sends through the instance's connections, and management never
     through any, as 0038 holds for seeing their data;
   - email is not among the sends;
   - a page the chat or an AI tool writes after reading through a connection is not marked with it
     as a run's page is: the person may see the data, saw it, and chose where it goes, each write
     asked first. Marking it would follow the data through every later turn of a conversation and
     every MCP session, which tracks nothing today.
4. **The docs:** a page on the chat, [permissions.md](../permissions.md) for what it may do, and the
   usage docs.
