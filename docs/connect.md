# Connect your AI agent

CoDNA is meant to be read through the agent you already talk to. Each person connects their own:
the agent signs in as you, and searches, reads and writes exactly what you can, nothing more.

You need two things:

- **The address.** Your CoDNA's address followed by `/mcp`, for example
  `https://acme.codna.me/mcp`. The web app's **Connect an AI agent** page shows it with a copy
  button, along with these steps for your CoDNA.
- **Your CoDNA sign-in.** The first time, the agent opens your browser; sign in as you do on the
  web, then approve the screen that asks to let it use your CoDNA knowledge base.

There is no API key or token to paste anywhere. If your agent asks for one, leave it empty: CoDNA
refuses fixed tokens here, so that an agent always acts for a person, and stops when that person
is removed.

An agent your team runs for other people, such as a support bot, connects differently: as itself,
knowing only what is shared with it. See [Agents](agents.md).

## Claude on the web, desktop and phone

1. In Claude, open **Customize → Connectors** and choose **Add custom connector**. On the
   **Connect an AI agent** page, **Add to Claude** opens that dialog with the name and the address
   filled in.
2. Name it after your organization and paste the address.
3. If Claude asks how it should identify itself (**OAuth client**), choose **Register
   automatically**.
4. Choose **Add**, then **Connect**, and sign in.
5. In a chat, turn it on under **+ → Connectors**.

A connector added once is in Claude's desktop and phone apps too.

**On a Team or Enterprise plan** an Owner adds it for everyone, under **Organization settings →
Connectors** (**Add → Custom**, then **Web**). Everyone else finds it in **Customize → Connectors**,
marked Custom, and chooses **Connect** to sign in as themselves.

## Claude Code

In a terminal:

```bash
claude mcp add --transport http codna https://acme.codna.me/mcp
```

Then, in Claude Code, run `/mcp`, choose **codna**, and sign in when your browser opens.

Your team's skills are then slash commands: type `/` and look for `/mcp__codna__…`, one for each
skill you can read ([skills.md](skills.md#picking-one-yourself)). Name the server `codna` as above,
or the commands carry the name you gave it.

### The plugin for Claude Code

Your CoDNA also serves a plugin, which connects Claude Code the same way and does two things more
([adr/0062](adr/0062-a-plugin-for-claude-code-files-a-note-of-each-session.md)):

- **Each session starts knowing your CoDNA is there,** and what its `brief` said when your last
  session ended: what you can read, what waits on you, what changed.
- **When a session ends, your own Claude files a short note of it** in `raw`, private to you:
  what was done, what was decided and why, what is left.

The **Connect an AI agent** page shows the two commands, with your address in them:

```bash
claude plugin marketplace add https://acme.codna.me/plugin/marketplace.json
```

```bash
claude plugin install codna-acme@codna-acme
```

Then, in Claude Code, run `/mcp`, choose the plugin's connection, and sign in. If you had already
added your CoDNA with `claude mcp add`, that connection keeps being used and you are signed in
already.

What to know about the notes:

- **Only sessions you worked in,** with more than one prompt or five minutes long. Scheduled
  `claude -p` runs are left alone.
- **Your own Claude writes them,** in a second run in the background after the session ends, on
  your Claude plan. It can use two of CoDNA's tools and nothing else. The transcript never leaves
  your computer; CoDNA receives the note.
- **Nothing is written when the session held nothing worth a note.**
- **A session that never ends cleanly leaves none:** a closed terminal, a computer that slept.
  `/codna-acme:log-session` writes the note at any moment.
- **To stop them,** set **Keep a note of each session** to `off` under `/plugin`. What the plugin
  did is in `capture.log`, in its folder under `~/.claude/plugins/data/`.

The plugin holds no token, and is offered where your CoDNA's address is https and your identity
provider registers agents itself.

## ChatGPT

1. In ChatGPT on the web, open **Plugins** (in the sidebar, under **Customize**) and choose
   **Add → Add custom MCP server**. In a Business, Enterprise or Edu workspace an admin may have to
   allow it first.
2. Name it after your organization and paste the address. Leave **Authentication** on **OAuth**:
   ChatGPT finds where to sign in and registers itself.
3. Tick **I understand and want to continue**, choose **Create as a plugin**, then **Connect**, and
   sign in.
4. On its page, **Try in chat** opens a chat with it switched on.

ChatGPT creates and changes pages without asking, under its default permission **Allow low-risk
tools**, and asks before a delete. **Settings → Plugins** changes that, for every plugin or for
this one. Whether it may write at all depends on the plan: on Pro it reads and writes, while OpenAI
has described writing as limited to Business, Enterprise and Edu, so on other plans it may only
read.

## Codex, and the ChatGPT desktop app

The ChatGPT desktop app includes Codex, which has its own list of servers:

1. Open **Settings → Plugins → MCPs**, then **Add** and **Connect to a custom MCP**.
2. Give it a name of letters, digits and hyphens, such as `acme-codna`. A name already in the list
   cannot be reused.
3. Choose **Streamable HTTP** and paste the address. Leave **Bearer token env var** and both kinds
   of header empty.
4. **Save**, then **Authenticate** beside it in the list, and sign in.
5. Start a **new** thread. A thread has the tools of the servers that were connected when it
   began, so one started earlier will not see CoDNA.

From a terminal, the Codex CLI does the same:

```bash
codex mcp add acme-codna --url https://acme.codna.me/mcp
```

```bash
codex mcp login acme-codna
```

Codex asks before it runs a tool that writes, unless you approve that tool for good.

### Notes of your Codex sessions

A prototype ([adr/0068](adr/0068-codex-files-a-note-of-each-session-through-the-persons-own-hooks.md)).
It gives Codex what [the plugin](#the-plugin-for-claude-code) gives Claude Code:

- **Each session starts knowing your CoDNA is there,** and what its `brief` said when your last
  session ended.
- **When a session ends, your own Codex files a short note of it** in `raw`, private to you:
  what was done, what was decided and why, what is left.

Your CoDNA does not serve it yet, and the **Connect an AI agent** page does not show it. For now
it is set up by hand in the Codex CLI, from a copy of CoDNA's repository:

1. Connect Codex and sign in, with the two commands above.
2. Make the hooks for your CoDNA, in a folder that will stay where it is, since the hooks run
   their scripts from there:

   ```bash
   internal/plugin/codex/build.sh https://acme.codna.me codna-acme ~/codna-codex
   ```

3. Add the three entries in `~/codna-codex/hooks.json` to your own `~/.codex/hooks.json`, each to
   the list of its event. If you have no such file, copy that one there.
4. In Codex, type `/hooks` and trust the three. Until you do, Codex lists them and runs none.

What to know about the notes:

- **Only sessions you worked in,** with more than one prompt or five minutes long. A `codex exec`
  run is left alone.
- **Your own Codex writes them,** in a second run in the background after the session ends, on
  your ChatGPT plan, with the model you were using. That run has two of CoDNA's tools and nothing
  else: no shell, no web, none of your other connections. The transcript never leaves your
  computer; CoDNA receives the note.
- **Nothing is written when the session held nothing worth a note.**
- **A session that never ends cleanly leaves none:** a closed terminal, a computer that slept.
- **To stop them,** make an empty file named `off` in `~/.config/codna-plugin-codex/`. What the
  hooks did is in `capture.log` there.

If you work with more than one CoDNA on one computer, a session is noted in the CoDNA of the
folder it runs in. The file `folders`, in `~/.config/codna-plugin-codex/`, says which: one line
for each folder, with a CoDNA's address or the word `off` before it. Everything under a folder
goes with it, and the longest folder that fits wins.

```
off /
https://acme.codna.me /Users/me/work/acme
```

The first line here switches every folder off, so only the folders listed after it are noted.
Without it, a folder the file does not cover goes to the CoDNA the hooks were made for. Each CoDNA
named needs its own connection in Codex, signed in. A session is told about its own CoDNA and
shown that one's brief, never another's.

The hooks hold no token. The README in the plugin's folder in the repository says the rest.

## Gemini CLI

```bash
gemini mcp add -s user -t http acme-codna https://acme.codna.me/mcp
```

Then start `gemini`, run `/mcp auth acme-codna`, and sign in when your browser opens. The first
sign-in has to happen there: `gemini -p` leaves out a server it is not yet signed in to.

## Cursor

On the **Connect an AI agent** page, **Add to Cursor** opens Cursor with your CoDNA's address
filled in. Choose **Install**, then sign in when your browser opens.

By hand, add it to `~/.cursor/mcp.json`:

```json
{ "mcpServers": { "acme-codna": { "url": "https://acme.codna.me/mcp" } } }
```

## VS Code

On the **Connect an AI agent** page, **Add to VS Code** opens VS Code with your CoDNA's address
filled in. Choose **Install**, then sign in when your browser opens.

From a terminal:

```bash
code --add-mcp '{"name":"acme-codna","type":"http","url":"https://acme.codna.me/mcp"}'
```

## Other agents

Anything that speaks MCP over Streamable HTTP can connect with the address alone. Asked without a
sign-in, CoDNA answers with where to sign in, and the agent takes it from there: it registers
itself with your organization's identity provider and opens your browser.

If your identity provider cannot register agents itself, the **Connect an AI agent** page shows a
client ID to give your agent instead.

## From a page

A page's **⋯** menu takes it to an AI tool in three ways:

- **Copy as markdown** copies the page as an AI tool reads it: the lines `get_document` starts with
  (its address, version and owner), then its text. Paste it into a chat with no CoDNA connector.
- **Open in Claude** opens a new chat on claude.ai with a prompt to read the page through your
  CoDNA connector, for you to send.
- **Open in ChatGPT** does the same in ChatGPT, which sends the prompt as soon as it opens.

Only the page's address goes in that link, never its text: the AI tool reads the page through
your connector, as you, so it needs one (above). Without one, it says so, and the prompt tells it
where you add one.

## A run nobody watches

For a Claude routine, a scheduled job, or anything that runs without you there, add a second
connector with your address followed by `/unattended`, for example
`https://acme.codna.me/mcp/unattended`, named something like "CoDNA (unattended)", and make it the
run's only connector. You sign in to it once, as to the first.

A run connected there reads what you can read, writes its own pages in `output` (its report, its
notes), and suggests changes to everything else for you, or whoever can edit the page, to accept.
It can't edit the wiki, share, delete or run automations. Your own conversations keep the first
address, with everything you may do ([adr/0060](adr/0060-a-run-nobody-watches-changes-nothing-people-wrote.md)).

In Claude Code: `claude mcp add --transport http codna-unattended https://acme.codna.me/mcp/unattended`.

## Agents we have tried

On 2026-10-25 each of these signed in to a hosted CoDNA, searched it, created a page and deleted
it again.

| Agent | Reads | Writes | Notes |
|---|---|---|---|
| Claude Code | Yes | Yes | |
| Claude on the web, desktop and phone | Yes | Yes | Tried through the account's connector; one connector serves all three apps |
| ChatGPT on the web | Yes | Yes | On a Pro plan; it asks before a delete |
| Codex CLI | Yes | Yes | It asks before a tool that writes; the ChatGPT desktop app shares its servers |
| Gemini CLI 0.65 | Yes | Yes | The first sign-in happens in an interactive session |
| Cursor | Not tried | Not tried | |
| VS Code | Not tried | Not tried | |
| Claude in Slack (Claude Tag) | Not yet | Not yet | Needs a Claude Team or Enterprise plan |
| Gemini app and Gemini Enterprise | Not yet | Not yet | Custom servers are for US personal accounts, or added by a Workspace admin |

Claude, ChatGPT, Codex and Gemini CLI registered themselves with the identity provider and asked
for `offline_access`, so their connections outlast the browser session that made them.

## Checking it works

Ask your agent **"Who am I in CoDNA?"** It calls `whoami` and answers with your email and how many
groups you are in.

In the web app, the **Connect an AI agent** page then says *Your agent is connected* and when it
last called, and **Connect your AI agent** on the home page's Get started list is ticked.

## If it does not connect

- **The agent has no CoDNA tools, or answers from somewhere else.** Turn the connector on in that
  conversation (Claude: **+ → Connectors**), or start a new one (Codex threads).
- **"Couldn't connect" or "authorization failed" before any sign-in page.** The identity provider
  refused to register the agent. Whoever runs your CoDNA can check its settings in
  [MCP server](./mcp.md#claude-and-chatgpt).
- **The sign-in page says you have no account.** You sign in to the agent with the same account
  as the web app; ask whoever manages your CoDNA to add you.
- **You signed in, and the agent still says it is not authorized.** You have not signed in to the
  web app yet: CoDNA takes an agent only from someone who has. Open your CoDNA in a browser, sign
  in once, then connect the agent again.
