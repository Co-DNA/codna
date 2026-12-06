# Skills

A skill tells an agent how your team does a task: how to write a proposal for a customer, how to
answer a question about refunds, what goes in a weekly report. In CoDNA a skill is an ordinary page
in the wiki's `skills` folder. An agent is told about it when it connects, and reads it when a task
fits. Your own skills reach your own agents; a skill reaches other people's when it is shared with
them and was written by one of the [skill writers](#who-is-told-about-it) your instance names.

This works in Claude, ChatGPT, Claude Code and any other client that reads what an MCP server tells
it on connect. It works for your own [agents](agents.md) too. The decision is
[adr/0022](adr/0022-skills-are-wiki-pages.md).

## Writing one

Create a page directly in `wiki/skills`, for example `wiki:skills/write-a-proposal`:

```markdown
# Write a proposal

Use when someone asks for a proposal to a customer, or to turn meeting notes into one.

1. Read the customer's page in wiki/customers and their latest meeting notes.
2. Start from the [proposal template](write-a-proposal/template.md), and keep its sections.
3. Price from the [price list](../sales/prices.md). Never offer a discount above 10%.
4. Save the draft in output and give the person its address.
```

- **The first paragraph says when to use the skill.** The agent decides by it, so write it about
  the task: "Use when …". It is cut at 300 characters. If the page's frontmatter has a
  `description`, as a `SKILL.md` does, the description is used instead.
- **The rest of the page says how:** the steps, the defaults, what good looks like and what to
  avoid.
- **Link to the material it relies on,** such as a template, a policy or past examples. Pages in
  folders beneath `skills`, such as `wiki:skills/write-a-proposal/template`, are not skills, so a
  skill's own material can sit beside it.
- **A draft is not listed,** so you can mark a skill as a draft while you write it. An archived
  page is not listed either.

## Skills CoDNA comes with

Some skills are written here, for tasks CoDNA itself supports. Copy one into a page directly in
`wiki/skills`, with the same name, and share it to read as below.

- [build-a-scheduled-report](skills/build-a-scheduled-report.md): a report written again and
  again, on a schedule or when something happens, from a source's data and a template the person
  agrees after a preview ([adr/0026](adr/0026-scripts-ask-a-model.md)).
- [ask-a-question](skills/ask-a-question.md): work that must wait for a person's decision, put
  to them as a question with the answers they may give, and acted on when they answer
  ([adr/0045](adr/0045-a-question-is-answered-once-and-the-answer-goes-back.md)).

## Who is told about it

An agent is told to follow a skill, so being able to read a page in the folder is not enough to be
told about it: anyone can write a page there and share it with Everyone. Two things decide it.

- **Your own skills are yours.** A skill you saved is listed for your own agents, shared or not, so
  you can write one and try it.
- **A skill reaches other people only from a skill writer.** Whoever runs the instance names the
  skill writers: the people whose skills the team's agents are given. A skill is listed for
  someone else when it is shared with them, as any page is, and the version that stands was saved
  by a skill writer. Share it with a group or with Everyone to reach their agents.
- **Whoever saved it last is who it comes from.** When someone who is not a skill writer edits a
  skill, moves it or restores it, it stops being listed for everyone but them, until a skill writer
  saves it again: an edit, or a revert to the version they wrote, is enough. So giving someone write
  on a skill does not let them write instructions for everyone else's agents.
- **Any other page in the folder is an ordinary page.** People it is shared with can read it and
  find it by search; their agents are not told to follow it, and it is not served as a slash
  command or a resource.
- **An agent** ([agents.md](agents.md)) is given the skills its responsible people shared with it,
  theirs or a skill writer's.

Someone who is not a skill writer is told so when their AI tool saves a page in the folder, with
who the skill writers are.

### Naming the skill writers

No one is a skill writer until named, so on a new instance each person's skills are their own.
Whoever runs the instance names them, and the change is in the management audit:

```sh
codna skills writers                          # who they are
codna skills writers --add dana@acme.test     # name someone
codna skills writers --remove dana@acme.test  # their skills leave other people's lists at once
codna skills writers --none
```

Through the management API it is `GET /api/manage/skill-writers`, and `PUT` with
`{"writers": ["dana@acme.test"]}`, the whole list. Name the few people who maintain the team's
skills: what they save in `wiki/skills` and share is what colleagues' agents are told to follow.

## How an agent uses it

When an agent connects, the instructions CoDNA sends it end with the skills it is given, 50 at
most. One line names them all, and then each gets its address, title and first paragraph. When a
task fits one, the agent reads it with `get_document` and follows it, along with the pages it
links to.

- **Give a skill a name that says what it is for,** such as `write-a-proposal`, because its name
  is its address. Claude Code keeps only the start of what a server tells it, and that covers the
  line of names but not the descriptions after it. In Claude Code the agent chooses by name.

- **The list is made when the agent connects.** A new skill shows up in the next conversation. A
  skill you edit is read as it is now.
- **A skill is guidance, not an order.** The agent is told that a skill was written by people in
  your organisation, and does not override the person it is working with.
- **If an agent misses one, ask for it by name:** "use the write-a-proposal skill".

## Picking one yourself

Each skill you are given is also served the way clients show things to people
([adr/0059](adr/0059-skills-are-served-as-mcp-resources-and-prompts.md)):

- **As a slash command, in Claude Code:** type `/` and pick `/mcp__codna__write-a-proposal`, with
  what you want done after it. The skill is loaded for that task. Every skill is there, not only the
  dozen the instructions name.
- **As a resource, `skill://write-a-proposal`:** Claude Code offers it as an `@` mention, and
  claude.ai as something to attach. It reads as a `SKILL.md`, with its name and description first.
- **Made when asked for,** for you: a skill you can no longer read, or one someone who is not a
  skill writer saved since, is gone from both at once, and an edited one is served as it is now.
  Drafts and pages in folders beneath `skills` are not served.
- Using a skill this way counts as reading its page, as `get_document` does
  ([adr/0033](adr/0033-reads-and-edits-name-the-ai-tool.md)).
- ChatGPT and most other clients show neither; there, the instructions and `get_document` are how
  skills are found.
