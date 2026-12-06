-- +goose Up
--
-- Recordings: audio and video that become raw transcripts (docs/ingestion.md#recordings,
-- docs/adr/0017). A recording arrives whole, or in pieces -- a file uploaded a few
-- megabytes at a time, a meeting recorded in the browser a few seconds at a time --
-- and is kept as the original of a raw page. A worker puts the pieces together, files
-- the page, and hands the recording to the transcription service
-- (docs/transcription.md), whose transcript becomes the page's next version.
--
-- The worker claims a recording under a row lock and a lease, as imports are claimed,
-- but holds it only for one step at a time: putting it together, sending it, asking how
-- it stands. A transcription takes as long as the meeting did, and waiting on one must
-- not keep a worker from the others.
--
-- Additive: two new tables the previous binary never reads.
SET LOCAL lock_timeout = '5s';

CREATE TABLE recordings (
    id              uuid PRIMARY KEY,
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    title           text NOT NULL,
    filename        text NOT NULL,
    -- Sniffed from the first piece; empty until it arrives.
    mime_type       text NOT NULL DEFAULT '',
    -- upload: a file someone had; browser: recorded in CoDNA.
    source          text NOT NULL,
    status          text NOT NULL DEFAULT 'uploading',
    -- What has arrived: pieces in order from 0, and their bytes.
    pieces          integer NOT NULL DEFAULT 0,
    byte_size       bigint NOT NULL DEFAULT 0,
    -- What a file upload said it would come to; null for a live recording.
    expected_bytes  bigint,
    -- The kept original, once the pieces are put together, and the page.
    ingestion_id    uuid REFERENCES ingestions (id) ON DELETE SET NULL,
    document_id     uuid REFERENCES documents (id) ON DELETE SET NULL,
    -- The current attempt at transcribing it: the idempotency key sent with it,
    -- and the service's id for the job.
    attempt         uuid,
    job_id          text,
    progress        real,
    error           text,
    -- Failures in a row that may pass (the service down, a timeout), for backing off.
    failures        integer NOT NULL DEFAULT 0,
    worker_id       text,
    lease_until     timestamptz,
    -- When the worker should look at it next.
    check_at        timestamptz NOT NULL DEFAULT now(),
    created_at      timestamptz NOT NULL DEFAULT now(),
    received_at     timestamptz,
    finished_at     timestamptz,
    submitted_at    timestamptz,
    transcribed_at  timestamptz,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT recordings_status_ck CHECK (status IN
        ('uploading','queued','transcribing','done','failed','untranscribed')),
    CONSTRAINT recordings_source_ck CHECK (source IN ('upload','browser'))
);
CREATE INDEX recordings_user_idx ON recordings (user_id, created_at DESC);
CREATE INDEX recordings_document_idx ON recordings (document_id);
CREATE INDEX recordings_ingestion_idx ON recordings (ingestion_id);
CREATE INDEX recordings_due_idx ON recordings (check_at) WHERE status IN ('queued','transcribing');
CREATE INDEX recordings_uploading_idx ON recordings (updated_at) WHERE status = 'uploading';

-- The pieces of a recording still arriving, each kept as its own object until the
-- worker puts them together into the original and deletes them.
CREATE TABLE recording_pieces (
    recording_id  uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
    n             integer NOT NULL,
    storage_key   text NOT NULL,
    byte_size     bigint NOT NULL,
    sha256        bytea NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (recording_id, n)
);

-- +goose Down
DROP TABLE recording_pieces;
DROP TABLE recordings;
