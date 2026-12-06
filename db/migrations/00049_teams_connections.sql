-- +goose Up
--
-- A Teams connection (docs/adr/0045): a channel reached through the workflow
-- its owner makes in Teams, posted an Adaptive Card. It keeps the workflow's
-- URL, sealed as every connection's is. Additive: a kind more, which the
-- previous binary never makes.
ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'teams', 'claude-routine', 'http', 'postgres', 'incoming', 'jira'));

-- +goose Down
DELETE FROM connections WHERE kind = 'teams';
ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'claude-routine', 'http', 'postgres', 'incoming', 'jira'));
