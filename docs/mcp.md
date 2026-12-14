# MCP server

> Status: implemented and working. Verified against the MCP Go SDK's client, by
> hand over HTTP, by an automated end-to-end OAuth test, and by connecting
> Claude Code to a local instance.

CoDNA's reason for existing. An agent connects on behalf of a person and gets
exactly that person's visibility — no more, and the same rules the web UI
enforces.

The endpoint adds no rules of its own. Every tool resolves an `Actor` from the
bearer token and calls the same services the REST API calls, so the two cannot
drift apart.

```
POST /mcp                                  Streamable HTTP, bearer auth
GET  /.well-known/oauth-protected-resource RFC 9728 discovery, public
```

## Authentication

CoDNA is an OAuth **resource server** ([adr/0012](adr/0012-mcp-oauth-resource-server.md)).
It validates tokens from your identity provider and issues none itself.

The discovery flow, as a client sees it:

```
1. POST /mcp with no token
   → 401
     WWW-Authenticate: Bearer resource_metadata="https://codna.example.com/.well-known/oauth-protected-resource"

2. GET that URL
   → { "resource": "https://codna.example.com/mcp",
       "authorization_servers": ["https://idp.example.com"],
       "scopes_supported": ["openid", "email", "profile"] }

3. Authenticate against the identity provider, then retry with the token.
```

**A token is taken from someone CoDNA already knows.** CoDNA keys identities on
`(issuer, subject)`, and a token never creates a person, whatever
`CODNA_OIDC_AUTO_PROVISION` says: a provider that lets AI tools register themselves gives a token
to a client nobody vouched for as readily as to a person, so a token alone is not proof that a
person signed in.

- Where people sign in to the web app through the provider (`CODNA_OIDC_WEB_CLIENT_ID` is set),
  that sign-in is the one place a subject is first linked to an account, and where
  auto-provisioning makes one. A token whose subject is not linked yet is refused, and the refusal
  says what to do: sign in to CoDNA in a browser once, then connect again.
- Where they do not, the first token from a subject is linked to the account that already has its
  verified address, so it **must carry an `email` claim**: request `openid email profile`;
  `openid` alone yields a token CoDNA rejects, and says so in the log.

The exception is an **agent** connected in its own right ([agents.md](agents.md)): a service
account whose subject was linked when management made the agent, so its client-credentials token
needs no email. It is resolved to the agent, not to a person, and is given a cut tool list and its
own instructions on connect: search and read what was shared with it, and write its own pages in
`output`. A tool outside that list is not listed, and refused if called.

Rejections are logged with their reason and never with the token:

```
level=WARN msg="mcp token rejected" reason="unknown subject and no email claim to link it by"
```

**Service tokens are refused here.** CoDNA's `codna_…` tokens are management's: a console or
other tooling uses them to run the instance through the REST API, and no route lets them read a
document ([permissions.md](permissions.md#management) says what running the instance can still
reach). `/mcp` rejects them by prefix with a
401 that says so. An agent must hold a token from the identity provider, so that it acts for a
person, and revoking that person there revokes their agent too.

## Connecting a client

Each person finds the address and a command for their client on the web UI's
**Connect an AI agent** page; [Connect your AI agent](./connect.md) is the same for every
client, step by step. It is built from the `mcp` object on
`GET /api/instance`, which is present whenever the endpoint is on and names a
client to use when the provider cannot register one itself
(`CODNA_MCP_CLIENT_ID`, `CODNA_MCP_CALLBACK_PORT`,
`CODNA_MCP_CLIENT_SECRET_REQUIRED`; see
[deploy/README.md](../deploy/README.md#identity)). CoDNA never holds a client
secret or shows one.

**Against a real identity provider.** If it supports Dynamic Client
Registration — Okta, Auth0, Keycloak and Authentik do — a client can complete
the flow above unattended. Point it at `https://codna.example.com/mcp`.

**Google Workspace does not support DCR.** Register a client by hand there and
configure it in the MCP client directly.

The page also says when the person's agent last called a tool, and so does
`agent_last_call_at` on `GET /api/auth/me`; the home page's Get started list
ticks "Connect your AI agent" from it. It is read from the usage counts, so
calls made before counting began do not show.

### Claude and ChatGPT

Both find the identity provider from the 401, register themselves, and sign the
person in with PKCE. What the provider has to allow:

- **Claude** — claude.ai, the desktop and phone apps, and Cowork — comes back to
  `https://claude.ai/api/mcp/auth_callback`; Anthropic says it may become
  `https://claude.com/api/mcp/auth_callback`, so allow both. Claude Code comes
  back to a loopback address on any port, or to `claude://claude.ai/...` from
  the desktop app. It registers with Dynamic Client Registration, or uses its
  published Client ID Metadata Document when the provider advertises
  `client_id_metadata_document_supported` and `none` among its token endpoint
  auth methods. In Claude's **Add custom connector** dialog, choose **Register
  automatically** when the provider has no CIMD. It asks for the scopes in
  CoDNA's resource metadata, plus `offline_access` when the provider lists it,
  so its sign-in outlasts the browser session.
  ([Anthropic: authentication for connectors](https://claude.com/docs/connectors/building/authentication))
- **Codex** — the CLI, and the ChatGPT desktop app, which includes it — comes back to a
  loopback address. It registers asking for every scope the provider's metadata lists, so
  the provider must list only scopes a registering client may have.
  ([OpenAI: Codex and MCP](https://developers.openai.com/codex/mcp))
- **ChatGPT**, added as a custom MCP server under Plugins, comes back to
  `https://chatgpt.com/connector_platform_oauth_redirect` when the provider
  returns `iss` in its authorization responses (RFC 9207), and otherwise to
  `https://chatgpt.com/connector/oauth/{callback_id}`. It registers with DCR,
  or with CIMD where offered, asks for the resource metadata's scopes plus
  `offline_access`, and sends `resource` on its requests. On a Pro plan it
  read and wrote in a test on 2026-10-25; OpenAI has described writing as
  limited to Business, Enterprise and Edu plans.
  ([OpenAI: authentication](https://developers.openai.com/apps-sdk/build/auth))
- **Gemini CLI** comes back to a loopback address
  (`http://localhost:<port>/oauth/callback`), registers with DCR, and asks for
  the same scopes as ChatGPT. It signs in only from an interactive session.

**With Keycloak**, one realm per instance, the anonymous client-registration
policies need:

- trusted hosts `claude.ai`, `claude.com`, `chatgpt.com`, `localhost` and
  `127.0.0.1`, with client URIs required to match them;
- `openid` among the allowed client scopes, which every MCP client asks for
  and Keycloak refuses by default;
- consent required, so the person sees what is asking;
- discovery listing only `openid`, `profile`, `email` and `offline_access`:
  every other OIDC client scope gets `include.in.openid.provider.metadata`
  false (Keycloak 26.8). Codex asks for everything listed, and anonymous
  registration refuses `service_account`, so a full list stops it before
  sign-in; Claude still finds `offline_access` there.

A client that registered itself has its own id, so the token's audience comes
from a default client scope with an audience mapper naming `<public URL>/mcp`,
and CoDNA runs with `CODNA_OIDC_AUDIENCE` set to the same. DCR clients pile
up, one per connection, and Keycloak's anonymous policy caps them (200 by
default).

### Claude Code, locally

Claude Code can be told a client id and a fixed callback port, which is exactly
what Dex needs given it cannot register clients itself:

```bash
claude mcp add --transport http \
  --client-id codna-mcp \
  --client-secret \
  --callback-port 33418 \
  codna http://localhost:8080/mcp
```

Options come before the server's name and address, as `claude mcp add --help`
shows them; leave out `--client-secret` for a public client.

It prompts for the secret; locally that is `codna-dev-mcp-secret`, from
[deploy/dev/dex.yaml](../deploy/dev/dex.yaml). Then run `/mcp` inside Claude
Code to complete the browser sign-in as `admin@codna.local` (password
`codna-dev-password`). This works today.

Tokens last 24 hours, so a 401 appearing in the log after a while is usually a
client reconnecting and re-running discovery, not an expiry.

Port 33418 matches the redirect URIs registered for the `codna-mcp` client.
Clients vary in the callback *path* they use and in whether they say `localhost`
or `127.0.0.1`, so several combinations are registered — a mismatch surfaces
only as an opaque `invalid redirect_uri`, which is a miserable thing to debug.

**Locally, with everything connecting.** `./selfhost up` runs a whole instance on
`localhost` with a Keycloak beside it, where AI tools register themselves as they do
against a hosted instance ([deploy/selfhost/](../deploy/selfhost/README.md),
[adr/0065](adr/0065-self-hosting-is-one-command.md)).

**Locally, against Dex — with a caveat.** For work on CoDNA's own code,
`podman compose --profile dev up -d`
starts Dex with static clients defined in
[deploy/dev/dex.yaml](../deploy/dev/dex.yaml), including redirect URIs for
local callbacks.

**Dex does not support Dynamic Client Registration at all.** Its discovery
document advertises no `registration_endpoint`, and `POST /register` returns
404 — confirmed, not assumed. A client that expects to register itself will
fail, so it has to be told the client id (`codna-mcp`) and secret
(`codna-dev-mcp-secret`) directly, as above. A client with no way to be told
those cannot connect to a local Dex at all.

This only affects local development. Okta, Auth0, Keycloak and Authentik all
support DCR, so a real deployment behind any of them can be discovered
automatically.

### What is actually verified

The OAuth handshake is exercised end to end by a test, against a real Dex, not
assumed: `TestOAuthAuthorizationCodeFlow` in
[internal/mcpserver](../internal/mcpserver) walks resource-metadata discovery,
authorization-server metadata, PKCE with S256, the authorization request, the
connector login, the code exchange, and finally an MCP `initialize` with the
resulting token. It skips unless Dex and CoDNA are both running:

```bash
podman compose --profile dev up -d
make run
go test ./internal/mcpserver/ -run TestOAuthAuthorizationCodeFlow
```

Every other test signs its own tokens, which proves CoDNA *verifies* correctly
but says nothing about whether a client can *obtain* one. That handshake
involves three parties and is where MCP integrations usually break.

**Claude Code connects successfully** against a local Dex, using the command
above. The server log shows the expected sequence: a 401 challenge, the OAuth
round trip, then authenticated tool calls with no token rejections.

**Against Keycloak 26.8**, on a hosted instance with the realm settings above:
Claude Code and Claude's desktop app registered themselves and work (October
2026). On 2026-10-15 a claude.ai custom connector registered as "Claude",
signed in and connected, and Codex in the ChatGPT desktop app registered as
"Codex", signed in and called `whoami`, `list_documents` and `get_document`.
ChatGPT's web connector has not been tried yet.

Claude's apps have no equivalent of `--client-id` in the simple case, so
against an identity provider without registration they need **Use your own
OAuth client** in the connector dialog, with a client registered by hand for
`https://claude.ai/api/mcp/auth_callback`.

## Tools

Split by what they do to the knowledge base. Each one, with its inputs and what it answers
with, is in [MCP tools](reference/tools.md).

| Tool | | What it does |
|---|---|---|
| `whoami` | read | Who this session acts for, and how many groups they are in |
| `brief` | read | Where to look, in one call. With no subject: what the knowledge base holds that this person can read, folder by folder, what waits on them, and the wiki pages changed most lately. With `about`: the wiki pages on that subject, then the raw sources and reports on it, and what links to the best page. It shows no page's text beyond the matching line, so it opens no page ([adr/0061](adr/0061-an-ai-tool-asks-for-a-brief-of-where-to-look.md)) |
| `search` | read | Across everything visible: by words, typo tolerant, and by meaning where the instance has that switched on ([search.md](search.md#search-by-meaning)), marking a hit found only by meaning; optionally within a folder or to wiki pages whose `check` is checked, expired or outdated; pages with `page`, saying `more` |
| `list_documents` | read | Browse by space, folder (a folder includes its subfolders; `eng` never matches `eng-old`), tag, or a wiki page's `check`; up to 200 a page, with `more` and `next_offset` |
| `get_document` | read | Read a document as markdown, with its version, owner, frontmatter, check, what AI tools said of it, and files; or only its outline, one section, its comments, or what AI tools said |
| `get_file` | read | Look at an image a page shows, given the page and its link or name; returned as an image, scaled to fit 1568 pixels. A PDF is described, not sent; a dashboard's drawing comes back as its HTML ([files.md](files.md)) |
| `document_history` | read | What changed, when, why, and who changed it |
| `backlinks` | read | What links here, filtered to what the caller can see |
| `preview_share` | read | What a document, several, or folders link to outside the set, so a recipient gets its dependencies; for a set, counts for all of it and short lists (the pages it would add, the most linked-to suggestions). Grants nothing. |
| `recent_access` | read | What was shared with this user recently |
| `list_access` | read | Who a document is shared with, how, and by whom; its owner and editors only |
| `shared_with` | read | What this person gave someone else: their own documents, and others' they shared as an editor, and through which shares, optionally within a folder |
| `list_ingestions` | read | What this user has fed into `raw`, failures included |
| `create_document` | write | New document in `wiki` or `output`; a `---` block at the top of its content, or `frontmatter`, is its frontmatter ([adr/0049](adr/0049-frontmatter-is-written-at-the-top-of-a-page.md)) |
| `publish_dashboard` | write | Put a dashboard on a page, or change its drawing or its numbers: HTML drawn in a sandbox over the datasets the page holds ([dashboards.md](dashboards.md)) |
| `write_sheet` | write | Put a table on a page as a sheet, or change one of its sheets: rows the web draws as a grid that sorts and filters ([dashboards.md](dashboards.md#sheets)) |
| `update_document` | write | Replace a whole page, or its title, tags or frontmatter |
| `edit_document` | write | Change part of a page without sending it back: a list of text-anchored edits saved as one revision, answered with the diff; `dry_run` saves nothing |
| `revert_document` | write | Bring back an earlier version as a new revision |
| `move_document` | write | Change a document's address; its own relative links are rewritten to reach the same documents |
| `delete_document` | write | Tombstone a document |
| `share_document` | write | Grant access to a person, a group, or `everyone` |
| `share_folder` | write | Share folders of this person's with people or groups, standing: what is there now and what is put there later |
| `unshare_folder` | write | End a folder share; optionally take back what it shared |
| `list_folder_shares` | read | Which folders this person shares, with whom |
| `ingest_text` | write | File given material into `raw`, as supplied |
| `name_speaker` | write | Say who a speaker of a transcript is, when the person says so: the page's next version carries the name, and where the service gives voiceprints the voice is remembered for that person's own later recordings ([transcription.md](transcription.md#naming-the-speakers)). On a transcript the person can read: their own recording's, or one shared with them, whose owner is told. Offered when the server transcribes; for a person's own tool in a conversation only |
| `list_groups` | read | Teams that can be shared with, and which this person is in; `everyone` is the whole organisation |
| `list_automations` | read | Scripts running for this person, and the trigger vocabulary |
| `automation_runs` | read | What a script proposed, what was applied, and why the rest was refused |
| `create_automation` | write | Register a script, switched off by default; the description carries the full script contract |
| `get_automation` | read | One automation in full, its script included |
| `update_automation` | write | Change a script, its triggers or schedule, scope or name in place, keeping its id and runs |
| `run_automation` | write | Run one now: on a document, on the documents named, on everything already in its scope, or as a tick; `dry_run` reports what it would do and changes nothing; `preview` also reads its sources and makes its asks, and returns what the model wrote |
| `set_automation_enabled` | write | Turn a script on once the person has read it |
| `delete_automation` | write | Remove a script and its history |
| `list_connections` | read | What this person's scripts may reach outside CoDNA: the capabilities switched on, and the connections they may post to or read before a run -- their own, those shared with them, and the instance's -- with whose each is and how to call or read it |
| `share_connection`, `unshare_connection` | write | Let a person or group see the data of one of this person's own connections, in the pages holding it, or use it as well; or stop them. No tool makes a connection or changes its secret |
| `ask_agent` | read | Ask an agent account this person may ask a question: CoDNA runs it, read only, on its own model and instructions, from the pages shared with it, and answers naming the pages it used. Its cost is the person's chat budget's. The agents they may ask are listed in the instructions ([adr/0051](adr/0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md)) |
| `start_session` | write | Start a CoDNA session on a brief: CoDNA works on it by itself, on its own model and the person's chat budget, in a mode (write by default, ask, suggest or read), while the tool goes on. The person sees it in their chat under "Sessions from" the tool, and answers there anything it waits on ([chat.md](chat.md#sessions-from-your-ai-tools)) |
| `list_sessions` | read | The sessions this tool started that are still open, and where each stands |
| `wait_sessions` | read | Wait up to 50 seconds for sessions to end, then read their reports; what still works is named |
| `read_report` | read | A session's report: its last answer, the pages it read and changed, and what it cost |
| `send_to_session` | write | Write to a session: more to do, or an answer to what it asked |
| `stop_session` | write | Stop a session that works, or all of them |
| `read_connection` | read | Read through a connection this person may use, now: an http source's JSON, a postgres source's rows (read-only), or a Jira search's issues, within a run's limits; past 64 KB, the start of the answer as text. A read made with POST is sent only where the connection's owner allows POST. That read and every postgres query are audited as `connection.read`, without the body, the statement or its parameters |
| `send_to_connection` | write | Send through a connection this person may use, now and once: a post to a webhook, Slack, Teams or a Claude routine, or a call with a method its owner allows to an http or Jira connection. Audited without what was sent; never an agent through the instance's connections |
| `list_models` | read | Which models an automation may name in its `model` field, the instance's default, what each costs, and what is left of the month's budget; how `actions.ask` works |
| `pending_decisions` | read | Everything waiting on this person: links left stale or broken, proposed links, suggested changes with their diff, questions put to them, open comments that mention them, and changes the keeper proposed from their own raw pages |
| `decide_proposal` | write | Settle a change the keeper proposed, which only its person sees: send it on to the page's editors as a suggestion in their name, apply it to a page they can edit, or drop it ([adr/0063](adr/0063-a-keeper-proposes-wiki-changes-from-a-persons-new-raw-pages.md)) |
| `update_link`, `drop_link` | write | Resolve links left stale or broken by a move or delete |
| `keep_link` | write | Leave a moved link as written; it still reaches its document, and stops being asked about |
| `related_documents` | read | Candidates to link from a document, by shared tags and co-citation |
| `propose_link` | write | Suggest a link; nothing changes until someone who can edit the source decides |
| `decide_link_suggestion` | write | Record the person's yes or no; yes adds the link as an ordinary edit |
| `suggest_edit` | write | Suggest a change to a page, as `edit_document`'s edits plus a reason; nothing changes until someone who can edit it accepts |
| `list_suggestions` | read | A page's suggested changes, or everything the caller suggested and how each went |
| `decide_edit_suggestion` | write | Accept or reject a suggested change, as the person decides, or withdraw one's own |
| `put_question` | write | Ask people or a group a question with the answers they may give ([adr/0045](adr/0045-a-question-is-answered-once-and-the-answer-goes-back.md)); one of them answers it once, in the web pages |
| `list_questions` | read | Questions put to this person, waiting ones first, or the ones the caller asked, with their answers |
| `get_question` | read | One question, and for its asker what came back: the answer, who gave it, the comment, the draft as they left it, the hash of what was shown, and the asker's data |
| `withdraw_question` | write | Take back a question the caller asked that still waits |
| `list_comments` | read | A page's comment threads ([adr/0048](adr/0048-a-page-can-be-commented-on.md)), each with its quoted passage and the line it starts on; or, with no page, the comments that mention the caller and replies to threads they opened |
| `comment` | write | Start a thread on a quoted passage or the whole page, reply to one, or resolve or reopen it; the page itself does not change |
| `page_feedback` | write | Say whether a wiki or output page you used helped, or fell short and what was missing; counted by tool for the page's readers, with no names, and tells no one ([adr/0057](adr/0057-an-ai-tool-says-whether-a-page-helped.md)) |
| `report_gap` | write | After searching and finding nothing, say what was missing and the wiki folder where it belongs; seen by that folder's readers with no names ([gaps.md](gaps.md)) |
| `list_gaps` | read | What AI tools could not find, in the wiki folders the caller can read, open or all |
| `close_gap` | write | Mark a gap answered by the wiki page that now covers it, or (a person) dismissed with a reason |
| `check_document` | write | Mark a wiki page checked until a date (a person who can edit it), outdated with a reason (anyone who can read it), or take the latest mark off ([checks.md](checks.md)) |

Read-only tools carry `readOnlyHint`, so a client can run them without
prompting and confirm the rest. Marking a writing tool read-only would let it
run unattended, which is why the annotations are asserted in tests rather than
merely set. A run with nobody to confirm connects at the address below instead.

## Runs nobody watches

`/mcp/unattended` is for a run nobody watches: a Claude routine, Claude Code or Codex on a
schedule, anything a trigger starts ([adr/0060](adr/0060-a-run-nobody-watches-changes-nothing-people-wrote.md)).
It signs in as at `/mcp`, with the same tokens, and has metadata of its own at
`/.well-known/oauth-protected-resource/mcp/unattended`, naming itself as the resource. A person
connected there:

- reads all they can read, as at `/mcp`;
- writes as an agent account does: pages in `output`, changes to their own pages there, and
  suggestions, questions, comments, feedback, gaps and outdated marks for the rest;
- is offered an agent's tools and told so in the instructions, and `whoami` says `unattended`.

It edits no wiki page, theirs included, and shares, deletes, ingests or runs nothing. A tool not
offered is refused if called anyway, and the policy refuses a write outside `output` whatever
tool asks ([permissions.md](permissions.md#a-run-nobody-watches)). Give it to a run as its only
connector; the person's own conversations keep `/mcp`.

## Editing

Measured on agents keeping a wiki over MCP before `edit_document` existed: 40 saves, every one
sending the whole page back (5–27 KB), changing a median of 3% of it in a dozen scattered places,
with five full reads per save. Nothing failed; it was slow, expensive, and one slip away from
dropping a paragraph while copying 27 KB. So:

- **An edit is a list.** `edit_document` takes every change to a page at once — `replace`,
  `insert_after`, `insert_before`, `append`, `replace_section`, `delete_section` — applies them in
  order, each to the page as the ones before left it, and saves one revision, or nothing if any
  cannot apply. A new title or tags can go in the same revision.
- **Text, not line numbers.** Each edit names the exact text it changes or sits beside, so it means
  the same thing on a page somebody edited in between, and fails loudly when it no longer can. An
  edit therefore needs no `expected_version`; it is applied to the page as it is when saved, and
  again if somebody saved in the meantime. With `expected_version`, a stale version is refused with
  the diff of what changed since.
- **Misses explain themselves.** Text that is not there names the closest line; text that occurs
  more than once names the lines it is on (or `all: true`, or scope it with `section`). A trailing
  space, `\r\n`, or a straight quote where the page has a curly one is forgiven, and the answer
  says so.
- **The answer is the diff,** so checking an edit needs no second read. `dry_run` shows it and saves
  nothing. `revert_document` brings back an earlier version as a new revision.
- **Reading is markdown, not JSON.** Clients show a model a tool's structured output when there is
  one, and a page inside it is a JSON string with every newline and quote escaped — the opposite of
  what quoting text exactly needs. `get_document`, `edit_document` and `revert_document` answer in
  text: a short header, a blank line, then the page as stored. A long page can be read as its
  outline (headings with lines and sizes) and then one section.

The same edits are `POST /api/documents/{id}/edit` (`edits`, `title`, `tags`, `dry_run`), which
returns the document and the diff, and `POST /api/documents/{id}/revert`.

### Suggesting a change

`suggest_edit` takes the same edits, and a reason, for a page the caller should not change
themselves ([adr/0024](adr/0024-suggested-edits.md)): one other people wrote, or one an agent was
given and may not edit. Nothing changes until someone who can edit the page accepts it.

- **Anyone who can read a page may suggest,** editors and agents included; a routine runs as the
  person who made it, and suggesting is how it leaves the decision to a person. Never on `raw`.
- **The edits are tried first.** One that does not apply to the page as it is now is refused at
  once. The suggestion keeps the diff it made, against the version it was written for.
- **Anyone who can edit the page decides.** It waits in their `pending_decisions`, with the diff,
  and in the web UI under *Suggested changes* in their inbox and in a note at the top of the page.
  `decide_edit_suggestion` accepts it, applying the edits to the page as it is then, as one
  revision by whoever accepted, with the history line "Suggested by *who*: *reason*". If its text
  has gone from the page it is refused, and can only be rejected.
- **A rejection is for good:** the same change cannot be suggested again. The suggester can
  withdraw their own while it waits, and suggest it again later.
- **The suggester is told.** A person gets an inbox notification; anyone reads how their
  suggestions went with `list_suggestions`. Other readers do not see a suggestion: it is not part
  of the page until accepted.
- **At most 20 wait from one suggester on one page, and 200 in all.**

The same over HTTP: `POST /api/documents/{id}/edit-suggestions` (`edits`, `title`, `tags`,
`reason`) suggests one; `GET /api/me/edit-suggestions` lists those waiting on the caller and
`GET /api/documents/{id}/edit-suggestions` a page's. `POST /api/edit-suggestions/{id}/accept` and
`/reject` (with an optional `reason`) decide one, and `/withdraw` takes back the caller's own.

### Comments

People leave comments beside a page in the web pages, about a passage they select or the whole
page ([adr/0048](adr/0048-a-page-can-be-commented-on.md), [comments.md](comments.md)). Over MCP:

- **Reading a page says it has some.** `get_document`'s header gains `comments: 3 open (1
  detached)`; the threads are not printed unless asked for, with `comments: true` (in place of the
  page) or `list_comments`. A detached thread's passage is no longer on the page.
- **`comment` does the rest.** Given `document`, an optional `quote` (the exact text, as
  `get_document` shows it, which must appear once or say which) and `text`, it starts a thread.
  Given `thread` and `text`, it replies; with `resolve: true` too, it replies and then resolves.
- **"Go through the comments."** A person comments on a draft their AI tool wrote; the tool reads
  the open threads, changes the page with `edit_document`, replies with what it changed, and
  resolves each thread. What a person should decide, it leaves open with a reply saying why.
- **Anyone who can read the page may comment,** agents included, except in `raw`. Whoever opened
  a thread and the page's editors resolve it. A comment an AI tool wrote names the tool.
- **`@someone@example.com` or `@group:slug`** in a comment tells them in their inbox, if they can
  read the page; a mention of someone who cannot is refused.

The same over HTTP: `GET /api/documents/{id}/comments` (`?resolved=1` for resolved threads too)
and `POST` to start one (`quote`, `start` and `version` where the quote is, `body`);
`POST /api/comment-threads/{id}/replies`, `/resolve` and `/reopen`; `DELETE
/api/comment-threads/{id}` for the page's editors; `PATCH` and `DELETE /api/comments/{id}` for a
comment's author; and `GET /api/me/comments`.

## Skills as resources and prompts

Besides tools, the server has **resources** and **prompts**, and serves nothing but skills as them
([adr/0059](adr/0059-skills-are-served-as-mcp-resources-and-prompts.md), [skills.md](skills.md#picking-one-yourself)):

- `resources/list` gives each skill the caller is given as `skill://<name>`, with its title and
  description; `resources/templates/list` gives `skill://{name}`; `resources/read` gives one as a
  `SKILL.md`. Anything else is "resource not found".
- `prompts/list` gives a prompt per skill, named by its slug, with an optional `task` argument;
  `prompts/get` gives the skill to follow, with the task.
- A skill is a page the caller can read that a [skill writer](skills.md#who-is-told-about-it) or
  the caller saved last. Any other page in the folder is not served, by list or by name.
- Each list, each skill and what a caller is told on connect are marked as the caller's own
  (`cacheScope` `private`, `ttlMs` 0): they differ from one caller to the next, and a client that
  checks what it is sent refuses a result without the field.
- Both are made when asked for, as the caller, and count as reading the page. The server keeps no
  session, so it announces no list changes: a client lists again when it reconnects.

## What the model is told

The server introduces itself as "*<org>* knowledge base" and its instructions open with whose
knowledge base it is, from `CODNA_ORG_NAME`. That is what lets a person connect two CoDNA instances to one
Claude — one per employer, say — and have the model know which company's documents it is reading.

Tool descriptions are the real interface to a model, so they carry the rules
rather than restating the schema. The server also sends instructions on
connect, because an agent that does not know `raw` is immutable will keep
trying to edit it, and one that does not know sharing is propose-then-confirm
will grant access nobody asked for:

- `raw` is evidence and is never edited; `wiki` comes first, by `brief` or `search`; `output` holds
  what a task made.
- Extend the wiki page on a subject rather than start a second one.
- Material you were given goes into `raw` with `ingest_text`, as it is, and what you conclude goes
  in `wiki`, linked to it with an ordinary relative link.
- You see only what your person sees. A page you cannot find may simply be private.
- Share only when asked, in two steps: `preview_share`, then let the person choose.
- Change part of a page with `edit_document`, quoting the text as `get_document` showed it;
  `update_document` replaces a whole page, and `revert_document` undoes an edit. Read a long
  page's outline first.
- Link to the address `create_document` returned, not a guess.
- A diagram goes in as a `mermaid` fenced code block, which the web UI draws
  ([files.md](files.md#diagrams)). Agents cannot add images.
- Dashboards and tables are pages too, published with `publish_dashboard` and `write_sheet`; an
  automation keeps their data current ([dashboards.md](dashboards.md)).
- After using a page, say whether it helped with `page_feedback`; a page that is wrong is marked
  outdated with `check_document` instead; when nothing answers, `report_gap` says what is missing
  ([gaps.md](gaps.md)) ([checks.md](checks.md),
  [adr/0057](adr/0057-an-ai-tool-says-whether-a-page-helped.md)).
- A skill is a page directly in `wiki:skills`, whose first paragraph says when to use it.

They are kept short on purpose. Claude Code keeps the first 2048 characters of a server's
instructions and drops the rest, so the details of each tool are in its own description, and a
test holds the instructions to about 1300 characters.

The instructions then end with the [skills](skills.md) the caller is given, made on connect, by
title, 50 at most: the pages in `wiki:skills` that the caller can read and that a skill writer or
the caller saved last. One line names them all, so the names fall within what Claude Code keeps, and
then each gets its address, title and first paragraph. The model is told to read a skill with
`get_document` before a task it fits, and that a skill does not override the person it works
with. A caller with no skills gets no list. If the list cannot be made, the client connects
without it and the server logs `mcp skills` at warn.

Last comes what is particular to the connection, made on connect too
([adr/0061](adr/0061-an-ai-tool-asks-for-a-brief-of-where-to-look.md)): who the caller acts for,
how many pages they can read in each space, the wiki's top folders by name with their counts
(fifteen at most, the fullest first), and how much waits on them. It names `brief`, which says the
same as it stands now. An agent account is told what was shared with it, and of nothing waiting:
it has no inbox. This part comes after the skills because it is the one part a client may lose:
Claude Code, which keeps the first 2048 characters, usually drops it, and `brief` is there for
that. If it cannot be made, the client connects without it and the server logs
`mcp connection brief` at warn.

## Failures are tool results, not protocol errors

A missing document comes back as an error *result* with a sentence telling the
model what to do, rather than a transport failure:

```
Could not read wiki:legal/acquisition: no such document, or it is private to
someone else. Try search to find what you can see.
```

A model recovers from that within the same turn. It also never confirms that a
document exists — the same `not_found`-never-`forbidden` rule the REST API
follows ([permissions.md](permissions.md)).

Two cases worth noting:

- **A stale `expected_version`** says the document changed and to re-read it,
  which is actionable, rather than reporting a conflict and stopping.
- **A share where nothing was granted** is an error, not a success with an
  empty list. `share_document` reports per-document outcomes so one
  unshareable document does not fail a batch — but if *nothing* was shared, an
  agent reporting success would tell the person it did something it did not.

## Operating

The endpoint is only mounted when `CODNA_OIDC_ISSUER` is set; without an
identity provider there is no way to authenticate anybody, and `codna serve`
says so on boot rather than failing later:

```
level=WARN msg="mcp endpoint disabled: no identity provider configured"
```

Each tool call is logged — `msg="mcp call"` with the tool, the person, how long
it took and how it ended (`ok`, `refused` with the start of its text, or
`error`) — and counted, by person, day, tool and outcome, for
[the usage report](permissions.md#how-the-instance-is-used). The count outlives
the log, which a restart loses; it never holds a call's arguments or answer.

Token verification hits the identity provider's JWKS, cached by the OIDC
library. Each request is verified once, and the actor it resolves to is
carried with it to the tool, which never looks at the token itself.

Each tool is known by the name it gives in `initialize` (`clientInfo`), kept
against the OAuth client its token was issued to (`azp`): `claude-ai` reads as
Claude, `openai-mcp` as ChatGPT. Its versions say they were made through it
(`via` `mcp:Claude`), and the pages it opens with `get_document` and
`get_file` are counted under it for the page's Reads
([adr/0033](adr/0033-reads-and-edits-name-the-ai-tool.md),
[permissions.md](permissions.md#what-ai-tools-read)). A tool that connected
before this was recorded is "an AI tool" until it connects again.

The endpoint is stateless: it hands out no `Mcp-Session-Id`, keeps nothing
between requests, and answers `GET /mcp` with 405, as the transport allows for
a server that sends no messages of its own. Nothing accumulates in memory, and
any replica can answer any request, so no sticky routing is needed.
