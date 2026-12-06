# Agents

An agent your team runs for other people, such as a support bot, an onboarding guide or an
assistant in a channel, can use CoDNA as what it knows. It is not anybody's assistant, so it does
not sign in as a person. It is a member of your CoDNA in its own right, an **agent account**, and
it knows what the people responsible for it share with it.

In the web UI these are **agent accounts**, and **Agents** are automations that ask a model to
write a page ([automations.md](automations.md#agents)). `agent:<slug>` keeps its name.

You build the agent wherever you like, with any model and any framework that speaks MCP. CoDNA
only answers its questions. The decision is [adr/0021](adr/0021-agents-are-members.md).

## What an agent can do

- **Read what it was given.** It searches and reads the pages shared with it, and nothing else:
  not what is shared with Everyone, not what is shared with a group, not anyone's private pages.
  It is in no group.
- **Write its own notes.** It can create pages in `output`, and change and move them there. They
  are private to it until one of its responsible people shares them.
- **Follow your skills.** When it connects, it is told about the [skills](skills.md) shared with
  it, the pages in `wiki/skills` that say how your team does a task.
- **Suggest changes.** It cannot edit a page it was given, but it can suggest a change to one, with
  its reason. The page's editors see the change and accept or reject it ([adr/0024](adr/0024-suggested-edits.md)).
- **Say whether a page helped.** After using a page, `page_feedback` says it helped, or fell short
  and what was missing. Its verdicts are named as the agent's ([adr/0057](adr/0057-an-ai-tool-says-whether-a-page-helped.md)).
- **Say what it could not find.** `report_gap` names a missing topic and the folder it belongs in;
  `list_gaps` and `close_gap` let it see the gaps in folders it reads and say which page answers one
  ([gaps.md](gaps.md)).
- **Mark a wiki page outdated.** When it finds a page it was given is wrong, `check_document` marks
  it outdated with what is wrong, and the page's owner is told. It never marks one checked
  ([checks.md](checks.md)).
- **Nothing else.** It cannot share, delete, ingest into `raw`, run automations or propose links.
  Its MCP tool list shows only what it may use.

Whoever talks to the agent can get from it anything it was given. Share with an agent what you
would show everyone who can reach it.

## Who decides what it knows

Each agent has **responsible people**, named by whoever runs your CoDNA. Only they can share with
it, and only to read. They can share any page they can edit, a folder of their own, or everything
with a tag. Anyone else who wants a page in the agent's knowledge asks one of them. Being made
responsible for an agent, or no longer being, shows up in that person's inbox.

In the share dialog, the agent accounts you answer for are offered beside people and groups. In a request
or to your own agent, an agent is named `agent:<slug>`, for example `agent:support-bot`.

## Answering for an agent

The agents you answer for are under **Agent accounts you answer for**, in the account menu. Each has
a page showing:

- **What it knows**: every page shared with it, who shared it and when. Any of its responsible
  people can take a page out, whoever shared it.
- **What it wrote**: its notes and drafts. You stand in for it as their creator, so you can read,
  edit, share and delete them. They stay off your own lists and search; this page is where they
  are.
- **What it read lately**: which pages it opened in the last 30 days, and how often, with its
  tool calls by count over two weeks. What it was asked over MCP is not kept: that stays with
  whoever built the agent.
- **Asking**: how CoDNA runs it for the people allowed to ask it, below.
- **Questions it puts to people**: where their answers are posted, and each question it asked, how
  it stands and whether its answer reached the agent, [below](#hearing-its-answers).
- **Who viewed as it**: its responsible people who looked through its eyes lately.

**View as** shows the knowledge base as the agent sees it: the sidebar, folders, pages and search
hold exactly what it can read. A banner says so on every page, nothing can be changed while it is
on, and **Back to my view** ends it.

## Letting people ask it

An agent account can be asked from people's chat and their own AI tools, with no code and nothing to
host ([adr/0051](adr/0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md)). Its page has an
**Asking** part, where its responsible people give it two things:

- **Instructions:** a page they can edit. Its first paragraph says what the agent knows and when to
  ask it; people's tools are told that paragraph, so they know when a question is the agent's. The
  rest says how to answer: which pages are out of date, what to say about a field being removed.
- **A model**, from those management allows the chat.

With both, CoDNA can run it. **Who may ask it** takes people and groups, Everyone included; each
person is told in their inbox. The page says how many people that is, and that they can learn what
is in the pages shared with the agent if they ask the right way: the instructions narrow what it
talks about, but they are not a wall.

When someone asks, through `ask_agent` in their chat or over MCP ([mcp.md](mcp.md)):

- **It runs on its own model, with its own grants and instructions**, and only reads: it searches,
  lists and reads the pages shared with it. It writes, shares and sends nothing; anything to be done
  is done afterwards by the asker's own chat, as them, after asking them.
- **It sees the question and nothing else**: not the asker's conversation, not who they are.
- **It answers in text and names the pages it used.** It may ask a question back; the asker's chat
  puts it to them, and the next ask continues the exchange, in the same conversation only.
- **At most 15 tool calls, two minutes, and an answer of 4,000 tokens.**
- **The asker pays**, from their chat budget ([chat.md](chat.md#budgets)), and the instance's.
  Management can cap an agent's month, in the console or with `codna agents cap <slug> 50`; once it
  is reached nobody can ask the agent until the next month.

Under **Questions it was asked**, its responsible people read each question and its answer for 90
days, never who asked. It shows what people need, and what the agent gets wrong.

### Improving its instructions

**Improve the instructions…** tries a change to the instructions on past questions before anyone
else sees it ([adr/0053](adr/0053-an-agents-instructions-can-be-tried-against-a-change-and-the-change-is-suggested.md)).
Someone responsible for the agent who can edit its instructions page starts it, and says, if they
like, what is wrong in a line or two. It is tried on at most five questions: those it was asked
lately, questions they add, or questions kept from last time. A question can carry what a good
answer says, which is then checked for.

One round, in four steps, each run read-only, as every ask is:

1. Each question runs with the instructions as they are.
2. The reviewing model proposes at most two changes, as edits to the page's text: one about how to
   answer, one about the subject. Edits that do not apply are sent back once.
3. Each question runs again with each change.
4. The reviewing model compares each answer with the one before, better, same or worse, and
   chooses a change, both, or none. A change found worse more often than better is never chosen.

It answers at once and runs on; the dialog shows how it went, and the inbox says when it is done
(`improvement.done`). What it found is:

- **a review page** in the starter's `output`, under `improvements/<agent>`: what was tried and why,
  and each question's answers side by side;
- **a suggested edit on the instructions page** ([adr/0024](adr/0024-suggested-edits.md)), made by
  the starter through Improve. The page changes only when someone who can edit it accepts.

The questions can be kept on a page beside the instructions, `<instructions>-examples`, one to a list
item, with a line beneath it that starts `A good answer says:`; the next run starts from it. The
starter's chat budget pays for every run and the reviewing model's calls, and the dialog says about
what it will cost first. The reviewing model is management's choice ([chat.md](chat.md#for-management)).
A suggestion is a guess with evidence, not a proof: runs vary, five questions are few, and one model
judging another shares its blind spots.

## Hearing its answers

An agent can put a question to people with `put_question`
([adr/0045](adr/0045-a-question-is-answered-once-and-the-answer-goes-back.md)): approve this reply,
refund this customer. They answer in CoDNA's web pages. Without anything set, the agent reads its
answers with `get_question` or `list_questions`, when it next looks.

To have it hear at once, its responsible people choose where answers are posted, under **Questions
it puts to people** on its page: a **webhook** or a **Claude routine**, one of the connections they
may use ([automations.md](automations.md#connections)). Management can choose one of the instance's
in the console or with `codna agents answers <slug> <connection>`, and `none` takes it away.

When a question it asked is answered or expires, CoDNA posts this to the connection, with the
connection's header, and tries again with the outbox's backoff when the far end fails:

```json
{
  "type": "question.answered",
  "agent": "refund-bot",
  "url": "https://acme.codna.me/questions/01a1b2c3-…",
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

`status` is `answered` or `expired`; `data` is what the agent sent with the question. A Claude
routine is given the same JSON as the text of its run. The post is a signal, and the record is
CoDNA's: before doing something weighty, the agent reads the answer back with `get_question`.

Whoever chose the connection lends it. Once they no longer answer for the agent, leave, or may no
longer use the connection, answers stop being posted: the page says why, and each question shows
that its answer was not posted. This is asked again when a waiting answer goes out, so one queued
just before is not sent either, nor one queued before the connection was changed or taken away.
Choosing a connection again starts them. Slack and Teams are not
offered here: they are for people, who hear of a question through a notice
([automations.md](automations.md#telling-people-a-question-waits)).

## Making one

**On codna.me**, the console's **Agents** tab for your instance makes the agent and its sign-in in
one step, and shows its client id and secret once.

**Self-hosted**, an agent signs in through your identity provider, like everyone else:

1. Make a confidential client there with a service account (client credentials) and no browser
   sign-in. Its access tokens must carry your MCP audience (`CODNA_OIDC_AUDIENCE`), as people's
   do.
2. Find the service account's subject: the `sub` of a token it gets.
3. On the host, make the agent and name who answers for it:

```bash
codna agents create support-bot --name "Support Bot" --subject <sub> --responsible dana@acme.com
```

`codna agents responsible`, `deactivate`, `activate` and `delete` do the rest; see
[the command line](reference/cli.md). Deactivating an agent stops it at once. Deleting it hands
what it wrote to a person you name.

## Connecting it

The agent gets a short-lived token from the identity provider with its client id and secret, and
sends it to your CoDNA's `/mcp` as a bearer token. It asks again when the token expires, after a
few minutes, or when a call is refused with 401. CoDNA never accepts a fixed key here: turning off
the client at the identity provider, or the agent in CoDNA, stops it.

A token, with curl:

```bash
curl -s https://id.codna.me/realms/acme/protocol/openid-connect/token \
  -d grant_type=client_credentials -d client_id="$CLIENT_ID" -d client_secret="$CLIENT_SECRET"
```

The same in Python, then a search through the MCP SDK:

```python
import asyncio, httpx
from mcp import ClientSession
from mcp.client.streamable_http import streamablehttp_client

TOKEN_URL = "https://id.codna.me/realms/acme/protocol/openid-connect/token"
MCP_URL = "https://acme.codna.me/mcp"

def token(client_id, client_secret):
    r = httpx.post(TOKEN_URL, data={"grant_type": "client_credentials",
                                    "client_id": client_id, "client_secret": client_secret})
    r.raise_for_status()
    return r.json()["access_token"]

async def ask(question, client_id, client_secret):
    headers = {"Authorization": "Bearer " + token(client_id, client_secret)}
    async with streamablehttp_client(MCP_URL, headers=headers) as (read, write, _):
        async with ClientSession(read, write) as session:
            await session.initialize()
            result = await session.call_tool("search", {"query": question})
            return result.content[0].text
```

Any framework that calls an MCP server over HTTP with a bearer header works the same way. On
connecting, CoDNA tells the agent what it is, what it may do and which skills it can read. Point your agent's own
instructions at answering from what it finds, citing the page, and saying so when nothing it was
given covers the question.

A Claude routine an automation starts ([automations.md](automations.md#connections)) is not an
agent member: it signs in through its owner's connector and acts as them.

To have CoDNA start your agent when something happens, and have it report back with its own pages
and suggested changes, see [Agents that report back](agents-that-report-back.md).
