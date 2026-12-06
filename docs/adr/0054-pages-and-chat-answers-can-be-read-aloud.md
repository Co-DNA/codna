# 0054 · Pages and chat answers can be read aloud, by the voice the workspace's speech service offers

**Status:** Accepted · 2026-11-27, the day it was proposed, and built the same day in the core
([speech.md](../speech.md)). The voice itself is the transcription service's, on the other side of
the contract. It follows [0017](0017-recordings-become-raw-transcripts.md) (recordings become raw
transcripts through a service CoDNA calls) and keeps [0010](0010-mcp-first-no-llm-inside.md): the
core calls no model to speak.

## Context

People ask to listen to pages as well as read them:

- **A long page on the move.** A runbook, the minutes of a board meeting, a decision record. Someone
  walking or driving would listen to it, and today they cannot without copying it into another app.
- **Georgian.** Phones and browsers read Georgian aloud badly or not at all. The voices that do it
  well are cloud engines behind a key, like the ones the transcription service already uses for
  Georgian speech-to-text.
- **A chat answer** ([0050](0050-a-person-can-talk-to-codna-in-a-chat.md)) is read once, often while
  doing something else. Hearing it means not looking away from that.

The browser's own speech (`speechSynthesis`) costs nothing and needs no service. Its voices depend
on the device, few speak Georgian, and none can be chosen for a workspace.

CoDNA already sends recordings to a transcription service, one per instance, on a token that says
which instance is calling. That service picks the engine, holds its keys and says what it keeps.
Turning text into speech is the same work the other way round.

## Decision

### The voice is the transcription service's

- **The same service, the same token.** `CODNA_TRANSCRIBE_URL` and `CODNA_TRANSCRIBE_TOKEN`. No new
  setting.
- **Its policy says whether it speaks** (`speech`), with what (`speech_engine`, `speech_voice`), and
  how much one request may carry (`speech_max_characters`, 3,000 when absent). A service that does not
  speak leaves them out, and nothing changes.
- **`POST /v1/speech`** takes plain text and an optional language, and answers the whole MP3 at once.
  The contract is [speech.md](../speech.md).
- **The core knows no voices.** Which engine, which voice, what it costs: all the service's. A
  workspace chooses its voice where its service is run.

### What is read

- **A page:** its title, then the version on screen. CoDNA turns the markdown into words, as the
  search index does: no code, a diagram as the word "Diagram", a table read row by row as its cells,
  a link as its words, an address written out as its site, a pause after each heading and item.
- **A chat answer:** its words, read the same way, for the person whose chat it is.
- **Nothing else**, for now: not comments, not a page's history, not search results.

### How it is read

- **In pieces.** The words are split at paragraphs, then sentences, into pieces of at most 1,200
  characters and never above the service's limit. The first piece is short, so the voice starts within
  seconds. The player asks for each piece while the one before plays.
- **Georgian is said to be Georgian.** A text whose letters near the start are mostly Georgian goes
  with `"language": "ka"`, as the web already decides a page's language. Anything else goes without
  one, and the service works it out.
- **A page that changes while it plays starts again.** Each piece is asked for with the version it
  belongs to, and a piece of an older version is refused.
- **One player for the whole app.** It plays one thing at a time, at the speed the person chose last.

### What is kept

- **Each piece's audio**, keyed by its words, its language and the policy's engine and voice. A page
  is read out once per version and voice, however many people listen to it. A new voice never mixes
  with an old one.
- **For 30 days after it was last played.** Maintenance then deletes it, as it deletes other things
  CoDNA promised to let go of.
- **The service keeps nothing** beyond answering.

### Who may

- **Whoever can read the page**, and the person whose chat answer it is. People only: management
  never reaches content, and agent accounts do not listen.
- **Nothing is sent until someone presses Listen.**

## Consequences

- **A Listen button on every page and a speaker on every chat answer**, where the service speaks. A
  workspace whose service does not speak sees neither.
- **The words of a page reach the transcription service when someone listens,** as a recording does
  when someone uploads it. The service already holds a workspace's recordings under its policy; a
  page read aloud is shorter-lived than that.
- **Listening costs the service money,** per character, at the engine's price. The cache means a page
  is paid for once per version and voice, not once per listener. CoDNA does not count or cap it; the
  service does.
- **One table more, and one storage area,** both cleaned by maintenance.
- **A page edited often is read out again after each edit** that someone listens to. Pieces whose
  words did not change are kept and not asked for again, since the key is the words.

## Alternatives rejected

- **The browser's own speech.** Free, but its voices depend on the device, most do not speak Georgian,
  and a workspace cannot choose one. It stays possible for a device to read a page through its own
  accessibility tools, which CoDNA does not get in the way of.
- **A separate speech service and setting.** The transcription service already has the token, the
  engines' keys and a policy endpoint. A second service would double what someone running CoDNA sets
  up, for no gain.
- **Calling a speech engine from the core.** The core would hold engine keys and know their prices,
  which 0010 and 0017 keep out of it.
- **Streaming the audio as it is made.** Faster to the first word, but a harder contract for every
  service, and MP3 pieces of a minute or so start within seconds anyway.
- **Making the whole page's audio at once.** A long page would wait a minute before the first word,
  and a page edited halfway would be made again in full.
- **Keeping audio forever.** Pages change; a version nobody listens to any more is dead weight.

## Building it

Built on 2026-11-27 in the core:

1. **The client:** the policy's four fields and `Speak` in `internal/transcribe`, and the test
   service answering `/v1/speech`.
2. **Reading:** `internal/speech` turns a page or an answer into words, splits it into pieces, keys and
   keeps each piece's audio (`speech_audio`, the `speech` storage area), and asks the service once for
   a piece several people want at the same moment. Maintenance deletes audio unplayed for 30 days.
3. **The API:** `GET /api/documents/{id}/speech` (`{version, pieces, characters, language}`) and
   `GET /api/documents/{id}/speech/{n}?version=V` (the audio, with ranges, kept by the browser for a
   day), and the same two under `/api/chat/messages/{id}`. `/api/instance` lists the capability
   `speech` and says `speech: true` while the service speaks.
4. **The web:** one player for the app, with a bar along the bottom: what is playing, play and pause,
   the piece it is on, previous and next, speed, close. **Listen** in a page's bar, and **Read aloud**
   on each chat answer.

What building it settled:

- **Speech switched off answers 404 with its words** (`speech_off`), on both routes, rather than 409:
  a 409 on the audio route already means the page changed.
- **The service refusing is said in its words:** busy or not ready is a 503 *The voice is busy or not
  ready; try again in a minute.*, an engine that refused is a 502 with the service's words, and a
  `409` from the service drops the cached policy so Listen goes.
- **The language is decided by the core,** not sent by the browser, since it is part of what the audio
  is kept under.
