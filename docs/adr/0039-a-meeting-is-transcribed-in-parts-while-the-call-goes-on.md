# 0039 · A meeting is transcribed in parts while the call goes on

**Status:** Accepted · 2026-11-06. Builds on [0018](0018-meetings-recorded-per-person.md) (meetings held
through a meetings service, one person to a track).

## Context

A meeting's transcript arrives once the call is over ([0018](0018-meetings-recorded-per-person.md)).
People use the transcript to set an AI tool to work on what was decided, and a meeting often settles one
topic and moves on to the next. Waiting for the end, they ended the meeting to get the first topic
transcribed and started another to carry on, breaking one conversation into two pages and two calls.

## Decision

**What has been said so far can be transcribed while the call goes on.** Someone presses **Transcribe
so far**: a workspace member in the call, or anyone who can read the meeting's page, on the page. The
meetings service cuts its recording there into a **part**, an optional addition to meetings contract
v1 (`POST /v1/meetings/{id}/parts`, and `parts` in the meeting's description). The core sends the
part's tracks to the transcription service as a job of their own, and the meeting's page gains a
version with the transcript so far, saying how far it goes (`transcription: partial`,
`transcribed_until`). An AI tool reading the page starts on it while the meeting carries on.

**Each part holds what was said after the one before, nothing twice, on the meeting's clock.** The
hosted service carries each track still recording on in a new egress before it stops the one before,
so nothing at the cut is lost, and cuts the moment both wrote off the later file. The whole recording
at the end holds every part's tracks, each saying its part.

**The transcript at the end is the parts' and the rest's together.** Only the tracks of parts not
transcribed are sent at the end, so no stretch of the meeting is transcribed, paid for or kept for
training twice. A part still being transcribed when the meeting is ready is waited for. Whenever the
meeting is transcribed from its mix instead, or its tracks do not say their part, the parts are set
aside and the meeting is transcribed whole.

## Consequences

- One meeting stays one page and one call however many times it is transcribed along the way.
- Everyone in the call is told when someone sends what was said, and up to when.
- A service that does not cut meetings answers `404` to `POST …/parts`; meetings there are transcribed
  at the end, as before.
- A part's transcript is the transcription service's view of that stretch alone: a sentence cut in
  two at the moment someone pressed is transcribed as two.

## Alternatives rejected

- **Transcribe the whole meeting again at the end.** Simpler, but every stretch sent along the way is
  sent twice: paid for twice, and kept twice where a workspace keeps recordings for training.
- **Hand over the live captions.** They run only where staff turned them on and someone wants them,
  and are written for reading in the moment, not as the record.
- **Record in segments the service can read at any time** (segmented or streamed egress). It needs no
  cut, but transcodes every track on the shared LiveKit host for the whole of every meeting, to serve
  the few moments someone asks.
