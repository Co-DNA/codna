-- +goose Up
--
-- A link whose target moved still reaches it through target_id; only its text
-- is out of date. "Leave it as written" is a fair answer to that, and one the
-- inbox has always offered in words -- but there was nowhere to record it, so
-- the question was asked again on every visit. kept_at is that record: set
-- when a person keeps a stale link, and cleared whenever the link's state
-- changes, at which point the question is a new one.
--
-- Nullable with no default, so adding it changes only the catalog and
-- rewrites no rows. The lock it takes is brief, but it queues behind any long
-- transaction on the table; better to fail and be retried than to stall
-- every save behind it.
SET LOCAL lock_timeout = '5s';
ALTER TABLE document_links ADD COLUMN kept_at timestamptz;

-- +goose Down
ALTER TABLE document_links DROP COLUMN kept_at;
