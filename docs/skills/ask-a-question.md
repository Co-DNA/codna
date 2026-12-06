# Ask a question

Use when work must wait for a person's decision before you go on: approving something before it is sent ("send this reply?"), checking a draft or fields you pulled from a document, confirming a fact before you rely on it ("is this page still true?"), or choosing between options someone else owns. Put it to them with `put_question`; they answer in CoDNA, and you act on the answer.

It covers whether to ask at all, whom to ask, how to word the question and its answers, and what to do when the answer comes, or does not.

## First, should you ask?

1. **The person you work with is here: ask them in the chat.** A question is for someone who is not in this conversation, or for a decision that must be recorded.
2. **It is an edit to a page: suggest it.** `suggest_edit` waits for the page's owner with the change shown. A question is for decisions that are not edits.
3. **Nobody needs to decide: don't ask.** A question takes someone's time. Ask when a wrong guess costs more than their minute.
4. **Check `list_questions` with `which: asked`** for one you already asked and is still waiting. Don't ask twice.

## 1. Whom to ask

- **The person who owns the decision,** by email, or **a group** (`group:slug`) when anyone in it may decide. From a group, the first answer counts. `list_groups` lists them.
- **Four eyes:** name whoever started the work in `not`, so they cannot approve their own request.
- Not Everyone, and not an agent. At most 20 people or groups.

## 2. Word it

- **The text says what is being decided and what happens on each answer,** in two or three sentences: "Loyalty will send the November cashback SMS to 41,200 customers at 10:00. Send it, hold it, or send it back with changes?"
- **Link the pages it rests on** rather than pasting them: each person opens a link with their own access, and asking shares nothing.
- **The thing to approve goes in `draft`,** not in the text: a letter, an SMS, the fields you extracted. Mark the answer that may correct it `changes: true`, and the person's version comes back.
- **One to six answers, each a short verb or phrase** (at most 40 characters): "Send it", "Hold", "Not mine". Make the cautious answer need a `comment` when the reason changes what you do next.
- **`due`** matches the work: an hour for a send at 10:00, a week for "is this page still true?". Decide beforehand what you do if it expires.
- **`data`** carries what you need to pick up again: a run id, a page address, a ticket. Nobody else sees it.

For example:

```json
{
  "to": ["group:marketing-leads"],
  "not": ["nino@example.com"],
  "text": "The [November cashback campaign](../wiki/campaigns/november-cashback.md) goes to 41,200 customers at 10:00. Send it as drafted?",
  "draft": "Your card: 5% back on transport until 30 November. Details: …",
  "answers": [
    { "label": "Send it", "changes": true },
    { "label": "Hold", "comment": true }
  ],
  "due": "2026-11-20T09:30:00Z",
  "data": { "campaign": "nov-cashback", "run": "2026-11-19-0800" }
}
```

## 3. Tell the person you work with

Say that you asked, whom, and by when it is due, and give its link (`url`). Don't wait in the conversation for the answer: it can take minutes or days.

## 4. When the answer comes

- **Read it with `get_question`.** An agent may also have it posted to its webhook or routine ([Hearing its answers](../agents.md#hearing-its-answers)); the post is a signal, and `get_question` is the record.
- **Check `shown`** against what you asked, and use `draft` as the person left it when the answer carried changes. `changed` says whether they changed it.
- **Act on exactly what was answered.** CoDNA carries out nothing. "Hold" with a comment means hold, and say why where the work is tracked.
- **`expired` means nobody decided.** Don't treat it as yes. Ask someone else, or tell whoever is waiting.
- **To change a question, withdraw it** (`withdraw_question`) and ask again. A question never changes once asked.

## Never

- Answer a question for someone, or ask a person to answer in the chat instead of in CoDNA.
- Put a secret, a password or a customer's full card number in a question.
- Ask the same question again because the first is slow. Remind them where they work instead: a notice automation can post to Teams or Slack ([Telling people a question waits](../automations.md#telling-people-a-question-waits)).
