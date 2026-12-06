-- +goose Up
--
-- Teams meeting recordings fetched into raw for the people who organised them
-- (docs/adr/0041). An instance given a Microsoft Entra app lists the people
-- whose meetings it fetches (CODNA_TEAMS_ORGANISERS); every few minutes it
-- asks Microsoft Graph for each one's new recordings and files each as an
-- ordinary recording, owned by that person and private to them.
--
-- teams_organisers is each listed person as Microsoft knows them: their
-- Entra user ID, read once from their email, and the delta link that asks
-- Graph only for what is new since the last time.
--
-- teams_recordings is each recording Graph has listed, once: its Graph ID is
-- the key, so a delta link replayed after a Microsoft service update never
-- files a recording twice. It waits until the organiser has a CoDNA account
-- (unmatched), is filed (recording_id), or is given up on (failed) or thrown
-- away by management (discarded).
--
-- Additive: two new tables, and one more source a recording may have.

CREATE TABLE teams_organisers (
    ms_user_id     text PRIMARY KEY,
    email          text NOT NULL,
    delta_link     text,
    last_polled_at timestamptz,
    last_error     text,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX teams_organisers_email_idx ON teams_organisers (lower(email));

CREATE TABLE teams_recordings (
    graph_id     text PRIMARY KEY,
    ms_user_id   text NOT NULL REFERENCES teams_organisers (ms_user_id) ON DELETE CASCADE,
    meeting_id   text NOT NULL,
    content_url  text NOT NULL,
    subject      text,
    recorded_at  timestamptz,
    ended_at     timestamptz,
    status       text NOT NULL DEFAULT 'waiting'
        CONSTRAINT teams_recordings_status_ck
        CHECK (status IN ('waiting', 'unmatched', 'filed', 'failed', 'discarded')),
    -- Who it was given to, by matching or by management. Kept when the
    -- person is later removed, as nobody: a recording is never re-given.
    user_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    recording_id uuid REFERENCES recordings (id) ON DELETE SET NULL,
    attempts     int NOT NULL DEFAULT 0,
    last_error   text,
    next_try_at  timestamptz NOT NULL DEFAULT now(),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX teams_recordings_due_idx ON teams_recordings (next_try_at)
    WHERE status IN ('waiting', 'unmatched');

ALTER TABLE recordings DROP CONSTRAINT recordings_source_ck;
ALTER TABLE recordings ADD CONSTRAINT recordings_source_ck
    CHECK (source IN ('upload', 'browser', 'meeting', 'teams'));

-- +goose Down
ALTER TABLE recordings DROP CONSTRAINT recordings_source_ck;
ALTER TABLE recordings ADD CONSTRAINT recordings_source_ck
    CHECK (source IN ('upload', 'browser', 'meeting'));
DROP TABLE teams_recordings;
DROP TABLE teams_organisers;
