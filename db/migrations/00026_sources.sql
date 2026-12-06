-- +goose Up
--
-- Sources (docs/adr/0025): connections a script reads before it runs, rather
-- than posts to. An http source is a JSON API under its address, with its one
-- secret header; a postgres source is a database, its URL holding the
-- password, read in a read-only transaction. Both are sealed like any
-- connection's URL and header.
--
-- A run keeps what its reads answered, each cut short, so a wrong report can
-- be traced to the data it was given. Maintenance clears them after 30 days.
--
-- Additive: two kinds more, and a column the previous binary does not read.
SET LOCAL lock_timeout = '5s';

ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'claude-routine', 'http', 'postgres'));

ALTER TABLE automation_runs ADD COLUMN inputs jsonb;

-- +goose Down
ALTER TABLE automation_runs DROP COLUMN inputs;
DELETE FROM connections WHERE kind IN ('http', 'postgres');
ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'claude-routine'));
