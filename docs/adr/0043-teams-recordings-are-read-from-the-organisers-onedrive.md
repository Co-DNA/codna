# 0043 · Teams recordings are read from the organiser's OneDrive, so Meet now meetings arrive too

**Status:** Accepted · 2026-11-11, the day it was proposed. Nothing is built yet. It adds a second way to find recordings to
[0041](0041-teams-recordings-are-fetched-into-raw.md) (Teams recordings are fetched into raw), and
uses the Microsoft sign-in of [0032](0032-a-connection-can-sign-in-with-oauth.md) (a connection
signs in with OAuth). What happens to a recording once it is found does not change.

## Context

0041 finds recordings with Microsoft Graph's `getAllRecordings`. Microsoft documents that call as
covering recordings "from scheduled onlineMeeting instances". On 2026-11-11 the first pilot test was
a **Meet now** meeting. It was recorded and ended, and it never arrived. More than 90 minutes later
Graph still listed no recordings for the organiser, across every page, and the importer had reported
no errors. Channel meetings are excluded too.

People use Meet now for the quick conversations that are often worth keeping. Telling them to
schedule a meeting instead works, but they forget.

The recording still exists. Since Microsoft retired the old recording policy in June 2025, Teams
saves every meeting recording to the **organiser's OneDrive**, in its Recordings folder. That
includes Meet now, recurring meetings and meetings a delegate created. Teams falls back to a
co-organiser's OneDrive, then the person who started recording, then temporary storage, only when
the organiser has no OneDrive or it is full. A channel meeting's recording goes to the channel's
SharePoint folder instead.

So reading the listed people's Recordings folders finds every recording 0041 finds, plus the ones it
can't. The question is how CoDNA gets to read those folders. Graph offers three ways:

| Permission | What CoDNA could read | Who sets it up |
|---|---|---|
| `Files.Read.All`, application | Every file in every OneDrive and SharePoint site in the company | IT, one consent |
| `Sites.Selected`, application, then one grant per person (`POST /sites/{their OneDrive}/permissions`, role `read`) | The whole OneDrive of each person granted | IT: one consent, then a grant per person, made with a tool that has `Sites.FullControl.All` (PnP PowerShell's `Grant-PnPAzureADAppSitePermission`) |
| `Files.Read`, delegated: each person signs in | That person's own files, only while they stay connected | IT consents once, if the company doesn't let people consent themselves; then each person signs in once |

`Files.Read.All` is far wider than recordings. No bank should grant it, and CoDNA shouldn't ask.

## Decision

**A person can connect their OneDrive, and from then on their recordings come from there.**

1. **Each person signs in with Microsoft once.** On their CoDNA settings page they choose
   **Connect Teams recordings** and sign in. This is the Microsoft sign-in of
   [0032](0032-a-connection-can-sign-in-with-oauth.md), using the company's own Entra app (the one 0041
   already uses), with the delegated scopes `Files.Read` and `offline_access`. CoDNA keeps the refresh
   token sealed, as it does for any OAuth connection, and never shows it.
   **Why delegated:** the person agrees for themselves, and can see and revoke it. CoDNA can never read
   more than that person can. IT doesn't make per-person grants, and nobody has to hand CoDNA a
   company-wide file permission.
2. **CoDNA reads only the Recordings folder.** It uses `GET /me/drive/special/recordings/children`,
   newest first. Special folders are found by name whatever language OneDrive uses. It takes only
   files whose `media.mediaSource.contentCategory` is `meeting`, so screen recordings and anything
   else a person keeps there are skipped. It keeps the IDs it has filed. A file is fetched once, as in
   0041, so a renamed or re-shared file is not filed twice.
3. **The recording is filed exactly as in 0041.** It becomes a raw page owned by that person,
   private until they share it, and the transcript follows. The title comes from the file name, which
   Teams makes from the meeting's subject and time ("Weekly sync-20261111_143005-Meeting
   Recording.mp4"). Without a subject it falls back to "Teams meeting" and the time.
4. **One source per person.** While a person's OneDrive is connected, CoDNA stops asking
   `getAllRecordings` for them, because the OneDrive folder holds those recordings too. If they
   disconnect, or the connection stops working, CoDNA goes back to `getAllRecordings` and says so.
   People who never connect keep 0041's behaviour, scheduled meetings only.
5. **A broken connection is the person's to fix, and they are told.** A refresh token can stop
   working: after 90 days without use, after a password reset, or when IT revokes sessions. Then CoDNA
   tells the person on their home page and by email, "Your Teams recordings stopped arriving: sign in
   again", and tells the admin in `codna teams status`. A connection never fails silently.
6. **What is already in the folder.** When someone connects, CoDNA files what is already there from
   the last 30 days, and offers the rest as a list they can pick from. It doesn't pull a year of
   recordings unasked.

**For a company that won't let people connect** (user consent blocked, and IT won't consent to
`Files.Read` for the app), the same importer can read the folder with `Sites.Selected` instead. IT
grants each listed person's OneDrive to the app, and CoDNA reads `/drives/{id}/root` children to find
the folder with the `specialFolder` facet `recordings`. That is a setting for the instance, not a
choice each person makes. It is built only if a company asks for it.

## Alternatives weighed

- **Schedule every meeting.** It costs nothing, and it is what we tell people today
  (`wiki:using-codna`). But people forget, and the conversations lost are often the useful ones.
- **`Files.Read.All` for the app.** One consent and no per-person step, but it reads every file in the
  company. Rejected.
- **`Sites.Selected` for everyone.** Narrow enough, but IT has to run a grant for each person,
  with a tool that holds `Sites.FullControl.All`. Then every new pilot member needs IT again, and
  nothing tells CoDNA when a grant is removed. It is kept as the fallback above.
- **Files.SelectedOperations.Selected on each Recordings folder.** This is even narrower, only that
  folder. But each grant breaks permission inheritance on the folder, the folder's ID has to reach
  CoDNA somehow, and a folder that is deleted and recreated loses the grant. Too fragile.
- **Change notifications on each OneDrive.** Faster than polling, but it needs a public webhook and
  subscriptions renewed every few days. Polling a small folder every few minutes is enough.
- **A bot that joins every call.** It needs a Windows service in Azure. Rejected in 0041 already.

## Consequences

- A person who has connected gets every meeting they organised and recorded: scheduled, recurring
  and Meet now.
- Each person signs in to Microsoft once, besides their CoDNA sign-in through the company's own
  provider. That is one more step in onboarding, and `wiki:using-codna` has to explain it.
- IT's part is small: consent once to `Files.Read` and `offline_access` for the existing app, if
  people may not consent themselves, and add the redirect address
  `https://<instance>/connections/oauth/callback` to it.
- Meetings someone else organised still arrive only in the organiser's CoDNA, as in 0041. Channel
  meetings are still not covered, because their recordings live in the channel's SharePoint.
- A recording Teams kept in temporary storage, because the organiser had no room in OneDrive, is not
  in the folder. It arrives only when the organiser moves it to OneDrive, as Teams asks them to.
- CoDNA holds a refresh token per connected person. Those tokens are sealed, revocable by the person
  in CoDNA and by IT in Entra, and are the first thing to delete when someone leaves.

## Open before building

- **The pilot customer's IT:** may people consent to `Files.Read` for the app themselves, or will
  IT consent for everyone? Either works.
- **A spike against the pilot tenant:** confirm that the Meet now recording from 2026-11-11 is in the
  organiser's Recordings folder, that its `media.mediaSource.contentCategory` is `meeting`, and what
  its file name looks like.
- **Whether a recording can be read before Teams has finished processing it.** If it can, CoDNA waits
  until the size stops changing between two polls.
