-- +goose Up

-- A meeting transcribed in parts while the call goes on (docs/meetings.md):
-- someone asks for what has been said so far, the meetings service cuts its
-- recording there, and each part it hands over is transcribed on its own,
-- onto the meeting's page. At the end only what no part holds is
-- transcribed, and the parts' transcripts with it make the whole.
--
-- A part is cutting (asked for, not yet handed over), queued (handed over,
-- not yet sent to the transcription service), transcribing, done (its
-- transcript in `result`), failed (its tracks go into the transcript at the
-- end instead), or skipped (the meeting ended before it was sent, or was
-- transcribed whole after all).
CREATE TABLE meeting_parts (
    recording_id uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
    n            int NOT NULL,
    status       text NOT NULL CHECK (status IN ('cutting', 'queued', 'transcribing', 'done', 'failed', 'skipped')),
    -- Who asked for it, and where it ends on the meeting's clock, in seconds.
    asked_by     text NOT NULL DEFAULT '',
    until_s      double precision NOT NULL DEFAULT 0,
    -- The transcription service's job, under an idempotency key of our own.
    attempt      uuid NOT NULL,
    job_id       text,
    submitted_at timestamptz,
    -- The transcript as the service gave it: segments on the meeting's clock.
    result       jsonb,
    error        text NOT NULL DEFAULT '',
    failures     int NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (recording_id, n)
);

-- +goose Down

DROP TABLE meeting_parts;
