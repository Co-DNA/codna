-- +goose Up
--
-- Meetings: online calls held through a meetings service (docs/meetings.md,
-- docs/adr/0018), recorded into raw. A meeting is a recording whose source is
-- 'meeting'. Its page is filed when it starts; while the call is on, the worker
-- follows it at the service (status 'meeting'); once the service has put the
-- recording together, the worker keeps the mix as the page's original and each
-- person's track beside it, lets go of it at the service, and the recording goes
-- on to be transcribed like any other, its tracks sent together so the
-- transcript names real people.
--
-- Additive: the previous binary never claims a recording in status 'meeting',
-- and never reads the two new tables.
SET LOCAL lock_timeout = '5s';

ALTER TABLE recordings DROP CONSTRAINT recordings_status_ck;
ALTER TABLE recordings ADD CONSTRAINT recordings_status_ck CHECK (status IN
    ('uploading','queued','transcribing','done','failed','untranscribed','meeting'));
ALTER TABLE recordings DROP CONSTRAINT recordings_source_ck;
ALTER TABLE recordings ADD CONSTRAINT recordings_source_ck CHECK (source IN ('upload','browser','meeting'));

DROP INDEX recordings_due_idx;
CREATE INDEX recordings_due_idx ON recordings (check_at) WHERE status IN ('queued','transcribing','meeting');

-- A meeting as the service last described it.
CREATE TABLE meetings (
    recording_id  uuid PRIMARY KEY REFERENCES recordings (id) ON DELETE CASCADE,
    -- The service's id for it, opaque to CoDNA.
    service_id    text NOT NULL,
    -- The link anyone can open to join as a guest, for as long as the meeting lasts.
    guest_url     text NOT NULL DEFAULT '',
    -- waiting, live, ended, ready or failed, as the service said.
    status        text NOT NULL DEFAULT 'waiting',
    started_at    timestamptz,
    ended_at      timestamptz,
    -- Who has been in the call, as the service lists them: names, and whether a guest.
    participants  jsonb NOT NULL DEFAULT '[]',
    -- When the service last answered, so one that stops answering is given up on.
    seen_at       timestamptz NOT NULL DEFAULT now(),
    -- When CoDNA let go of it at the service, which then deletes the recording.
    released_at   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- One person's audio in a meeting, for each stretch they were in it, kept until
-- the transcript arrives. The mix is the page's original; these are what the
-- transcription service is sent, so that it knows who said what.
CREATE TABLE recording_tracks (
    recording_id    uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
    n               integer NOT NULL,
    speaker         text NOT NULL,
    -- Seconds from the start of the mix.
    offset_seconds  double precision NOT NULL DEFAULT 0,
    filename        text NOT NULL,
    mime_type       text NOT NULL,
    byte_size       bigint NOT NULL,
    storage_key     text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (recording_id, n)
);

-- +goose Down
DROP TABLE recording_tracks;
DROP TABLE meetings;
DROP INDEX recordings_due_idx;
CREATE INDEX recordings_due_idx ON recordings (check_at) WHERE status IN ('queued','transcribing');
ALTER TABLE recordings DROP CONSTRAINT recordings_source_ck;
ALTER TABLE recordings ADD CONSTRAINT recordings_source_ck CHECK (source IN ('upload','browser'));
ALTER TABLE recordings DROP CONSTRAINT recordings_status_ck;
ALTER TABLE recordings ADD CONSTRAINT recordings_status_ck CHECK (status IN
    ('uploading','queued','transcribing','done','failed','untranscribed'));
