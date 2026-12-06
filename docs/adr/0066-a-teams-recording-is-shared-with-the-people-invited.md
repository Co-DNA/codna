# 0066 · A Teams recording is shared with the people invited to the meeting

**Status:** Accepted · 2026-11-30; built the same day. Amends [0041](0041-teams-recordings-are-fetched-into-raw.md),
whose rule was "what a person organised is what they get". Prompted by the pilot: a person recorded
a meeting someone else had organised, the recording was fetched and transcribed within ten minutes,
and they could not find it, because it was the organiser's page and private to them. Tornike chose,
on 2026-11-30, the people invited over the people who attended, and a setting of the instance over
each organiser's choice.

## Context

A fetched Teams recording becomes a raw page owned by the meeting's organiser, private until they
share it ([0041](0041-teams-recordings-are-fetched-into-raw.md)). That follows CoDNA's rule that a
page is its creator's until shared. But a meeting is not one person's upload. Everyone invited was
part of it, and whoever pressed Record is often not the organiser. In practice the organiser does
not know a page was filed for them, so nobody shares it, and the others conclude the recording was
lost.

Teams itself does not work this way. It gives the people invited to a meeting, inside the
organisation, access to its recording without the organiser doing anything.

Microsoft Graph names the people invited. The meeting CoDNA already reads for its subject
(`OnlineMeetings.Read.All`, under the same application access policy) also lists its `participants`:
the organiser and each invited person, with their sign-in name and Microsoft ID. Checked in the
pilot's tenant on 2026-11-30, with the permissions already granted: a meeting's four invited people
came back by address. Who actually joined is a different list, the attendance report, and reading it
takes a further permission (`OnlineMeetingArtifact.Read.All`), which that tenant refused with 403.

## Decision

**Where management switches it on, a fetched Teams recording is shared, to read, with the people
invited to the meeting who have an account.** It is a setting of the instance, `CODNA_TEAMS_SHARE`,
which is `organiser` at first and can be set to `invited`
([Settings](../reference/settings.md#microsoft-teams)). So an instance that fetches recordings today
keeps 0041's rule until someone chooses otherwise.

**The page still belongs to the organiser.** Ownership, the title and the transcript are as in 0041.
The organiser can take any of these shares back, as they can any share of their own page, and can
share it further. The others read; they do not edit, and they do not share on.

**The people are the meeting's invitation, as Graph gives it when the recording is filed.** Each
invited person is matched to an active person's account: by their Microsoft ID, when CoDNA has
already found them at Microsoft (everyone on the list of 0041, so a sign-in name that differs from
their address here does not matter), and otherwise by the address Graph names (`upn`). An invited
person with no account here gets nothing: not someone outside the company, not a colleague who has
never signed in. Agents and management never count. For a meeting in a series, it is the series'
invitation at that moment. An invitation that reaches more than 200 accounts is not shared at all:
that is a company meeting, and its organiser shares it with Everyone if they want that.

**Invited, not attended.** CoDNA shows nobody a recording Teams would not show them, and it needs no
new permission from the company's IT. Someone invited who missed the meeting reads it, which is
often why a meeting is recorded. Someone who joined by a forwarded link and was never invited does
not, and asks the organiser.

**The share is made at filing, in the organiser's name, and says why.** The page is shared as soon
as it is filed, so the others see it while it is still being transcribed. Each grant carries the
reason `meeting_invite`, which the share dialog shows as "invited to the meeting", and is in the
page's access history like any other grant.

**Everyone is told once.** Each person it is shared with gets the ordinary "shared with you" notice
in their inbox. The organiser gets one notice for the recording: that it was filed, and with whom it
was shared, with the page one click away to take a share back. An organiser must never find out
from someone else that their recordings are shared. When nobody invited has an account, nothing was
shared and nobody is told.

**Filing never waits for sharing.** If Graph does not give the invitation (a refusal, a timeout),
the recording is filed as in 0041 and the sharing is tried again on later runs, as a download is:
after 5 minutes, then doubling, up to 8 tries. Then it is given up until management asks again.
`codna teams status` counts each person's recordings filed but not yet shared, and
`codna teams list` shows them.

**Earlier recordings are shared by hand.** Switching the setting on shares nothing already filed.
Management shares one earlier recording with its invitation by its ID (`codna teams share <id>`),
whatever the setting says. That is in the management audit, and it tells the organiser like any
other. A sweep over everything filed before is left out on purpose: those organisers filed them
under the old rule.

## Settled, and left open

1. **On for the instance, not each organiser's choice.** There is no personal switch, because the
   organiser can take any share back and is told each time. A personal "keep my Teams recordings to
   myself" switch is small to add if someone asks for it.
2. **People who get an account later get nothing**, and ask the organiser. Keeping the invited
   addresses to share at someone's first sign-in would mean holding the addresses of people who
   never chose CoDNA, which 0041 avoided for organisers.
3. **A list invited as one address is still unchecked.** When an invitation names a distribution
   list, Graph may give the list, not its members. If so, those people are not shared with, and
   the organiser's notice is where that shows.

## Consequences

- A person invited to a recorded meeting finds its transcript in their own search and their AI
  tools, minutes after the meeting, without asking anyone.
- A transcript reaches further than a video link does. The same people could open the recording in
  Teams, but text that search and AI tools read is easier to find and to quote. That is the point of
  the feature, and it is why it is a setting and why the organiser is told.
- CoDNA follows the invitation once. If the organiser later narrows who may open the recording in
  Teams or OneDrive, CoDNA does not hear of it; they take the share back here too.
- A weekly meeting with many invited people puts one notice a week in each inbox.
- Nothing changes for uploads, for CoDNA's own meetings, where the starter invites people
  ([0040](0040-a-meeting-can-be-planned-for-a-time.md)), or for an instance that leaves the setting off.

## Alternatives weighed

- **Share with those who attended.** It reads closer to "the people in the room", but it needs
  another Graph permission and another round with the company's IT, it leaves out the invited person
  who missed the meeting, and it is narrower than what Teams does. It can be added later as a second
  value of the setting.
- **Tell the organiser and let them share.** A notice "your recording was filed, share it with the
  four people invited?" keeps every share a person's act. It is the least surprising, and it still
  depends on the organiser acting, which is what failed.
- **File a copy for each invited person.** Everyone would own a page, with several transcripts of
  one meeting, each transcribed and paid for, and edits and comments scattered. One page, shared, is
  what sharing is for.
- **Give the recording to whoever pressed Record.** Graph does not reliably say who that was, and
  the others invited would be no better off.
- **A shared folder for all Teams recordings.** Simple, and it shows every meeting to everyone with
  the folder, including meetings they were never invited to.
