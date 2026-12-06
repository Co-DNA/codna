# Keep pages checked

Use when you read, rely on, or are asked to review wiki pages and need to know whether they are still true: an answer that rests on a page, a runbook you are about to follow, a page that turns out to be wrong, or a team that wants its important pages reviewed on a schedule. It says how to read a page's check, when to mark one outdated, when a person should check one, and how to set up a review.

## Read the check before you rely on a page

`get_document`'s header has a `check:` line for every wiki page someone checked or marked:

- **checked** by a person, until a date: rely on it, and say who checked it if it matters.
- **expired**: it was checked, and the date passed. It may still be right; say so when your answer rests on it ("last checked by Nino on 28 November").
- **outdated**: someone said it is wrong, and why. Don't present it as current. Say what they said, and look for what replaced it.
- **no line**: nobody has checked it. Weigh it by its date and its sources.
- **"(now 14)"** after the version means the page changed since it was checked: the check is for an older version.

`search` and `list_documents` show `check` on each result; `search` with `check: checked` keeps to pages a person stands behind.

## Say whether a page helped

After a page answered, or failed to answer, what you were asked, call `page_feedback` once for it in the conversation: `helped`, or `fell_short` with a note on what was missing or unclear and what you were trying to find out. It tells no one and names no one; the page's readers see the verdicts counted by tool. Keep personal data out of the note.

## Say what is missing

When you searched and nothing in the knowledge base answers what you were asked, call `report_gap` once for that topic in the conversation: the subject in general words (never the person's question, names or personal data) and the wiki folder where the answer belongs. The folder's readers see it, with no names, and can write the page. When you later find or write the page that answers a gap, `close_gap` with it.

## Mark a page outdated when you find it wrong

When something you were given, or the work you are doing, shows a page is wrong, call `check_document` with `state: outdated` and a reason that says **what is wrong and where**, in a sentence or two: "Step 3 runs deploy.sh; it is hosting/deploy.sh since 2026-11-20 (see ../raw/2026/11/deploy-change.md)." Its owner, and whoever last checked it, are told.

- Mark it only for a mistake you can name, not for a page you merely could not confirm.
- If you know the fix, also suggest it with `suggest_edit`; the mark tells people not to trust the page until someone does.
- Took a wrong mark? `check_document` with `state: unchecked` takes your own mark off.

## Checking a page is a person's word

`state: checked` means the person you work for read the page and it is current. Do it only when they tell you so ("I went through the onboarding page, mark it checked for six months"), never on your own judgment, and only for pages they can edit. Pick `until` from what they said: `90d`, a date (with `time_zone`, theirs, when you know it, so the check lasts all of that day where they are), or `none` for a page that records something fixed.

## Set up a review

For pages a team wants kept current, an automation does the chasing ([set up an automation](../automations.md)):

- **Ask when a check runs out.** On `document.checked`, when `event.check.state` is `expired`, put a question to the team that owns the page ("Is the deploy runbook still right?") with `actions.putQuestion`, or post to Slack or Teams with `actions.post`.
- **List what needs a look.** On a schedule, `codna.find({ space: 'wiki', pathPrefix: 'ops', check: 'expired' })` and `check: 'outdated'`, written into a page with `actions.write`.
- **Flag what a source contradicts.** A script that reads another system may call `actions.markOutdated(reason, { document })` on the page it contradicts. A script never marks a page checked.
