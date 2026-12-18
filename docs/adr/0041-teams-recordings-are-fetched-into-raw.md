# 0041 · Teams meeting recordings are fetched into raw, for the people who organised them

**Status:** Accepted · 2026-11-11, a first version (below). Proposed 2026-11-10. Corrected 2026-11-27:
the application access policy is required, not optional (see *Only for the people listed*).
Amended 2026-11-27: the list can name a whole email domain (see *A domain on the list*), and
recordings can come from two tenants (see *Two tenants*). Amended 2026-11-30 by
[0066](0066-a-teams-recording-is-shared-with-the-people-invited.md): an instance can share each
recording with the people invited to the meeting. Builds on [0017](0017-recordings-become-raw-transcripts.md)
(recordings become raw transcripts) and [0032](0032-a-connection-can-sign-in-with-oauth.md)
(connections sign in with OAuth).

## Context

A company that meets in Microsoft Teams can already bring its meetings into CoDNA, by hand: someone
records the meeting, downloads the MP4 from Stream or OneDrive after it, and uploads it, and
the recording becomes a raw page and then a transcript ([0017](0017-recordings-become-raw-transcripts.md)).
Nobody keeps that up for long. What such a company wants is that a recorded Teams meeting is in CoDNA,
transcribed, without anyone doing anything.

Microsoft Graph can do this. It lists every recording of the meetings a person organised
(`getAllRecordings`), and its delta query returns only the recordings added since the last time
CoDNA asked. Reading recordings this way takes an **application** permission,
`OnlineMeetingRecording.Read.All`. Graph offers no delegated (signed-in person) form of this list, so
the per-person OAuth connections of [0032](0032-a-connection-can-sign-in-with-oauth.md) cannot do it.
An automation can't do it either: a recording is hundreds of megabytes, and a script has 500 ms.

Teams' own transcripts are not a substitute. Teams does not transcribe every language its users
speak, and the transcription service ([0017](0017-recordings-become-raw-transcripts.md)) does.

## Decision

**An instance can fetch its Teams recordings.** An admin sets up *Microsoft Teams* once for the
instance with an app registered in the company's own Microsoft Entra tenant: the tenant's ID, the app's
client ID, and its secret or certificate. The company owns the app, grants its consent, and can
revoke it at any time. The secret is sealed like a connection's ([0032](0032-a-connection-can-sign-in-with-oauth.md))
and is never shown again. CoDNA signs in as the app with the client-credentials grant.

**Only for the people listed, never for the whole company.** The admin lists the people whose
meetings are fetched, by email. Each one becomes a Microsoft user ID, read once from Graph (`User.Read.All`).
Every few minutes CoDNA follows each person's delta link and lists what is new. Nobody else's
meetings are read, whatever the app's permission would allow.

**A list Microsoft stops answering starts again** (amended 2026-12-18). Microsoft can come to time
out (504) on a person's saved delta link, run after run, while a fresh list for the same person
answers within a minute or two. Until then, that person's new recordings were never listed, and
only `codna teams status` said so. Now a saved link that Microsoft has forgotten (410) or cannot
answer (a server error or a timeout) starts the person's list again from the beginning, once a run.
Their older recordings are listed again but not filed twice. A refusal or throttling (429) is not
retried this way, and `codna teams status` still shows the trouble when the fresh list fails too.

**People see how it is going** (amended 2026-12-18). Between the end of a meeting and its page there
is a wait nobody at the company controls: Microsoft lists a recording some minutes after the meeting
ends, CoDNA asks every few minutes, and a long recording takes a while to fetch. Before, that wait
looked the same as a fetch that had stopped, and only management could tell them apart. Now, where
recordings are fetched, Home says that recorded meetings arrive by themselves and when CoDNA last
asked Microsoft. A person whose meeting Microsoft has listed sees it there until its page is filed:
being fetched, waiting for Microsoft to give it (and when CoDNA tries again), or given up on, for
management to try again. A person is told when Microsoft did not answer about the meetings they
organised the last time it was asked, a timeout or a server error, and that CoDNA asks again; a
refusal, such as someone with no Teams licence, is management's to see and is not shown. People see
only their own meetings' recordings: one listed for nobody stays with management
(`codna teams list`), and agents see none. The route is `GET /api/me/teams`.

**A domain on the list** (amended 2026-11-27). An entry can also be `@example.com`. It stands for
every person with an active CoDNA account at that domain, as of each run. So someone who joins the
company is covered from their first sign-in, and someone whose account is switched off stops being
asked about. Agents and management never count. The pilot asked for this so that the feature is there
for everyone, without IT or an admin adding names one by one.

It is still never the whole company. A person at the domain who never signs in to CoDNA is never
asked about, and none of their meetings are read. That is the difference from listing every
address in the tenant. Listing every address would also queue the recordings of people who never chose
CoDNA, and file them into their account the first time they sign in, which they might not expect.

Not everyone at a domain uses Teams. Some have no Microsoft account, or no licence to record. For
such a person a failed lookup is kept for `codna teams status` and logged quietly, and it doesn't fail
the run for anyone else. A person listed by address still fails loudly, as before, because an admin
named them on purpose.

A domain only reaches people in this app's tenant. A company that runs two Microsoft tenants needs
an app in each.

**Two tenants** (amended 2026-11-27). A company's people can sit in two Microsoft tenants. The pilot
is one: one domain's people are members of one tenant, and the other domain has its own. In the
first tenant, the second domain's people appear only as guests, whose recordings are kept in their
home tenant. So an instance can set up a second tenant (`CODNA_TEAMS_2_*`): an app the company
registers there, with the same permissions and the same access policy, and its own list. Each
organiser is kept with the tenant they were found in. Their recordings are listed and downloaded
with that tenant's app, and a Graph client refuses any URL that isn't its own.

A person is fetched from one tenant only. The settings refuse an address or @domain on both lists,
and an address on one list whose domain is on the other. Someone found in one tenant and later put
on the other list is reported, not asked about twice. Organisers found before the second tenant
existed belong to the first one. Two tenants is a limit of the settings, not of the design. A third
would add a third set of settings, which nobody needs yet.

**The company's IT also grants the app an application access policy.** This step is required.
Microsoft lists recordings on the Graph permissions alone, but it refuses to download them, or to
read the meeting's subject, until a Teams application access policy covers the organiser. Each
download answers 403 *Application is not allowed to perform operations on the user … neither is
allowed access through RSC permission evaluation*. The policy is made and granted in Teams
PowerShell (`New-CsApplicationAccessPolicy`, then `Grant-CsApplicationAccessPolicy`). Neither the
Entra admin center nor the Teams admin center offers it. It is granted per person, per group, or to
the whole company (`-Global`). A grant per person or per group lets Microsoft enforce the same list
CoDNA keeps. A global grant leaves CoDNA's list as the only limit. A new grant takes effect within
about 30 minutes. The pilot found this on 2026-11-11, and the first recordings were filed on
2026-11-27, two minutes after IT granted the policy.

**A recording becomes a raw page owned by its organiser.** CoDNA downloads the recording's content
and files it as an ordinary recording ([0017](0017-recordings-become-raw-transcripts.md)). The raw
page belongs to the organiser's CoDNA account and is private to them until they share it, like
anything they upload. It is titled with the meeting's subject and time when Graph gives them
(`OnlineMeetings.Read.All`), and otherwise with the time. The transcript follows as it does for an
upload. A recording is fetched once: its Graph ID is kept, so a delta link replayed after a
Microsoft service update does not file it twice.

**The organiser is matched by ID, and by email only once.** The recording names its organiser by
their Microsoft (Entra object) ID, not by email. CoDNA matches in this order:

1. A CoDNA account already linked to that ID.
2. A CoDNA account whose sign-in carries that ID. This happens when the instance signs in through
   Entra and passes the `oid` claim on. The account is linked.
3. A CoDNA account with the same email as the Microsoft user (`mail`, then `userPrincipalName`).
   The account is linked, so later renames and aliases don't matter.

A recording whose organiser matches nobody is not given to anyone. It waits on a *Not matched* list
that only admins see. There the admin links the Microsoft user to an account, which files the
waiting recordings, or deletes the recording. An admin can also unlink a wrong match.

**Company sign-in comes first.** Matching by email works only if a person's CoDNA email is their
work email. So an instance that fetches Teams recordings should sign in through the company's own
provider: Entra, or the provider its Microsoft 365 accounts come from. That provider then creates
CoDNA accounts on first sign-in
(`CODNA_OIDC_AUTO_PROVISION`, under [Identity](../reference/settings.md#identity)).

## The first version

The first version is what one company's pilot needs, set up by whoever runs the instance rather than
through a screen:

- **Settings, not a page.** The app is three settings: `CODNA_TEAMS_TENANT_ID`, `CODNA_TEAMS_CLIENT_ID`
  and `CODNA_TEAMS_CLIENT_SECRET`. The secret lives where the SMTP password does, beside the instance's
  other secrets, rather than sealed in the database. The people are `CODNA_TEAMS_ORGANISERS`, by email,
  and Microsoft is asked every `CODNA_TEAMS_INTERVAL` (5 minutes). See
  [Settings](../reference/settings.md#microsoft-teams).
- **Matched by email only.** Each listed address is both the person's CoDNA address and their Microsoft
  sign-in name or mail. The recording's organiser is that listed person by construction, because each
  person's list asks Graph only for meetings they organised, and an organiser Graph names otherwise is
  ignored. Steps 1 and 2 of the matching above, by a linked Entra ID, wait for the admin page.
- **Not matched means no account yet.** A recording whose organiser has no CoDNA account waits and is
  looked at again every 10 minutes. With company sign-in it is filed at their first sign-in.
- **The command line in place of the admin page.** `codna teams status` shows each person and how
  their list is going, and `codna teams list` shows the recordings not filed. `assign`, `retry` and
  `discard` settle one recording, and each is in the management audit.
- **A failed download** (Microsoft refusing, or a download cut short of its announced length) is tried
  again: after 5 minutes, then doubling, up to 8 tries, about a day. Then it is `failed` until someone
  retries it. A recording is never filed half.

What waits for a second company: the admin page with the list and the *Not matched* list, the
secret sealed in the database, and linking by Entra ID.

## Alternatives weighed

- **A Teams app added to each meeting** (resource-specific consent,
  `OnlineMeetingRecording.Read.Chat`). Access covers only meetings the app was added to, which a
  cautious company may prefer. But it needs a published Teams app, approval in the company's app
  catalogue, and someone adding it to every meeting. It remains the way forward if a company refuses
  a tenant-wide permission. The importer would be the same, only its list would come from the app's
  installations.
- **Change notifications instead of polling.** Graph can push new recordings. That needs a public
  webhook, an encryption certificate, and subscriptions renewed before they lapse. A delta query
  every few minutes gives the same result with none of that, a few minutes later.
- **A bot that joins the call.** Live media in Teams needs a Windows service hosted in Azure.
  That's far too much for what a recording already gives.
- **Downloading from OneDrive or SharePoint.** Recordings are files there, but finding them means
  reading people's drives, which is a wider permission than reading recordings.

## Consequences

- A recorded Teams meeting is a raw page and then a transcript, minutes after the meeting ends,
  with nobody uploading anything.
- Only recorded, scheduled meetings arrive. Someone has to press Record, or the meeting has to be set
  to record itself. Graph lists recordings of scheduled meetings only: a **Meet now** meeting or a
  channel meeting never appears, so its recording has to be uploaded by hand. The pilot's first test
  was a Meet now meeting and found exactly this (2026-11-11).
  [0043](0043-teams-recordings-are-read-from-the-organisers-onedrive.md) decides to read the
  organiser's OneDrive instead, where every recording lands, Meet now included.
- The company's IT does the setup in its tenant: register the app, grant consent, and grant the app
  an application access policy in Teams PowerShell. Without the policy every download is refused.
  CoDNA never holds more than that app's secret.
- What a person organised is what they get. Attendees see the transcript only when the organiser
  shares it, unless the instance shares recordings with the people invited
  ([0066](0066-a-teams-recording-is-shared-with-the-people-invited.md)).
- Recordings are fetched from the moment the person is added, plus what Graph still lists from
  before. Teams deletes recordings after its own retention period, so older meetings may be gone.
