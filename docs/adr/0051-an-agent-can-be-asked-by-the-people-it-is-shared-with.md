# 0051 · An agent account can be asked: CoDNA answers as the agent, for the people allowed to ask it

**Status:** Accepted · 2026-11-17, the day it was proposed. Built 2026-11-18 ([agents.md](../agents.md#letting-people-ask-it)). It needs
[0050](0050-a-person-can-talk-to-codna-in-a-chat.md), whose chat calls the agents and whose budgets
pay for them. It amends [0021](0021-agents-are-members.md) in two ways. CoDNA may run an agent account itself, for agents
that only read and answer, which takes up 0021's rejected "agent builder inside CoDNA" that far.
And who asked such an agent what becomes CoDNA's to keep, not the builder's.

## Context

Levan's team runs the company's admin panel. How to do things in it is written up in 30 pages.
Product, support and operations staff ask Levan the same questions every week: how to add a
partner, why an offer does not show, what a field means.

There are two ways to get those answers to people today.

- **Share the 30 pages with everyone.** Each person's chat ([0050](0050-a-person-can-talk-to-codna-in-a-chat.md))
  and their Claude then read them. But the pages fill everyone's search and every AI tool's
  context, whether people work on the admin panel or not. Levan also has no way to say how the
  pages should be used: which ones are out of date, or what to say about a field that is being
  removed.
- **Build an agent elsewhere,** on an agent account ([0021](0021-agents-are-members.md)), that reads
  the pages over MCP. That needs a model, code and somewhere to host it. And people have to go to
  that agent's own window, which is the separate agent per department that a bank's pilot team asked
  not to have.

What Levan wants is simpler. He gives the pages to one agent, says what it is for, and lets people
ask it. When someone's question is about the admin panel, their chat asks the agent and uses the
answer. Nobody opens a second window.

0021 already holds most of this: the agent account, the people responsible for it, the pages shared
with it by name, viewing as it, and the rule that "sharing a page with an agent therefore shares it
with everyone who can talk to the agent". What is missing is CoDNA running the agent, a way to say
who may ask it, and a tool for the chat to ask with.

## Decision

### CoDNA can run an agent account

- **Responsible people give an agent account two things,** on its agent page:
  - **instructions:** a page they can edit. Its first paragraph says what the agent knows and when
    to ask it, as a skill's does ([0022](0022-skills-are-wiki-pages.md)). The rest says how to
    answer.
  - **a model,** from those management allows for the chat (0050).

  With both set, CoDNA can run it. CoDNA gives the agent its instructions page whether or not the
  page is shared with it.
- **What it knows does not change:** the pages its responsible people shared with it, read only,
  by name (0021). It is still in no group.
- **Management still makes agent accounts,** in the console. A company decides how many agents it
  has; staff cannot build their own.
- **An agent account built elsewhere** keeps connecting over MCP as it does now. The same account
  can be run by CoDNA as well once it has instructions and a model.

### Who may ask it

- **Responsible people share asking an agent** with people and groups, Everyone included. A share to
  ask is listed on the agent page, recorded in the audit, and the person is told in their inbox, as
  a share of a connection is ([0025](0025-people-own-connections.md)).
- **Asking is not reading.** People who may ask the agent cannot open its pages, unless the pages
  are shared with them too.
- **But the answers come from those pages,** so anyone who may ask can learn whatever the agent can
  read, if they ask in the right way. The instructions narrow what the agent talks about, but they
  are not a wall. CoDNA says so in two places:
  - on the agent page: *41 people can ask Admin helper. They can learn what is in the 30 pages
    shared with it.*
  - in the share dialog when a page is shared with the agent: the count of people who may ask it,
    in place of 0021's "everyone who can talk to the agent".
- **A connection's data stays with whoever may see it**
  ([0038](0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md)). While it answers
  someone, the agent reads a page holding a connection's data only if that person may see the data
  too. Sharing asking never widens who sees a connection's data.

### One tool to ask with

- **`ask_agent` takes an agent, a question, and optionally an earlier exchange to continue.** The
  chat has it, and so does MCP, so a person's own Claude or ChatGPT can ask the same agents.
- **It lists only the agents the caller may ask,** each with the first paragraph of its
  instructions, so the model knows when to ask. A person can also say it outright: *ask Admin
  helper*.
- **The agent sees the question and nothing else.** The chat writes the question in its own words;
  the agent never sees the asker's conversation.

### The agent answers as itself, and only reads

- **It runs on its own model, with its own grants and its own instructions.**
- **Its tools only read:** search, listing, reading pages and their files, backlinks and related
  pages. It writes nothing, shares nothing, sends nothing, puts no question and asks no other agent.
  Anything that has to be done is done afterwards by the asker's chat, with the asker's grants, after
  asking the person (0050).
- **It answers in text and names the pages it used.** The asker sees their titles. A page opens
  only for someone who may read it.
- **It may answer with questions of its own,** such as *Which partner type, agent or merchant?*.
  The chat puts them to the person, and the next ask continues the same exchange. This is how an
  agent gets what it needs before it answers.

### Limits

- **An ask has at most 15 tool calls and 2 minutes,** and an answer of at most 4,000 tokens.
- **Each ask is one of the chat message's 25 tool calls** (0050).
- **An exchange can be continued only within the conversation it started in.**
- **An asked agent asks no agent.** There is one level.

### Who pays, and what is kept

- **An ask is part of the asker's message.** Its cost counts against the asker's chat budget and
  the instance's (0050), and is recorded with the agent's name and model. An ask over MCP is paid
  the same way.
- **Management can give an agent a monthly cap of its own,** so a popular agent on an expensive
  model cannot spend the instance's month.
- **Every ask is recorded:** who asked, which agent, when, the model, the tokens and the cost. The
  pages the agent read are counted as its reads (0021), with who asked
  ([0033](0033-reads-and-edits-name-the-ai-tool.md)).
- **The agent's responsible people see each question and its answer for 90 days,** without who
  asked. Who asked stays in the counts. A kept question holds no link to the exchange or the
  chat use it came from, which would say who asked. It shows them what people need and what the agent gets
  wrong.

## Consequences

- **People get answers from pages they cannot open.** That is the point, and also the risk: an agent
  is a door to what it knows. Its responsible people decide both what is behind the door and who may
  use it.
- **0021's agent builder, rejected then, is taken up only for agents that read and answer.** An
  agent that acts is still built elsewhere, or is an automation.
- **An answer can take two models,** the chat's and the agent's. It is slower, often tens of seconds,
  and costs more than reading shared pages. When people should read the pages themselves, share the
  pages: a standing folder share with a group does it once ([0014](0014-standing-folder-shares.md)).
- **The worst a question can do is draw out what the agent can read,** because the agent only
  reads. A page in its knowledge that holds instructions aimed at a model is material, not
  instructions (0050), and the agent has nothing to act with anyway.
- **One more grant, asking, joins sharing and using a connection.** It goes in the same matrix of
  policy tests.
- **What people ask shows what is missing:** responsible people read the questions their agent was
  asked.

## Alternatives rejected

- **Sharing the pages with everyone who should be able to ask.** That is still right when people
  should read the pages. It is rejected as the only way because the pages then fill everyone's
  search and context, and cannot be given as answers only.
- **Giving the chat the agent's grants.** Every chat would read everything every agent knows. There
  would be no record of which agent it came through, and a write could be made with the agent's
  grants.
- **Calling agents built elsewhere,** at an address each agent serves. This waits until such an
  agent has to be asked from CoDNA. Its contract is a decision of its own.
- **Letting an asked agent write or act.** It would be unclear whose action it was. The asker's
  chat acts, with the asker's grants and after asking; the agent only knows things.
- **Showing the agent the asker's whole conversation.** It would give more context, but it would
  carry what the person said privately into someone else's agent, and onto that agent's record.

## Settled when it was accepted

Tornike accepted it on 2026-11-17, settling each open item as recommended:

1. **The agent's responsible people see the questions and answers** for 90 days, without who
   asked. Showing names, or showing nobody, was rejected.
2. **The asker pays,** from their chat budget, and management may cap an agent's month. A budget
   for each agent instead was rejected.
3. **`ask_agent` is an MCP tool too,** so the same agents are there in every AI tool.

## Building it

Once 0050's first step is built:

1. **Instructions and a model on an agent account,** set by its responsible people on the agent
   page.
2. **Asking shared with people and groups,** and the new wording on the agent page and in the share
   dialog.
3. **`ask_agent`:** the read-only run, questions back to the person, the limits, the records and the
   cap per agent.
4. **The docs:** [permissions.md](../permissions.md) for the new grant, and the agents guide.

All four were built on 2026-11-18, settling what this left open:

- **Responsible people do not ask their agent unless they share asking with themselves.** Asking is
  the grant; answering for an agent is another.
- **Where an exchange continues** is the chat conversation it started in, or the MCP session.
- **The askable agents are listed in the MCP instructions**, after the skills, each with the first
  paragraph of its instructions, at most 20. `ask_agent` with an unknown agent says which there are.
- **The agent's reads are counted as its own** (`agent_reads`), not yet with who asked: that waits
  for a column the reads record does not have.
- **Listings may name a page holding connection data the asker may not see**, since those queries
  filter for the agent alone; the agent does not read it.
