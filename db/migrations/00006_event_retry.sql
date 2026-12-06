-- +goose Up
--
-- A failed event used to come straight back: its attempts were spent within
-- seconds, so a Typesense restart longer than that dead-lettered every event
-- in the window, a revoked share among them, until someone retried each by
-- hand. retry_at holds an event back until its next attempt is due, and the
-- wait grows with each failure.
--
-- handled_by names the consumers that already succeeded on an event. A retry
-- runs only the rest, so a failing indexer no longer repeats the notifier's
-- notifications or an automation's actions.
--
-- Both are additive: the previous binary names its columns explicitly and
-- neither reads nor writes these, so it keeps working while an upgrade
-- replaces it.
SET LOCAL lock_timeout = '5s';
ALTER TABLE events
    ADD COLUMN retry_at   timestamptz,
    ADD COLUMN handled_by text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE events DROP COLUMN handled_by, DROP COLUMN retry_at;
