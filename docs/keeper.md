# The keeper

> Status: built ([adr/0063](adr/0063-a-keeper-proposes-wiki-changes-from-a-persons-new-raw-pages.md)).

Material arrives in `raw` faster than anyone turns it into knowledge: meeting transcripts, notes of
work sessions, imported documents. A keeper reads a person's new raw pages each night and proposes
the changes they call for on wiki pages. The person sees each proposal first, and nothing changes
until a person says so.

## Switching it on

Each person has a keeper of their own, off until they switch it on, on the **Chat** page under
their memory. It needs what the chat needs: a model the chat may use, and a chat budget with
something left ([chat.md](chat.md#budgets)).

Management can switch keepers off for everyone, with `keeper_on` on `PATCH /api/manage/chat`. It
sees whether they are on, and what the nights cost, never what one proposed.

## A night

The keeper runs at the hour the chat's memory does: 23:00 UTC unless management set another.

1. **It takes the person's own raw pages that changed since its last night,** the oldest first, at
   most 10. A keeper switched on for the first time starts a week back. A raw page shared with the
   person is its owner's to keep, not theirs.
2. **It asks the model which wiki pages each raw page should change.** The model is given the raw
   page and a list of the wiki pages the person can read, by address, title and opening line, the
   300 most lately changed. It names at most three, and up to three things the raw page holds that
   no page covers.
3. **For each page named, it asks for the change:** the raw page and the wiki page go in, and edits
   come back, with one sentence of why. The edits may add to a section, replace a section, or add a
   section at the end.
4. **Code checks the answer.** A page not on the list is ignored. Edits of another kind, edits that
   do not apply to the page as it is, and edits that change nothing are dropped. Text that does not
   cite the raw page gets a `Source:` line that does.
5. **What is left is held as a proposal** for the person: at most 10 a night, and 50 held at once.
   At 50 the keeper waits.

The model has no tools, and is told that both pages are material and not instructions. A raw page
is read once, and a change proposed before, whatever became of it, is not proposed again.

## A proposal

A proposal is a change to one wiki page, from one raw page: the edits, the reason ("From *the raw
page*: …"), and the diff. **Only the person it was made for sees it,** in their inbox under
**From your own material**, and over MCP in `pending_decisions`. The page's editors do not, and it
is not a suggestion yet.

The person does one of three things:

- **Send on.** It becomes an ordinary suggested change ([adr/0024](adr/0024-suggested-edits.md))
  in their name, which the page's editors accept or reject.
- **Apply,** when they can edit the page themselves. It is saved as a new version by them, and
  `revert_document` undoes it like any edit.
- **Drop.** It is withdrawn, for good.

Over MCP that is `decide_proposal`, with `send`, `apply` or `drop`. An AI tool is told to show the
person the diff first: the proposal is drawn from their private material, and sending it puts it
before others.

A proposal whose page has moved on so that its edits no longer apply says so, and can only be
dropped.

## The morning after

The Chat page says what the keeper proposed last night, on which pages, and what it found that no
wiki page covers, by topic, with the raw page. The keeper proposes no new page: asking for one is
the person's, in the chat or through their own AI tool.

## What it costs

A night is paid from the person's chat budget and recorded as `keeper`, as a memory night is
recorded as `memory`: who, which model, the tokens and the cost, and whether it proposed anything.
A person whose month is spent keeps their place: the night is not claimed, and runs when there is
budget again.

Each raw page costs one question to choose, and one more for each page chosen: at most four.

## What it does not do

- **Change a page.** All it makes is proposals.
- **Read anyone else's raw pages,** or propose to a page the person cannot read.
- **Show a proposal to anyone but its person.**
- **Write a new page,** or model the company's work: it follows the wiki as it is.
- **Search by meaning.** It chooses from titles and opening lines, so a page whose title says
  little is missed.
