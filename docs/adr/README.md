# Architecture decision records

One record per decision that would be expensive to reverse. Each states what was chosen, what was
rejected, and what it costs — the rejected options matter as much as the choice, because the next
person to question a decision deserves to know it was already considered.

| # | Decision | Status |
|---|---|---|
| [0001](0001-record-architecture-decisions.md) | Record architecture decisions | Accepted |
| [0002](0002-single-org-per-deployment.md) | Single org per deployment | Accepted |
| [0003](0003-go-single-binary.md) | Go, shipped as a single static binary | Accepted |
| [0004](0004-three-spaces.md) | Three spaces: raw, wiki, output | Accepted |
| [0005](0005-postgres-source-of-truth.md) | Postgres is truth, Typesense is derived | Accepted |
| [0006](0006-inline-markdown-links.md) | Inline markdown links with relative `.md` hrefs | Accepted |
| [0007](0007-quickjs-sandbox.md) | QuickJS on wazero for user automations | Accepted |
| [0008](0008-tombstone-deletion.md) | Tombstone deletion with pending link decisions | Accepted |
| [0009](0009-transactional-outbox.md) | Transactional outbox for all derived state | Accepted |
| [0010](0010-mcp-first-no-llm-inside.md) | CoDNA does not call an LLM | Accepted; amended by 0023, 0026, 0050 and 0052 |
| [0011](0011-oci-containers-and-deployment.md) | OCI containers, Podman first, three deployment strategies | Accepted |
| [0012](0012-mcp-oauth-resource-server.md) | MCP authenticates via OAuth against your IdP | Accepted |
| [0013](0013-no-administrators.md) | No administrators; management is a token, not a person | Accepted |
| [0014](0014-standing-folder-shares.md) | Standing folder shares | Accepted |
| [0015](0015-page-owned-files.md) | Images and files belong to a page | Accepted |
| [0016](0016-imports-into-raw.md) | An export is imported into raw, and a newer export adds versions | Accepted |
| [0017](0017-recordings-become-raw-transcripts.md) | Recordings become raw transcripts, through a transcription service | Accepted; amended by 0067 |
| [0018](0018-meetings-recorded-per-person.md) | Meetings are held through a meetings service and recorded one person to a track | Accepted |
| [0019](0019-diagrams-are-mermaid-text.md) | Diagrams are Mermaid text, drawn by the web UI | Accepted |
| [0020](0020-editors-can-share.md) | Anyone who can edit a page can share it | Accepted |
| [0021](0021-agents-are-members.md) | An agent is a member of an instance, and knows what is shared with it | Accepted |
| [0022](0022-skills-are-wiki-pages.md) | A skill is a page in the wiki's skills folder, and agents are told which they can read | Accepted; its resources and prompts built by 0059 |
| [0023](0023-automations-reach-outside.md) | Automations reach outside through actions the host carries out: connections, email to members, and a model | Accepted |
| [0024](0024-suggested-edits.md) | A change to a page can be suggested, and accepted in one step by anyone who can edit it | Accepted |
| [0025](0025-people-own-connections.md) | Connections belong to whoever makes them, are shared like pages, and can be read before a run | Accepted |
| [0026](0026-scripts-ask-a-model.md) | A script can write a page, and ask the model its automation names to write one | Accepted |
| [0027](0027-other-apps-start-automations.md) | Another app starts an automation by sending to an address CoDNA gives it | Accepted |
| [0028](0028-scripts-call-the-apis-they-read.md) | A script can call the APIs it reads: any method, a path beneath them, the headers they need | Accepted |
| [0029](0029-an-automation-keeps-what-it-needs-between-runs.md) | An automation keeps what it needs between runs: a little state, given to each run and changed by its actions | Accepted |
| [0030](0030-a-calls-answer-runs-the-next-step.md) | A call's answer runs the next step: the same automation, given the answer and what it asked to be given back | Accepted |
| [0031](0031-a-step-can-run-later.md) | A step can run later: the same automation, at a time its run chose, given what it asked to be handed back | Accepted |
| [0032](0032-a-connection-can-sign-in-with-oauth.md) | A connection can sign in with OAuth: an app management registers, and a person's own consent | Accepted |
| [0033](0033-reads-and-edits-name-the-ai-tool.md) | Every read and edit by an AI tool says which tool it was, and who can see it | Accepted |
| [0034](0034-a-script-has-half-a-second.md) | A script has half a second, and is checked within the time its runs get | Accepted |
| [0035](0035-a-script-suggests-changes.md) | A script can suggest a change to a page, and a person accepts it | Accepted |
| [0036](0036-a-page-can-be-a-dashboard.md) | A page can be a dashboard, and an automation keeps its numbers current | Accepted |
| [0037](0037-a-script-draws-its-pages-as-dashboards.md) | A script draws the pages it writes as dashboards, with a drawing its owner published | Accepted |
| [0038](0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md) | A connection's data is seen only by whom its owner shares it with, in any page it reaches | Accepted |
| [0039](0039-a-meeting-is-transcribed-in-parts-while-the-call-goes-on.md) | A meeting is transcribed in parts while the call goes on, and the whole from its parts | Accepted |
| [0040](0040-a-meeting-can-be-planned-for-a-time.md) | A meeting can be planned for a time, and its link handed out ahead | Accepted |
| [0041](0041-teams-recordings-are-fetched-into-raw.md) | Teams meeting recordings are fetched into raw, for the people who organised them | Accepted |
| [0042](0042-a-dashboard-keeps-what-people-change-in-it.md) | A dashboard keeps what people change in it, reads the data pages it names, and asks a model | Proposed; built but for asking a model |
| [0043](0043-teams-recordings-are-read-from-the-organisers-onedrive.md) | Teams recordings are read from the organiser's OneDrive, so Meet now meetings arrive too | Accepted; not built |
| [0044](0044-a-sheet-is-a-data-page-drawn-as-a-grid.md) | A sheet is a data page CoDNA draws as a grid, and AI tools write one from a spreadsheet | Accepted; grid and write_sheet built |
| [0045](0045-a-question-is-answered-once-and-the-answer-goes-back.md) | A question is put to people, answered once by someone allowed, and the answer goes back | Accepted; built: core, web, notices (question triggers, Teams connections), posting answers to an agent, docs and skills |
| [0046](0046-the-links-between-pages-are-drawn-as-a-graph.md) | The links between pages are drawn as a graph, of the pages a person can read; the wiki as a tree | Accepted |
| [0047](0047-a-jira-connection-pages-its-own-search.md) | A Jira connection pages its own search, and takes transitions by status name and comments | Accepted; built |
| [0048](0048-a-page-can-be-commented-on.md) | A page can be commented on, beside the text a comment is about, by people and their AI tools | Accepted; built but for exports |
| [0049](0049-frontmatter-is-written-at-the-top-of-a-page.md) | A page's frontmatter is written at its top: taken off the text when saved, put back there to edit, read and set by AI tools | Accepted; built |
| [0050](0050-a-person-can-talk-to-codna-in-a-chat.md) | A person can talk to CoDNA in one chat, on the models management allows them, within a budget of their own | Accepted; built: the chat beside every page, budgets and models per person and group, reading and sending through connections |
| [0051](0051-an-agent-can-be-asked-by-the-people-it-is-shared-with.md) | An agent account can be asked: CoDNA answers as the agent, for the people allowed to ask it | Accepted; built: agent accounts set up to be asked, `ask_agent`, a cap per agent |
| [0052](0052-a-persons-chat-learns-each-night-into-a-memory-they-own.md) | A person's chat learns from their conversations each night, into a memory page they own | Accepted; built: the memory page, remember and forget, the Wrong mark, the nightly run, the morning note |
| [0053](0053-an-agents-instructions-can-be-tried-against-a-change-and-the-change-is-suggested.md) | An agent's instructions, or a report's template, can be tried against a change on past work, and the change is suggested, never made | Accepted; built |
| [0054](0054-pages-and-chat-answers-can-be-read-aloud.md) | Pages and chat answers can be read aloud, by the voice the workspace's speech service offers | Accepted; built in the core: the client, kept audio, the API, the player |
| [0055](0055-an-outside-service-works-as-an-app.md) | An outside service works as a CoDNA app: a dashboard's click starts an automation, a script hands a recording out by a short-lived link and brings a file back as a recording | Proposed; built: `state.changed` and one-page scope, `codna.mediaLink`, `actions.import` |
| [0056](0056-a-page-can-be-marked-checked-until-a-date.md) | A person can mark a wiki page checked until a date, and CoDNA says when the check runs out or the page is found wrong | Accepted; built |
| [0057](0057-an-ai-tool-says-whether-a-page-helped.md) | An AI tool says whether a page it used helped, and the page's readers see it counted by tool | Accepted; built |
| [0058](0058-an-ai-tool-says-what-it-could-not-find.md) | An AI tool says what it could not find, and the readers of the folder it belongs in see the gap | Accepted; built |
| [0059](0059-skills-are-served-as-mcp-resources-and-prompts.md) | Skills are served as MCP resources and prompts, to each caller the skills it can read | Accepted; built |
| [0060](0060-a-run-nobody-watches-changes-nothing-people-wrote.md) | A run nobody watches changes nothing people wrote: an AI tool connected at /mcp/unattended writes as an agent account would | Accepted; built |
| [0061](0061-an-ai-tool-asks-for-a-brief-of-where-to-look.md) | An AI tool is told what is particular to its connection, and asks for a brief of where to look | Accepted; built |
| [0062](0062-a-plugin-for-claude-code-files-a-note-of-each-session.md) | A plugin for Claude Code tells each session what CoDNA holds, and files a note of the session when it ends, with no token | Accepted; built; extended to Codex by 0068 |
| [0063](0063-a-keeper-proposes-wiki-changes-from-a-persons-new-raw-pages.md) | Each night a keeper proposes wiki changes from a person's new raw pages, and the person sees each proposal first | Accepted; built |
| [0064](0064-search-also-finds-pages-by-meaning.md) | Search also finds pages by what they mean, where management switches it on | Accepted; built |
| [0065](0065-self-hosting-is-one-command.md) | Self-hosting is one command, with an identity provider beside CoDNA | Accepted; built |
| [0066](0066-a-teams-recording-is-shared-with-the-people-invited.md) | Where management switches it on, a fetched Teams recording is shared, to read, with the people invited to the meeting who have an account | Accepted; built |
| [0067](0067-a-transcripts-speakers-can-be-named.md) | Someone who can read a transcript names its speakers, in the web UI or through their AI tool, and whoever added the recording is told; the named voice is remembered for the one who named it and named in their later recordings | Accepted |
| [0068](0068-codex-files-a-note-of-each-session-through-the-persons-own-hooks.md) | Codex files a note of each session through the person's own hooks, and a session is noted in the CoDNA of its folder | Prototype; not served by an instance |
| [0069](0069-a-desktop-app-signs-in-through-the-browser.md) | A desktop app signs in through the person's browser, single sign-on included, and gets a session of its own | Proposed |
| [0070](0070-chat-answers-run-on-the-server-and-a-person-keeps-several-sessions.md) | Chat answers run on the server, a person keeps several sessions, and a session can start sub-sessions that change pages without asking | Accepted; phase 1 built: answers run on the server, under a lease, and a window follows them again |
| [0071](0071-the-desktop-chat-works-in-a-folder-on-the-persons-computer.md) | The desktop app's chat works in a folder on the person's computer: the app runs the local tools the model calls, and a change there waits for the person | Proposed; built |
| [0072](0072-a-person-can-bring-their-own-model-keys.md) | A person can bring their own model keys, and choose the model their chat starts with | Accepted; built for the chat |

Format: Context · Decision · Consequences · Alternatives rejected.
