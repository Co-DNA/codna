# 0040 · A meeting can be planned for a time, and its link handed out ahead

**Status:** Accepted · 2026-11-09. Builds on [0018](0018-meetings-recorded-per-person.md) (meetings held
through a meetings service).

## Context

A meeting started at once ([0018](0018-meetings-recorded-per-person.md)): **New → Start a meeting**
opened the call there and then. Its guest link worked only while it was on, and a meeting nobody
joined ended after a quarter of an hour. Someone with a meeting tomorrow could not send its link today:
by tomorrow the link was dead.

## Decision

**A meeting can be planned for a time.** **New → Schedule a meeting** asks for a name, a day and a time
in the person's own time zone. The meeting's page is filed at once, saying when (in that zone), with
the guest link to send now and people to invite. The meetings service is told the time with
`starts_at`, an optional addition to meetings contract v1, and the meeting is `scheduled` until its
call opens.

**Its call opens shortly before its time, not earlier.** The hosted service opens the room ten minutes
before (`opens_at`). Until then the guest link shows the meeting's name and time and lets nobody in;
joining answers `425`. Nobody records anything by accident the day before, and a page left open lets
its reader in by itself once the room opens. The core asks after a planned meeting when it opens, not
every half minute.

**It waits for its people, and an early visit does not end it.** A planned meeting nobody has joined
waits until an hour after its time, where one started at once waits a quarter of an hour. Someone who
comes early, checks their camera and leaves does not end it: everyone leaving ends a planned meeting
only once its time has come.

**Invitations are sent at once, and the banner waits for the call.** People invited get the inbox item
when invited, saying when. The banner with Join appears in their pages once the call opens.

**Whoever planned it can call it off** before it opens. Its link stops working, the invitations close,
and the page stays, saying it was called off.

## Consequences

- One link, sent the day before, is the one used on the day.
- The page of a planned meeting sits in `raw` from the day it was planned, before anything was said.
- A meeting is planned at most 90 days ahead, and not for a time that has passed.
- A service that does not plan meetings ignores `starts_at` and opens the meeting at once; its guest
  link then lasts only as long as that meeting waits.
- Repeating meetings and calendar invitations are not part of this.
