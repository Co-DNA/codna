# Transcription

CoDNA turns a recording into a transcript in `raw`. It does not transcribe anything itself.
It hands the recording to a **transcription service** at `CODNA_TRANSCRIBE_URL` and writes
the page from what the service answers. Speech-to-text is conversion, like reading a PDF's
text: the core calls no language model and knows nothing about engines or what a service
keeps ([adr/0010](adr/0010-mcp-first-no-llm-inside.md), [adr/0017](adr/0017-recordings-become-raw-transcripts.md)).

This page is the contract between the two. It is small on purpose, so that anyone can put
their own server behind it: a Whisper on a GPU box, a wrapper around a cloud API. The
hosted service at codna.me is one implementation of it.

## Settings

- `CODNA_TRANSCRIBE_URL`: the service's base URL, such as `https://scribe.example.com`.
  CoDNA appends the paths below to it. Unset, recordings are kept and their pages say they
  were not transcribed.
- `CODNA_TRANSCRIBE_TOKEN`: the bearer token CoDNA sends. One per instance: the service
  knows which instance is calling by its token.

## Version 1

Every path starts with `/v1`. Every request carries `Authorization: Bearer <token>`.

Within v1, either side may add **optional** fields, and both ignore fields they do not know.
Anything else (a field removed or renamed, a meaning changed, a new required field) is a
`/v2`, and a service keeps answering `/v1` until the cores calling it have moved.

### Read the policy

```
GET /v1/policy
```

```json
{
  "retained": true,
  "notice": "Recordings on this workspace are kept to improve speech recognition for Georgian."
}
```

- `retained`: whether the service keeps a copy of recordings it is sent, for any purpose
  beyond answering the job.
- `notice`: words for the people being recorded. Required when `retained` is true; may be
  empty when it is false.
- `tracks`: optional; true when the service takes a meeting as several tracks, one per person
  ([below](#send-a-meeting-as-tracks)). Absent or false, CoDNA sends a meeting's mix as an ordinary
  recording.
- `speech`, `speech_engine`, `speech_voice` and `speech_max_characters`: optional; whether and how
  the service reads pages aloud ([Speech](speech.md)).

CoDNA reads this before someone records or uploads, and shows the notice beside Record and
Upload while it is not empty. It caches the answer for a minute. A service that cannot say
should answer an error rather than guess: CoDNA then tells people it could not check.

### Submit a recording

```
POST /v1/jobs?filename=board-meeting.mp4
Content-Type: video/mp4
Content-Length: 1834127360
Idempotency-Key: 0192a4c6-6f1e-7c3a-9e55-3c1d2f0a9b11

<the recording's bytes>
```

- The body is the recording exactly as CoDNA holds it: audio or video, in whatever
  container it arrived in (WebM, Ogg, MP4, M4A, MP3, WAV, MOV, Matroska…). Turning video
  into audio, and splitting long recordings to an engine's limits, is the service's job.
- `Content-Type` is what CoDNA sniffed from the bytes, not what the file was called.
- `filename` is the name it was uploaded under, for the service's logs. It may be absent.
- The body can be large: an hour of video is a gigabyte or two, and CoDNA takes recordings up
  to `CODNA_MAX_RECORDING` (4 GiB unless set). It is streamed, with its length given. A
  service that takes less answers `413` with the limit in `error`.
- `Idempotency-Key` is CoDNA's id for this attempt. CoDNA can stop after sending and before
  hearing the answer (a restart, a lost connection), and then sends the same recording again
  with the same key. The service answers that with the job it already has, rather than
  transcribing, and charging for, the same recording twice. A retry a person asks for is a
  new attempt with a new key.

```
202 Accepted

{ "id": "j_7HxK2", "status": "queued" }
```

The job id is the service's, opaque to CoDNA, at most 200 characters.

### Send a meeting as tracks

A [meeting](meetings.md) is recorded with each person on their own track, so that its transcript can
name real people instead of guessing them apart. A service whose policy says `"tracks": true` takes
those tracks as one job, on the same path, as a multipart form:

```
POST /v1/jobs?filename=weekly-sync.ogg
Content-Type: multipart/form-data; boundary=…
Content-Length: 14358167
Idempotency-Key: 0192a4c6-6f1e-7c3a-9e55-3c1d2f0a9b11

part "tracks" (application/json), first:
  [{"part": "t1", "speaker": "Nino Beridze", "offset": 0.0},
   {"part": "t2", "speaker": "Levan (guest)", "offset": 63.4}]
part "t1" (filename "weekly-sync-t1.ogg", Content-Type audio/ogg): the track's bytes
part "t2" (filename "weekly-sync-t2.ogg", Content-Type audio/ogg): …
```

- The list comes first, then each track as its own part, named `t1` to `tN` in order, with a
  `filename` and the track's `Content-Type`.
- `speaker` is the name the track's words carry in the transcript. Several tracks may share one:
  someone who left the call and came back.
- `offset` is where the track starts, in seconds on the meeting's clock.
- Up to 50 tracks. The form's length is given and its bytes are streamed from disk, so a service
  should read it part by part rather than hold it in memory. Their bytes together count against the
  service's size limit (`413`).
- Answers, idempotency and errors are as for one recording: `202` with the job.

The result is as for one recording, except that `speakers` are the names given, in the order each
first speaks (one who never speaks is left out), every segment's `speaker` is one of them, and
`duration` is the meeting's: the latest track's offset plus its length.

### Ask how a job stands

```
GET /v1/jobs/{id}
```

```json
{ "id": "j_7HxK2", "status": "running", "progress": 0.4 }
```

- `status`: `queued`, `running`, `done` or `failed`.
- `progress`: optional, 0 to 1, shown to the person waiting.
- `error`: when `failed`, why, in words for the person who uploaded the recording
  ("The recording has no sound in it."). Not a stack trace.
- `result`: when `done`, the transcript (below).

There is no callback. CoDNA asks every few seconds at first and every half minute after
that, so the service never has to reach the instance, which may well sit behind a firewall.

### The result

```json
{
  "id": "j_7HxK2",
  "status": "done",
  "result": {
    "language": "ka",
    "duration": 3754.2,
    "engine": "gemini-3.5-transcribe",
    "speakers": ["Speaker 1", "Speaker 2"],
    "segments": [
      { "start": 0.0, "end": 4.8, "speaker": "Speaker 1", "text": "Let's start with the budget." },
      { "start": 5.1, "end": 12.6, "speaker": "Speaker 2", "text": "I sent the numbers on Friday." }
    ],
    "retained": true,
    "notice": "A copy of this recording was kept to improve speech recognition for Georgian."
  }
}
```

- `language`: the language spoken, as a BCP 47 tag (`ka`, `en`, `en-GB`). For a meeting in
  two languages, the main one.
- `duration`: the recording's length in seconds.
- `engine`: what transcribed it, as the service names it. CoDNA shows it; it does not
  interpret it.
- `speakers`: every label used in `segments`, in the order each first speaks. Empty when the
  engine does not tell speakers apart. Labels are the engine's (`Speaker 1`); the people who read
  the transcript say who they are, on the page ([Naming the speakers](#naming-the-speakers)).
- `segments`: in order of `start`. Times are seconds from the start of the recording.
  `speaker` is one of `speakers`, or empty. `text` is what was said, as plain text.
- `retained`: whether a copy of **this** recording was kept. It can differ from the policy
  read earlier, when staff changed it in between; this answer is the one the page records.
- `notice`: optional words to show with the transcript.
- `voiceprints`: optional, and not in the example: a voiceprint of each speaker, for CoDNA to
  remember a voice a person names and know it again ([Voiceprints](#voiceprints)). A service
  that leaves it out works as before.

### Let go of a job

```
DELETE /v1/jobs/{id}
```

CoDNA calls this once it has written the transcript, or has given up on the job. The
service may then drop the recording and the result, unless it is keeping them under its
policy. `204`, or `404` for a job it no longer has. A service that keeps nothing beyond its
jobs' lifetimes can answer `204` and do nothing.

### Errors

An error is a status and, where there is something to say, a body:

```json
{ "error": "This recording is longer than 6 hours." }
```

- `401`: the token is wrong. CoDNA stops and says the service refused this instance.
- `413`, `415`, and other `4xx`: the service will not take this recording. CoDNA shows
  `error` to the uploader and does not try again by itself.
- `429`, `503`, other `5xx`, and a connection that fails: try again later. CoDNA backs off,
  from ten seconds doubling to ten minutes, and gives up after twelve such answers in a row:
  about an hour. A `Retry-After` longer than its own wait is honoured, up to an hour a time, so
  a service that says "an hour" is asked again hourly for twelve hours.

A job the service lost (`404` from `GET /v1/jobs/{id}`) is submitted again, under the same
idempotency key.

## What CoDNA does with it

A recording is uploaded whole or in pieces, recorded in the browser, or held as a
[meeting](meetings.md), and kept byte for byte
as the original of a raw page. That page appears at once, saying the recording is being
transcribed. When the service answers, the transcript becomes the page's next version:

```markdown
---
title: Board meeting
original_filename: board-meeting.mp4
mime_type: video/mp4
source: upload
transcription: done
length: "1:02:34"
length_seconds: 3754
language: ka
engine: gemini-3.5-transcribe
speakers: [Speaker 1, Speaker 2]
kept_for_training: true
---

**Speaker 1** (0:00) Let's start with the budget. It is over by a tenth.

**Speaker 2** (0:05) I sent the numbers on Friday.
```

Each turn is a paragraph that opens with who spoke and when. Consecutive segments by one
speaker join, until two minutes have passed. A job that fails gives the page a version saying
why, and whoever uploaded the recording can ask for it to be transcribed again. See
[Ingestion](ingestion.md#recordings).

### Naming the speakers

An engine tells voices apart and does not know whose they are. The people who were there do:
whoever added the recording, and the people its transcript is shared with. On the page of a
finished transcript they press a speaker's label, in the transcript or under the player, and type
a name: someone in the workspace, who is offered, or anyone else. Every paragraph
of that speaker then carries the name, as the page's next version:

```markdown
---
speakers: [Nino Beridze, Speaker 2]
named_speakers:
  Nino Beridze: [Speaker 1]
---

**Nino Beridze** (0:00) Let's start with the budget. It is over by a tenth.

**Speaker 2** (0:05) I sent the numbers on Friday.
```

- The words and the times stay as the service gave them. Only the label changes, and the version
  before is in the page's history.
- `named_speakers` says which of the service's labels each given name replaced, so a reader or an
  AI tool can tell a name a person vouched for from a label nobody has looked at.
- Two labels given the same name become one speaker: that is how a person the engine split in two
  is put right.
- A person who can read the transcript can name its speakers: whoever added the recording, and
  anyone its page is shared with, in the web UI or by telling their AI tool in a conversation, which
  calls `name_speaker` ([MCP](mcp.md)). Not management, not an agent with its own account, and not
  a run nobody watches.
- When someone other than whoever added the recording names a speaker, that person finds it in
  their inbox, and the page's history says who gave which name. Naming the speaker again puts a
  name right.
- A name is up to 200 characters. A meeting's transcript can be named the same way, for a guest who
  joined under the wrong name.

The web UI calls `POST /api/documents/{id}/speakers` with `{"speaker": "Speaker 1", "name": "Nino
Beridze"}`, where `speaker` is the label the page uses now. Nothing is sent to the service.

### Voiceprints

A service may send, with a transcript, a voiceprint of each speaker: a list of numbers a speaker
model makes from their speech, close to any other voiceprint of the same person by the same model.
CoDNA makes none itself and holds no model. With them it does two things
([adr/0067](adr/0067-a-transcripts-speakers-can-be-named.md)):

- **It remembers a voice a person names.** Naming a speaker keeps that speaker's voiceprint under
  the name, for the person who named them, whoever added the recording. The web UI ticks "Remember
  this voice" and lets it be cleared; the API and `name_speaker` take `"remember": false` for the
  same, which also forgets what that person kept of that speaker of that recording.
- **It names that voice in the same person's later recordings.** When a transcript arrives, each
  speaker's voiceprint is compared with the ones its owner named. A speaker close enough to one
  person, and clearly closer than to anyone else, carries that person's name from the page's first
  version, and the frontmatter says a voice gave it:

  ```yaml
  speakers: [Nino Beridze, Speaker 2]
  recognised_speakers:
    Nino Beridze: [Speaker 1]
  ```

  The others stay as the engine labelled them. The web UI marks such a name "by voice"; naming the
  speaker the same again confirms it, which moves it to `named_speakers`, and naming them anything
  else puts it right.

In the result, beside `speakers`:

```json
"voiceprints": {
  "model": "eres2net-voxceleb-16k",
  "threshold": 0.65,
  "margin": 0.1,
  "prints": [
    { "speaker": "Speaker 1", "print": "<base64>", "seconds": 62.5 },
    { "speaker": "Speaker 2", "print": "<base64>", "seconds": 31.0 }
  ]
}
```

- `model`: a name for what made the voiceprints, up to 200 characters. CoDNA compares voiceprints
  only with others of the same `model`, so a service that changes its model changes this name.
- `threshold` and `margin`: how close two voiceprints of this model must be to be one person, and
  how much closer than to the next person, as cosines between 0 and 1. They are the service's to
  say, because they belong to the model. CoDNA names nobody by voice without a `threshold`.
- `prints`: at most one for a speaker, 64 at most. `speaker` is one of the result's `speakers`.
  `print` is the list as 32-bit floats, little-endian, in base64: 16 to 4096 numbers. `seconds` is
  how much speech it was made from. A speaker who said too little for a voiceprint worth comparing
  is left out, and their voice is not remembered.

What a person should know:

- **A remembered voice is one person's.** It is used only on recordings that person adds, and
  nobody else sees whom they named. Settings lists the names under "Remembered voices", each with a
  Forget button; `GET /api/voices` and `POST /api/voices/forget` with `{"name": "…"}` are behind
  them.
- **Voiceprints are not on the page.** They are kept with the recording, in the database. A
  recording goes, with its audio and what it kept of its speakers, when its transcript is purged
  from the trash; a voice that was named stays remembered after that, until it is forgotten. When
  a person's account is switched off, the voices they named and what their recordings kept of each
  speaker are deleted; their transcripts stay, with the names in them.
- **A wrong name is worse than none.** A voice that is not clearly someone's stays `Speaker 2`. On
  rough recordings that is often, and naming the speaker again adds a second voiceprint to compare
  with.
- **A voiceprint identifies a person.** Whether the people recorded must be told or agree is for
  whoever runs the instance to settle, as recording them is. A service decides whether it makes
  voiceprints at all.
- A meeting's speakers come named by their tracks, and are not compared.
- A recording transcribed before its service sent voiceprints has none, so naming its speakers
  remembers nothing.

## Writing a service

The least a service has to do:

1. Check the bearer token.
2. `POST /v1/jobs`: store the body, answer an id, and transcribe in the background.
3. `GET /v1/jobs/{id}`: say how it stands, with the result once there is one.
4. `GET /v1/policy`: `{"retained": false, "notice": ""}`, if it keeps nothing.

`DELETE` may do nothing, and idempotency keys may be ignored by a service that does not mind
the odd recording transcribed twice. A Whisper server that runs one job at a time and keeps
everything in a directory is a page of code.
