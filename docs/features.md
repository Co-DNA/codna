# What CoDNA does

Every feature, what it does for the people using it, and how it comes to be on. A feature is
listed here once it is built; the page it links to says how it works.

The last column says who has to do something before a feature works:

| It says | It means |
|---|---|
| **On** | It works for everyone from the start. |
| **Each person** | Each person chooses it for themselves, or makes their own. |
| **Management** | Whoever runs the instance allows it first, for a reason the row gives. Until then it is off. |
| **Needs a service** | It needs something running beside CoDNA, such as a transcription service. |

## Connecting AI tools

| Feature | What it does | How it is on |
|---|---|---|
| [Claude, ChatGPT and other AI tools connect](connect.md) | Each person connects the AI tool they already use. It signs in as them, and searches, reads and writes exactly what they can, nothing more. Claude, ChatGPT, Claude Code, Codex and Gemini CLI connect with the address alone. | **Each person** |
| [Add to Claude, Cursor or VS Code in one step](connect.md) | Buttons on the Connect page open the tool's own dialog with the name and address filled in. | **On** |
| [A brief of where to look](mcp.md#tools) | One call tells an AI tool what the knowledge base holds, what waits on its person and what changed lately, so it starts in the right place. | **On** |
| [Skills](skills.md) | A page in the wiki's skills folder tells AI tools how the team does a task. Each tool is told which skills it is given, its person's own and those of the skill writers the instance names, and can call one by name. | **On** |
| [A plugin for Claude Code](adr/0062-a-plugin-for-claude-code-files-a-note-of-each-session.md) | Tells each coding session what CoDNA holds, and files a short note of the session when it ends, private to the person. It holds no token. | **Each person** installs it |
| [Runs nobody watches](mcp.md#runs-nobody-watches) | A schedule or routine connects at an address of its own, where it reads as its person but writes only reports and suggestions, never over what people wrote. | **On** |
| [Agent accounts](agents.md) | An agent a team runs for other people, such as a support bot, is a member in its own right and knows only what is shared with it. | **Management** makes the account |
| [Asking an agent](adr/0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md) | People ask an agent account a question, and CoDNA answers as that agent, from what it has been given. | **Management**, since it spends on a model |
| [A chat inside CoDNA](chat.md) | For people with no AI tool of their own: a chat beside every page that looks things up and says which pages it used. Answers run on the server, so closing the window does not stop one, a person keeps several conversations going at once, and a conversation can hand pieces of a task to sub-sessions that work side by side and report back. Activity (⌘.) shows them all and answers what waits; `/` commands start, open, fork, stop and wait on them. Claude Code and other AI tools can start CoDNA sessions over MCP and wait for their reports. | **Management** sets a model key, the models allowed and a budget for each person |
| [The chat works in a folder on your computer](chat.md) | In the desktop app, a conversation can work in a folder on the person's computer: it lists, searches and reads the files, and edits them or runs a command there once the person says yes. The app runs each step, and the server never reaches the computer. | **On** with the chat, in the desktop app |
| [Your own model keys](chat.md) | A person adds an API key of their own for Anthropic, OpenAI or Gemini. Their chat then offers the models it reaches, billed by their provider and counted against no budget here. | **Management** allows it (`codna model set --own-keys on`), then **each person** adds a key |
| [A chat that remembers](adr/0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md) | Each night the chat learns from a person's conversations into a memory page they own, can read and can change. | **On** with the chat; management can switch it off for everyone |

## Writing and keeping pages

| Feature | What it does | How it is on |
|---|---|---|
| [Three spaces](architecture.md) | `raw` holds source material as it arrived, `wiki` holds what the company knows, `output` holds reports and drafts. | **On** |
| [Pages are markdown, with every version kept](export.md) | A page is plain markdown. Every change is a version that can be read and restored. | **On** |
| Writing where you read | Click into a page to change it. The markdown shows only around the cursor, and someone else's save is merged in as you write. | **On** |
| [Images and PDFs in a page](files.md) | Paste or drop a file and it belongs to that page: whoever can read the page can open it, and an AI tool can look at it too. | **On** |
| [Diagrams](files.md#diagrams) | A diagram is text in the page, drawn as a picture, so people and AI tools can both change it. | **On** |
| [Sheets](dashboards.md) | A table of rows is drawn as a grid. An AI tool writes one from a spreadsheet, and reads the rows back. | **On** |
| [Dashboards](dashboards.md) | A page that draws its numbers as charts and figures, made by an AI tool and shared like any page. An automation can keep the numbers current. | **On** |
| [Comments](comments.md) | A note beside a passage, from a person or their AI tool. Comments sit beside the page, never in its text. | **On** |
| [Suggested changes](adr/0024-suggested-edits.md) | Anyone who can read a page can suggest a change to it. Someone who can edit it accepts or declines in one step. | **On** |
| [Links that survive a move](linking.md#rename-and-move) | Pages link to each other, and a link keeps working when its target moves. When a target is deleted, the people who linked to it are asked what to do. | **On** |
| [The wiki as a graph](linking.md#the-graph) | The links between the pages a person can read, drawn as a map. | **On** |
| [Read aloud](speech.md) | A page or a chat answer is read aloud. | **Needs a service**, and **management** chooses the voice |

## Finding things

| Feature | What it does | How it is on |
|---|---|---|
| [Search](search.md) | Finds pages by their words, forgiving typos, and only among what the person can read. | **On** |
| [Search by meaning](search.md#search-by-meaning) | Finds the page that says the same thing in other words, or in another language: a question in Georgian finds a page in English. | **Management**, because switching it on sends each page's text to Google's embedding model, on the instance's own key |
| Folders | A folder opens as a page of its own, and the tree of folders is beside every page. | **On** |

## Keeping knowledge true

| Feature | What it does | How it is on |
|---|---|---|
| [Checked pages](checks.md) | A person marks a wiki page checked until a date, and anyone can mark it outdated. AI tools see where each page stands, and the owner hears when a check runs out. | **On** |
| [AI tools say whether a page helped](adr/0057-an-ai-tool-says-whether-a-page-helped.md) | After using a page, an AI tool says whether it answered the question. Readers see the verdicts, counted by tool. | **On** |
| [AI tools say what they could not find](gaps.md) | When a search finds nothing that answers, the tool reports the topic. The people who read that folder see what is missing. | **On** |
| [The keeper](keeper.md) | Each night it reads a person's new source material and proposes changes to wiki pages. The person sees each proposal first, and sends it on, applies it or drops it. | **Management** allows it, then **each person** switches theirs on. It spends from their chat budget |
| [Questions](questions.md) | When work must wait for a decision, an agent or automation puts a question to the people who may answer. One of them answers once, and the answer goes back. | **On** |
| [Which AI tool read and changed a page](adr/0033-reads-and-edits-name-the-ai-tool.md) | Every page shows which AI tools read and edited it. Each person sees their own reads in full. | **On**. Naming which colleagues a tool read for is **management**'s, and off at first |

## Bringing in what already exists

| Feature | What it does | How it is on |
|---|---|---|
| [Uploads and pasted text](ingestion.md) | PDFs, Word files, web pages, spreadsheets and pasted text become pages in `raw`, with the original kept. | **On** |
| [Imports from other tools](ingestion.md#imports) | A whole export from Notion, Confluence, an Obsidian vault or Google Drive is uploaded as one file and becomes a folder of pages, with its folders and links kept. | **On** |
| [Recordings become transcripts](transcription.md) | An uploaded or recorded meeting becomes a transcript that says who spoke. | **Needs a service** |
| [Named speakers](transcription.md#naming-the-speakers) | Whoever added a recording, or someone its transcript is shared with, says who "Speaker 1" is, on the page or to their AI tool, and every line of theirs in the transcript carries the name. Where the service gives voiceprints, the voice is remembered for the one who named it, and their own later recordings name it by themselves. | **Needs a service** |
| [Online meetings](meetings.md) | People start or plan a video call from CoDNA. It is recorded one person to a track, transcribed while it goes on, and filed afterwards. | **Needs a service** |
| [Microsoft Teams recordings](adr/0041-teams-recordings-are-fetched-into-raw.md) | Recordings of Teams meetings are fetched for the people who organised them, and can be [shared with the people invited](adr/0066-a-teams-recording-is-shared-with-the-people-invited.md). Home shows a meeting's recording on its way until its page is filed. | **Management**, with an app in the company's own Microsoft tenant |

## Automations

| Feature | What it does | How it is on |
|---|---|---|
| [Automations](automations.md) | "Whenever a page is tagged runbook, share it with ops." A person asks their AI tool, which writes a short script. It runs as its owner and can never do more than they could by hand. | **Each person** makes their own |
| [On a schedule, or when another app says so](automations.md#triggers) | An automation runs when something changes in CoDNA, at set times, or when another app sends to an address CoDNA gives it. | **Each person** |
| [Connections to other services](automations.md#connections) | Slack, Jira, Microsoft Teams, Google Sheets, Microsoft 365 or any service with an API. A connection belongs to whoever made it and is shared like a page. | **Management** lets people make them |
| [Email from automations](automations.md#email) | An automation emails people in the instance. | **Management**, with a mail server set |
| [Reports written by a model](automations.md#asking-a-model) | An automation reads the data, asks a model to write the page, and the people it is for find it in CoDNA. | **Management** sets a model key, the models allowed and a monthly budget |
| [Agents that report back](agents-that-report-back.md) | CoDNA starts an agent you run elsewhere when something happens, and it writes its report back here. | **Each person**, through a connection |
| [Trying a change before making it](automations.md#improving-its-template) | A change to an agent's instructions or a report's template is tried against past work. The change is suggested, never made. | **On** where the chat is |

## Sharing and control

| Feature | What it does | How it is on |
|---|---|---|
| [Private until shared](permissions.md#who-sees-what) | A new page is seen only by whoever made it. Nothing is public by default. | **On** |
| [Sharing with people, groups and Everyone](permissions.md#groups-and-everyone) | A page or a whole folder is shared with a person, a group, or everyone in the instance. Anyone who can edit a page can share it. | **On** |
| [What else to share](permissions.md#share-suggestions) | Sharing a page offers the pages it links to, so the person it is shared with is not left with dead ends. | **On** |
| [Nobody sees everything](adr/0013-no-administrators.md) | There are no administrators. Whoever runs the instance adds people and groups, and never reads a page. | **On** |
| [Taking a reported page out of circulation](permissions.md#management) | Management can unshare or hold a page by what it knows about it, never by reading it, and every such act is recorded. | **Management** |
| [Your knowledge leaves with you](export.md) | Each person downloads what they can read as a folder of markdown files that work without CoDNA. | **On** |
| [Signing in through your own provider](adr/0012-mcp-oauth-resource-server.md) | People and their AI tools sign in through the company's identity provider, so leaving the company ends their access. | **Management** |
| [Desktop apps sign in through the browser](adr/0069-a-desktop-app-signs-in-through-the-browser.md) | A desktop app opens the person's browser, where they sign in as usual (single sign-on included) and confirm once; the app gets a session of its own. | **On** |
| [Desktop app download](adr/0069-a-desktop-app-signs-in-through-the-browser.md) | The Desktop app page, in the account menu, offers CoDNA Desktop for macOS, Windows and Linux, the visitor's own system first, and the address to sign in with. The files come from codna.me. | **On** |

## Running it

| Feature | What it does | How it is on |
|---|---|---|
| [Self-hosting in one command](adr/0065-self-hosting-is-one-command.md) | One command sets up a whole instance, sign-in included, on a laptop or on a server with a domain name. It asks once whether to register with codna.me for security notices, and sends nothing unless told yes. | Yours to run |
| [Kubernetes, or no containers at all](adr/0011-oci-containers-and-deployment.md) | The same single program runs in a cluster, or under systemd beside a database you already have. | Yours to run |
| [Rate limits](reference/settings.md#rate-limits) | One address gets so many sign-ins and requests to the open addresses a minute, and one person so many uploads and calls to a model; over it the answer says when to come back. | On, **settings** tune or switch off |
| [Run by command line or by token](permissions.md#management) | People, groups, tokens, status and what failed are managed from the server's own command, or by a console holding a management token. A monitor gets a watch token, which reads status and usage and changes nothing. | **Management** |
