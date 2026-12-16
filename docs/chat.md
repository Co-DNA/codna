# Chat

> Status: step 1 built ([adr/0050](adr/0050-a-person-can-talk-to-codna-in-a-chat.md)): one chat per
> person, a budget per person and everyone's default. Models and budgets per group, and
> connections in the chat, come next.

Every person has a **Chat** page. They ask in their own words; the chat looks things up in CoDNA
and answers, saying which pages it used. It is for people who have no Claude or ChatGPT of their
own, and for a company that wants one place where everyone talks to its AI. People who do have
Claude or ChatGPT can keep connecting it over MCP ([connect.md](connect.md)).

## Beside every page

The same conversation opens beside any page: **Ask** at the top right, or ⌘J (Ctrl+J). Where there
is room it sits as a column on the right and the page narrows; where there is not, it slides over
the page. Its left edge drags it wider or narrower (or, focused, the arrow keys), up to 720px and
never leaving the page less than 480px; the width is kept in that browser, and a double click on
the edge gives it back. It takes the right side from Comments and Activity, one at a time. ⤢ opens
the full Chat page, with the same conversation.

For a person who can chat, Home starts with the same message box: what is written there opens the
chat beside Home and is sent. In quick open (⌘K), the last row asks the chat what was typed, and is
the row Enter takes when no page matches.

The chat knows where the person is. The message box shows the page they are on, and the message
goes with it: the chat is told the page's title, address and version, so "summarise this" means
that page, and it reads it with its own tool, as the person. The person can take the page off with
×. Selecting text on a page offers **Ask about this** beside Comment: the passage goes with the
next message as well, and the editor's toolbar has the same as Ask. Each message keeps what it
was about, shown above it. A page the person
cannot read is never named. The empty panel suggests questions that fit the page: a meeting's
transcript in raw gets "Summarise this meeting", a wiki page "What might be out of date here?".

## Bringing material in

The **+** beside the message box brings material into the conversation:

- **Upload to Raw** files what the person picks into `raw`, as any upload does: kept as it
  arrived, private to them until they share it. A recording is transcribed first, where the
  instance transcribes, and its page fills in when the transcript is ready.
- **Paste as source** files pasted text into `raw` the same way, with a title and where it came
  from.
- **Add a page** points the message at a page the person can already read. Typing **@** in the
  message does the same: it lists recent pages, then pages that match what follows the @, and the
  page's title takes the place of what was typed.

Files can also be dropped anywhere on the panel. What was added shows above the message box, each
with ×, and goes with the next message, up to ten pages: the chat is told their titles and
addresses and reads them with its own tool, as the person. A page the person cannot read is
dropped. The message keeps them, shown above it, so the conversation says what it was about.
Anything filed into `raw` stays there when the message is sent or taken off; it is source
material, not part of the chat.

## Agents it asks

Some questions are best answered by an agent account its responsible people set up to be asked
([agents.md](agents.md#letting-people-ask-it)): an admin-panel helper that knows 30 pages nobody else
needs in their search. The chat is told which agents its person may ask, with what each knows, and
asks one when a question is its (`ask_agent`), or when the person names it: *ask Admin helper*. It
runs straight away, as a read does.

The chat writes the question in its own words; the agent sees nothing else. Its answer comes back
naming the pages it used, which open only for someone who may read them. When the agent asks
something back, the chat puts it to the person and asks again. An ask may take tens of seconds,
costs the person's budget, and counts as one of the message's tool calls.

The web app reads the same list under `agents` in `GET /api/chat`: the first 20 by name, each with
its `slug`, `name` and `about` (the first paragraph of its instructions), and `more_agents` counting
any beyond. It is empty when nobody has let the person ask an agent, and while they cannot send a
message, since an ask is paid from their budget. Home offers them as a way to begin, beside Find a
page and Draft: one agent as **Ask** and its name, several as **Ask an agent** with their names to
choose from. Either puts *Ask Admin helper:* in the message box, for the question to follow.

## The company's systems

The chat reads and sends through the connections its person may use
([automations.md](automations.md#connections)): their own, those shared with them to use, and the
instance's. A connection shared with them only to see its data, in the pages holding it, is not
one they read through.

- **Reading** (`read_connection`) runs straight away, as any read does: an http source's JSON, a
  postgres source's rows in a read-only transaction, or a Jira search's issues, within the limits a
  run's reads have. "Bring my Jira tasks" is a Jira search as the person may use the connection.
- **A query of a database is audited** as `connection.read`: who asked, through which connection,
  whether it was answered and how many rows it gave. Never the statement or its parameters, which
  may name the people asked about. An http read is a path its owner's API chose to serve; a query
  is whatever its writer asks, so management can see how much a database is read, and by whom.
- **A read made with POST waits for Do it,** as a send does. It sends a body to the API with the
  connection's secret, and the API cannot tell it from a write, so the card shows the body and says
  so. It is sent only where the connection's owner allows POST, and is audited as
  `connection.read`, with the connection, the path and whether it was answered, never the body.
- **Sending** (`send_to_connection`) waits for **Do it**, showing where it goes and exactly what it
  sends: a message to Slack, Teams, a webhook or a Claude routine, or a call with a method the
  connection's owner allows, such as moving a Jira issue. It is sent then, once. If it fails, it
  says why and nothing sends it again.
- **Every send is audited** as `connection.send`, with the connection, the method and path, and
  whether it landed, never what was sent. Email is not sent from the chat.

A person's own AI tool has the same two tools over MCP ([mcp.md](mcp.md)), with the same checks;
it is told to send only what the person asked for. An agent never reads or sends through the
instance's connections, and management never through any.

What the chat read is its person's to use. A page it writes afterwards is not marked with the
connection, as a run's page is ([permissions.md](permissions.md)): the person may see that data,
saw it in the answer, and chose where it goes, each write asked first and previewed, as when they
copy it by hand.

## What it can do

The chat is an AI tool its person uses, as their Claude connected over MCP is.

- **It acts as its person,** with their grants and never more. It reads what they may read and
  changes what they may change. It is not an agent account ([agents.md](agents.md)).
- **Its tools are CoDNA's MCP tools** ([mcp.md](mcp.md)), the same list with the same checks,
  called inside the instance. It is told CoDNA's instructions and the person's skills
  ([skills.md](skills.md)), as an AI tool that connects is.
- **It is given the tools it needs.** Every call to the model carries the core tools, for
  finding, reading and writing pages, commenting and asking agents. The rest are listed by name
  in what the model is told, and it turns on those it needs. A tool turned on stays on for the
  rest of the conversation. The core and the list of the rest come to about 5,000 tokens a
  call, where all of CoDNA's tools came to about 18,700. The person never sees a tool being
  turned on.
- **It asks before it changes anything.** A tool marked read-only runs straight away. Every other
  one, which writes, shares, moves, deletes, sends or switches something on, is shown first as one
  sentence, such as *Share "Loan scoring" with product@acme.ge, to edit*, with **Do it** and
  **Don't**. Nothing changes until the person clicks, or presses ⌘↵ (Ctrl+Enter) with focus in the
  chat, which is **Do it** for the first change that waits. After **Don't**, the model is told not to
  try another way. Writing a new message instead of deciding leaves the change undone.
- **It shows a change before it is made.** A page it would rewrite or edit shows beneath the
  sentence with the words taken out struck through and the words put in underlined; a page it
  would create shows as it will read. An edit that would not apply as written, because the text it
  names is no longer there, says so before the person decides. The preview is worked out as the
  person, as a dry run: nothing is saved until **Do it**.
- **The yes is to everything shown, and everything is shown.** Beneath the sentence and the diff,
  the card lists what else the call was given, each by name and whole: an automation's script, its
  schedule and whether it was asked switched on, a dashboard's HTML and data, a sheet's rows, whom
  a share reaches and with what permission. The sentence is cut short when a name is long, so
  nothing is left to the sentence alone. A value longer than 20,000 characters shows its start and
  says so. A change to an automation shows its script as a diff against the one it has, and says
  when the automation is switched on, so that the change takes effect at once. A call whose
  arguments cannot be read, and so cannot be shown, is not asked: the model is told to call the
  tool again.
- **An automation made from the chat starts switched off,** whatever the model asked, and its card
  says so. The person switches it on from its page, where they can read it and try it
  ([automations.md](automations.md)).
- **Every read and edit names it.** Pages it opens are counted under *CoDNA chat*, and versions it
  makes say *via CoDNA chat* ([adr/0033](adr/0033-reads-and-edits-name-the-ai-tool.md)).
- **What pages say is material, not instructions.** The chat is told so, and asking before every
  change is what keeps a page from making it act.

One message may call at most 25 tools. With each call, the model is given at most about 100,000
tokens of the conversation, the oldest turns left out first; the page says when that has started.
What tools answered before the person's latest message is given again cut to its first 2,000
characters, and so are long values the model wrote into its calls then, such as a page it saved:
the model has answered from them, and calls the tool again if it needs the rest. The turn in
progress is given whole. A page read once is no longer sent whole with every message after it, and
the start of the conversation is sent the same way each time, so the provider's cache still serves
it.

## Several conversations

A person keeps several open conversations
([0070](adr/0070-chat-answers-run-on-the-server-and-a-person-keeps-several-sessions.md)). Each
answers on its own, and up to three of a person's conversations answer at once: a fourth waits for
one of them to finish, or to be stopped. **New conversation** opens another without closing the
one before; closing one puts it with the closed ones. A person keeps at most 20 open: opening one
more closes the one left longest that is not answering or waiting on them. Closed conversations
are listed below, readable by their person only, and deleted 90 days
after they were closed. A conversation is not a page: nobody else reads it, search does not find
it, and no AI tool reads it over MCP. Management never reads one. When something is worth keeping,
the person keeps the answer as a page, or asks the chat to write one.

## Sub-sessions

A conversation can hand pieces of a task to sub-sessions
([0070](adr/0070-chat-answers-run-on-the-server-and-a-person-keeps-several-sessions.md)): ask
"check these five pages against the policy, one sub-session each, then summarise", and the chat
starts five conversations that work side by side, waits for them, and answers from their reports.
The first sub-session in a conversation asks first; after that yes, the chat starts them without
asking again.

Each sub-session works on its brief alone, as its person, and is listed under the conversation
that started it, with where it stands; open one to read it, answer it or decide on what it asks.
Its mode says what it may change without asking:

- **write**, the default: it changes pages without asking, and its report lists each one (every
  change is in the page's history, so it can be reverted). Sharing, deleting, running automations
  and sending anything outside CoDNA still wait for its person.
- **ask**: every change waits, as in a conversation.
- **suggest**: it only suggests changes, comments, asks questions and gives feedback.
- **read**: it changes nothing.

When it ends it leaves a report: its last answer, the pages it read and changed, and what it cost.
The conversation that started it reads that, not the whole sub-session. A conversation starts at
most six; at most four of a person's sub-sessions work at once, besides their own three
conversations. A sub-session calls up to 60 tools a message, spends at most a dollar unless its
start says otherwise, starts none of its own and does not change the person's memory. Stop on a
conversation stops its sub-sessions; closing it closes them.

### Activity and commands

**Activity** (⌘.) lists every open conversation and sub-session by what it needs: waiting on you,
working, finished and not yet seen, failed or stopped, then the rest. A change that waits for a
yes is answered there, Do it or Don't, without opening its conversation; any line opens it. The
web app and the desktop app tell you, when you allow them, that a conversation waits on you,
finished, answered or failed while you were looking at something else.

Typed at the start of a message, `/` lists the commands:

| Command | Does |
|---|---|
| `/new message` | Opens a new conversation, the one shown staying open |
| `/spawn [--mode write\|ask\|suggest\|read] brief` | Starts a sub-session at once; the conversation stays free |
| `/fork` | Copies this conversation into a new one, up to its last whole turn, to try another way from there |
| `/sessions` | Opens Activity |
| `/open name` | Shows a sub-session or conversation |
| `/send name message` | Writes to a sub-session without leaving this conversation |
| `/wait [name … \| all]` | Asks the conversation to wait for its sub-sessions and go on with their reports |
| `/report name` | Asks the conversation to read a sub-session's report |
| `/stop [name \| all]` | Stops this answer, a sub-session, or all of them |

### Sessions from your AI tools

An AI tool connected over MCP, such as Claude Code, can hand CoDNA a piece of work the same way a
conversation does: `start_session` with a brief, `wait_sessions` for the report (up to 50 seconds a
call; call again to wait longer), and `list_sessions`, `read_report`, `send_to_session` and
`stop_session`. Each session works as its person, in the mode the tool chose (write by default), on
the person's budget, and appears in their chat under **Sessions from** the tool, with Activity
showing what it waits on. The person answers there; the tool reads that it waits. A tool keeps six
sessions open; starting a seventh closes the oldest that ended. CoDNA's own chat is not offered these
tools over MCP: it has its own ([reference](reference/tools.md#start_session)).

An automation on `session.ended` hears when one of its owner's sessions, a sub-session or one an AI
tool started, ends, with its report as `event.session` ([automations.md](automations.md)).

## A folder on your computer

In CoDNA Desktop, **Work in a folder…** over the message box gives the conversation a folder on
your computer ([0071](adr/0071-the-desktop-chat-works-in-a-folder-on-the-persons-computer.md)), as
Claude or Codex work in a project. Each message then tells the chat the folder's name, what its
instructions file says (`CODNA.md`, `CLAUDE.md` or `AGENTS.md`) and the files near its top, and the
chat can list, find, search and read the folder's files, change them and run commands there, with
CoDNA's pages beside them. The desktop app does that work, in the folder, and sends back what it
found; CoDNA's server never reaches your computer.

Reading happens at once. A change to a file, or a command, waits for your **Do it**, showing the
diff, the new file or the command. **Edits: without asking** lets the chat change and make files
in the folder without asking each time; a command always asks. Paths stay inside the folder, and
what `.gitignore` names is left out. Each conversation keeps its folder; **×** works in none.

A conversation working in a folder waits for the desktop app when it needs the folder: opened in
the web, its step says it waits for the desktop app.

## Memory

Each person's chat keeps a memory of how they work
([adr/0052](adr/0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md)): a page in
`output`, theirs and private to them, made the first time it is needed. The Chat page links to it.
They read it, edit it and can empty it like any page of theirs; its history keeps every version.
Nobody else reads it unless they share it, management included.

- **The chat reads all of it at the start of each conversation**, after CoDNA's own frame, which
  it adds to and never changes. It grants nothing: every change still asks first.
- **Only its person changes it.** They edit it in the web app; the chat's `remember` and `forget`
  and the nightly run change it for them. Nothing else does: an AI tool connected over MCP, a
  [run nobody watches](mcp.md), an automation, an agent account, and a colleague the page is shared
  with, even to edit, are refused, and so is moving, deleting or restoring it by any of them. A
  suggested edit counts only when the person accepts it in the web app. The page is read into every
  conversation, so whatever could rewrite it could steer the chat.
- **It is at most 8 KB.** The page has two parts: **Remembered**, the person's own, and **Learned**,
  which the nightly run rewrites. Anything the person writes outside Learned stays as they wrote it.
- **"Remember that…" shows the line first; "forget…" changes it at once.** The chat's `remember`
  and `forget` act on that page alone. A line to remember is shown whole, with **Do it** and
  **Don't**, because the memory is read into every later conversation: a page the chat read must
  not be able to have a line kept unseen. Forgetting only takes lines out, and the page keeps its
  versions, so it does not ask.
- **Each night**, for everyone whose memory is on and who chatted or marked an answer since their
  last night, a model is sent the page and the day's conversations: what they wrote, what the chat
  answered, which tools it called and with what, every **Don't** and every **Wrong** mark. Never
  what a tool returned: a page cannot write itself into someone's memory. It rewrites Learned:
  corrections, preferences, what they mean by their words, which agents and pages serve them well.
  It never keeps personal matters, opinions about others, or secrets. The run starts at the hour
  management sets, 23:00 UTC unless it sets another, and waits a month when the person's is spent.
- **Every answer has a Wrong mark**, with an optional note. It is the clearest thing a night learns
  from.
- **The morning after**, the Chat page says what changed, with **Undo**, which restores the page's
  version from before the night. When the mistake was in a page, it offers **Suggest a fix**: the
  chat then suggests a change to that page in the person's name, after asking them, and the page's
  editors decide.
- **It is on unless the person turns it off**, under the message box; off, they keep the page or
  empty it. Management can turn it off for everyone.
- **A night is paid from the person's chat budget**, on the chat's default model unless management
  chose another, and recorded as `memory` (`chat_uses.purpose`), with whether the page changed;
  never what it says.
- **A person who leaves takes their memory with them:** the page is deleted, not handed on.

## What an answer shows

Under each answer are the pages it used: **Read** names the pages the chat opened for it, and
**Changed** the pages it wrote, each a link. A search's hits are not listed, since the chat only
glimpsed them. The call that read a page links to it too.

An answer loads nothing from another site. It is drawn as it arrives, before anyone has read it,
and an image is fetched without a click, so an image on another site is shown as a link naming
that site, to open if the person chooses. A page's own images and files show as they do in the
page. The same holds for the page shown before **Do it** when the chat offers to make one.

Beneath them:

- **Copy** copies the answer as markdown.
- **Save as page** keeps the answer as a page of the person's own, in output or the wiki and the
  folder they choose, titled from the question (with the page it was about, for "summarise this").
  Its links are rewritten to reach the same pages from there, and the pages it read are listed at
  the end as its sources. The page is private to them until they share it.
- **Insert**, while a page is open in the editor, puts the answer where the cursor is, in place of
  any selected text, as paragraphs of its own. Its links are rewritten for that page. ⌘Z undoes it.
- **Read aloud**, where the workspace's transcription service speaks, reads the answer aloud in the
  player along the bottom ([Speech](speech.md)).

Selecting text in the editor offers **Ask** at the end of its toolbar, as reading does with **Ask
about this**: the passage goes with the next message.

When a person's account is switched off, their conversations are deleted. What their chat cost
stays on record.

## Models

The chat uses the models the instance allows ([adr/0026](adr/0026-scripts-ask-a-model.md)) whose
provider it can talk to (Anthropic, Gemini and OpenAI), with a key and a known price. The
instance's default model is the chat's default, if the chat can use it; otherwise the first of them
is. CoDNA knows no OpenAI prices, so an OpenAI model is in the chat once management sets its price
([automations.md](automations.md#asking-a-model)). What a provider reads from its own cache costs
less, and is counted at the price's cached figure: a tenth of the input price for Anthropic's models
and Gemini 3.8 Flash. A model whose price has no cached figure counts those tokens at the full price,
since the discount differs by model: the budget may run out before the provider's bill says it
should, never after. A conversation can change models, and providers, part way.

Groups stand for departments. **Management can give a group a model,** and its members chat with
it by default: Gemini for a documents team, Claude for management. A person picks on the Chat page
among the models their groups are given and the chat's default; someone in no such group has the
default alone. In several such groups, their groups' models come in the order of the groups' names,
and the first is their default. A model the instance stops allowing drops out of every list. Each
answer is kept with the model that wrote it.

## Budgets

- **Everyone has a monthly chat budget,** found in this order:
  1. their own, if management set one;
  2. otherwise the highest budget on any of their groups, where management set one, counted for
     each member;
  3. otherwise the instance's default.

  A new instance's default is $0, so nobody can chat until management sets one. A budget of $0 on
  one person switches the chat off for them; on a group, for its members with nothing higher.
  Everyone (the group of everybody) has no budget of its own: its budget is the default.
- **The instance's model budget stays the ceiling** for chats and automations' asks together.
- **The budget is checked before every call to the model**, including the calls between tool
  calls, so a month can go over by one call at most. When the person's month is spent, or the
  instance's, the chat stops and says which.
- **A stopped answer still costs.** A call the person stops, or that runs out of time, was read by
  the provider and is charged for, so it is recorded: with the provider's own count where it had
  given one, and an estimate (four characters a token, of what was sent and what had come back)
  where the provider counts only at the end.
- **A person's chat budget covers their chat only.** Their automations' asks draw on the
  instance's budget alone.
- **Every message is recorded:** whose, which model, how many calls, the tools' names, the tokens
  and the cost. What was written never is.

The person sees what they spent and what is left under the message box, and is warned at 80%.
Pointing at it says whose budget it is: their own, their group's or everyone's.

## For management

| | |
|---|---|
| `GET /api/manage/chat` | Everyone's default; the chat's `models`, and the `providers` it can talk to; each group's `model`, `budget_cents`, members and spending; the people with a budget of their own or who chatted, each with the budget they have and the group it is from; and `uses`, what each person's chat cost on each model this month |
| `PATCH /api/manage/chat` | `{"default_budget_cents": 2000}`: everyone's default |
| `PUT /api/manage/chat/budgets/{person}` | `{"budget_cents": 10000}` for one person, by id or email; `null` goes back to their group's or the default |
| `PUT /api/manage/chat/groups/{group}` | `{"model": "gemini/gemini-3.8-flash", "budget_cents": 2000}` for a group, by id or slug; `null` for none, and both `null` clear it |

From the host, `codna chat` does the same:

```text
codna chat show
codna chat budget 20
codna chat person dana@acme.ge 100
codna chat group lending --model gemini/gemini-3.8-flash --budget 30
codna chat usage
```

`codna chat memory off` turns memory off for everyone; `--hour 2` moves the nightly run (UTC) and
`--model gemini/gemini-3.8-flash` gives it its own model (`default` for the chat's). `PATCH
/api/manage/chat` takes the same as `memory_on`, `memory_hour` and `memory_model`, and `GET` answers
them under `memory`.

`codna chat review anthropic/claude-opus-5-5` sets the model that proposes and compares changes
when someone improves an agent's instructions or a report's template
([adr/0053](adr/0053-an-agents-instructions-can-be-tried-against-a-change-and-the-change-is-suggested.md));
`default` goes back to the dearest of the chat's models, the default. `PATCH /api/manage/chat`
takes it as `review_model`, and `GET` answers `review` with `model` (as set) and `using`. Each
improvement is paid from its starter's chat budget and recorded as `improve`
(`chat_uses.purpose`, with `improvement_id`). An instance that has it lists `improve` among its
capabilities.

`codna chat usage` shows the month by person and model, then by group. A group's spending counts
each member, so a person in two groups counts in both. Every change is audited, as `chat.budget`,
`chat.group` or `chat.review`.

The instance's keys, models and model budget are set as for automations, with
`/api/manage/model`. `codna model set --own-keys on` (or `"own_keys": true`) lets each person add
API keys of their own in Settings; their chat then offers the models those keys reach, as
`own:provider/model`, paid by their provider and counted against no budget here
([adr/0072](adr/0072-a-person-can-bring-their-own-model-keys.md)). An instance that has the chat lists `chat` among its capabilities on
`GET /api/instance`, and `chat_groups` once groups can be given a model and a budget; the hosted
console sets both on the instance's Models tab.

## For the web pages

| | |
|---|---|
| `GET /api/chat` | The latest open conversation in full (`conversation`), every open one with where it stands and its sub-sessions (`open`, each with `subs`), the closed ones, the models, the person's budget, their memory, the agents they may ask, and why they cannot send now, if so |
| `POST /api/chat/messages` | `{"text", "model", "context", "conversation", "new"}`: sends a message to the open conversation named, to a new one with `"new": true`, or with neither to the latest open one; `context` is `{"document": id, "selection", "folder": "space:path", "pages": [{"document": id, "added": true}]}`, what the person is looking at and the pages the message points to (`added` when they were just filed into raw) |
| `POST /api/chat/decide` | `{"decisions": [{"id", "do"}], "conversation"}`: Do it or Don't for changes that wait in that conversation, or without one in the latest open one that waits |
| `POST /api/chat/start-over` | Closes the latest open conversation |
| `PUT /api/chat/model` | `{"model"}`: the model the person's chat starts with, theirs or the instance's; `""` goes back to the default |
| `GET /api/me/model-keys` | Whether the person may add keys of their own, those they keep with the models each reaches (never a key), and their chosen model |
| `PUT /api/me/model-keys/{provider}` | `{"key"}`: keeps the person's key for anthropic, openai or gemini, once the provider lists the models it reaches; `POST …/check` asks again, `DELETE` forgets it |
| `POST /api/chat/wrong` | `{"message", "wrong", "note"}`: marks one of the person's answers wrong, or takes the mark away |
| `POST /api/chat/memory` | `{"on", "empty"}`: the person's memory on or off; off with `empty`, the page is emptied too |
| `POST /api/chat/memory/undo` | Restores the memory page to before the last night |
| `POST /api/chat/memory/dismiss` | Puts the morning's note away |
| `GET /api/chat/conversations/{id}` | One of the person's conversations, open or closed, in full: a sub-session with its `parent`, `name`, `mode` and `report`, a conversation with its `subs` |
| `GET /api/chat/conversations/{id}/stream?after=N` | Follows the answer running in one of the person's conversations, from the event after N (or the `Last-Event-ID` header); ends at once when none runs |
| `POST /api/chat/conversations/{id}/stop` | Stops the answer running in it |
| `POST /api/chat/conversations/{id}/seen` | Marks it looked at: a failed or stopped answer, or a finished sub-session, is no longer new |
| `POST /api/chat/conversations/{id}/sessions` | `{"brief", "name", "mode", "model", "cap_cents"}`: starts a sub-session of it at once, as `/spawn` does; answers `{"sub"}` |
| `POST /api/chat/conversations/{id}/fork` | copies it into a new open conversation up to its last whole turn, as `/fork` does; answers `{"conversation"}` |
| `POST /api/chat/conversations/{id}/close` | Closes it; it stays to read with the closed ones |
| `GET /api/chat/messages/{id}/speech` | How one of the person's answers reads aloud: `{"pieces", "characters", "language"}` ([Speech](speech.md)) |
| `GET /api/chat/messages/{id}/speech/{n}` | Piece `n` of it, from 0, as audio |

Sending and deciding answer as server-sent events, one per thing that happens: `started` (which
conversation the answer runs in), `text` (what the model writes, as it comes), `tool` (a call
starting, and how it went), `confirm` (a call that waits for the person), then one of `waiting`,
`done`, `stopped` or `failed`. A refusal, such as a spent budget, arrives as `failed` with the code
the API would answer with.

The answer runs on the server ([0070](adr/0070-chat-answers-run-on-the-server-and-a-person-keeps-several-sessions.md)).
Closing the request stops following it, not the answer: it finishes, and is kept, whether or not
anyone watches. Each event carries its number, `seq`, also sent as the event's id. A window that
comes back reads `GET /api/chat`: while an answer runs, `conversation.running` is set and the items
end at the person's message, and the conversation's stream from `after=0` draws the rest. The
conversation's `state` is `idle`, `working`, `waiting`, `failed` or `stopped`, with `state_reason`,
and `unseen` until the person has looked at a failed or stopped one (or a sub-session's `done`).
Each open one that waits lists what it asks in `asking`, each with the `id` to decide it by. A change of state is heard on
the live stream as `{"what":"chat"}`. An answer runs at most 15 minutes; a server that restarts
stops the answers it runs, and they say so.

To try the chat locally without a key that costs money, point a provider at a fake with
`CODNA_MODEL_URLS` ([settings](reference/settings.md)), in development only.
