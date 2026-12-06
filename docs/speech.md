# Speech

CoDNA can read a page or a chat answer aloud. It does not make the voice itself. It sends
the words to the **transcription service** at `CODNA_TRANSCRIBE_URL`, on the same token
([Transcription](transcription.md)), and plays the audio the service answers.
Text-to-speech is conversion, transcription the other way round: the core calls no
language model and knows nothing about voices, engines or what they cost
([adr/0010](adr/0010-mcp-first-no-llm-inside.md), [adr/0054](adr/0054-pages-and-chat-answers-can-be-read-aloud.md)).

This page is the contract between the two. A service may offer transcription and not
speech; CoDNA then shows no Listen button. The hosted service at codna.me is one
implementation of it: staff choose a voice for each instance there, Gemini or ElevenLabs.

## Settings

None of its own. Speech uses `CODNA_TRANSCRIBE_URL` and `CODNA_TRANSCRIBE_TOKEN`. Unset,
nothing is read aloud.

## Version 1

The rules of [transcription v1](transcription.md#version-1) hold: every path starts with
`/v1`, every request carries `Authorization: Bearer <token>`, and either side may add
optional fields.

### Read the policy

`GET /v1/policy` ([transcription](transcription.md#read-the-policy)) has four optional fields
for speech:

```json
{
  "retained": false,
  "notice": "",
  "speech": true,
  "speech_engine": "gemini-3.8-flash-tts",
  "speech_voice": "Kore",
  "speech_max_characters": 3000
}
```

- `speech`: true when the service reads text aloud for this instance now. Absent or false,
  CoDNA offers nothing to listen to.
- `speech_engine` and `speech_voice`: what speaks, as names. CoDNA keeps the audio it was
  sent and keys it by these, so a new voice is never mixed with an old one. Either may be
  empty.
- `speech_max_characters`: the longest text one request may carry, in characters (Unicode
  code points). Absent, 3000.

CoDNA caches the policy for a minute, as for transcription.

### Speak

```
POST /v1/speech
Content-Type: application/json

{"text": "The board met on Tuesday. Three decisions were made.", "language": "en"}
```

- `text`: what to say, as plain text, 1 to `speech_max_characters` characters. CoDNA turns a
  page into words first: no markdown, no code, no tables drawn in pipes.
- `language`: optional BCP-47 hint, such as `ka` or `en`. Absent, the service works it out.

The answer is the whole audio at once:

```
200 OK
Content-Type: audio/mpeg
Content-Length: 48213
X-Speech-Engine: gemini-3.8-flash-tts
X-Speech-Voice: Kore
```

- The body is MP3. `X-Speech-Engine` and `X-Speech-Voice` are optional and name what spoke.
- It is synchronous: a few seconds for a few sentences. CoDNA sends a long page as several
  requests, one at a time, and plays the first answer while it asks for the next.
- The service keeps neither the text nor the audio beyond answering.

### Errors

As for transcription, an error is JSON with words for the person listening:

```json
{"error": "Read aloud is off for this workspace."}
```

- `400`: the text is empty or longer than `speech_max_characters`.
- `401`: the token is wrong.
- `409`: speech is off for this instance. CoDNA reads the policy again and hides Listen.
- `429` and `503`: busy, or not ready (no key yet, the engine not answering). `Retry-After`
  may say when to try again. CoDNA tells the listener and stops.
- `502`: the engine refused (its key was refused, the text was rejected). Trying again does
  not help.

## What CoDNA does with it

- **A page:** Listen, in the page's bar, reads the title and then the version on screen.
  CoDNA takes the page's words much as the search index has them: a code block is left out,
  a diagram is the word "Diagram", a table is read row by row as its cells, a link as its
  words and an address written out as its site. Each heading and list item ends with a pause.
- **A chat answer:** its speaker button reads that answer the same way, for the person whose
  chat it is.
- **Pieces:** the words are split at paragraphs, then at sentences, into pieces of at most
  1,200 characters, and never more than `speech_max_characters`. The first piece is short, so
  the voice starts soon after Listen is pressed. The player asks for one piece at a time and
  asks for the next while one plays.
- **Language:** a text whose letters near the start are mostly Georgian is sent with
  `"language": "ka"`; anything else is sent without a language.
- **Kept audio:** each piece's audio is saved, keyed by its words, the language and the
  policy's engine and voice, so a page is read out once per version and voice, however many
  people listen. Audio nobody played for 30 days is deleted.
- **When the service says no:** the listener reads why, in words. A `409` hides Listen until
  the service says speech is on again.
- Nothing is sent until someone presses Listen.

## For the web pages

| | |
|---|---|
| `GET /api/documents/{id}/speech` | How the page reads aloud now: `{"version", "pieces", "characters", "language"}`, to whoever can read it |
| `GET /api/documents/{id}/speech/{n}?version=V` | Piece `n`, from 0, as audio, with ranges; `409` when `V` is no longer the page's version, so the player starts again |
| `GET /api/chat/messages/{id}/speech` | The same for one of the person's chat answers, without a version |
| `GET /api/chat/messages/{id}/speech/{n}` | Piece `n` of the answer |

`/api/instance` lists the capability `speech` and says `"speech": true` while the service reads
aloud. When it does not, these answer `404` with the code `speech_off` and the words *Read aloud
is off for this workspace.* The voice being busy or not ready is a `503` (with `Retry-After` when
the service gave one), and a refusal is a `502` with the service's words. A piece of an answer,
or of a page asked for with its version, is kept by the browser for a day; without a version it
is whatever the page says now, and asked for again each time.

## Writing a service

`POST /v1/speech` returning MP3, and `"speech": true` in `/v1/policy`. Anything that turns
text into speech fits: a cloud voice behind a few lines of code, or a model on your own GPU.
