-- +goose Up
--
-- A connection may start a Claude routine (docs/adr/0023): a post to its fire
-- endpoint starts a run, and the endpoint answers with a link to the session it
-- started. A delivery keeps that link, so whoever reads the run can open what
-- the post set going.
--
-- Additive: one kind more, and a column the previous binary does not read.
SET LOCAL lock_timeout = '5s';

ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'claude-routine'));

ALTER TABLE automation_deliveries ADD COLUMN link text;

-- +goose Down
ALTER TABLE automation_deliveries DROP COLUMN link;
DELETE FROM connections WHERE kind = 'claude-routine';
ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck CHECK (kind IN ('webhook', 'slack'));
