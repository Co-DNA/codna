-- +goose Up
--
-- A Jira connection (docs/adr/0047): a source that pages its own search, and
-- takes transitions and comments when its owner allows writes. It keeps its
-- site as its URL and its email and API token as the Authorization header,
-- sealed as every connection's are. Additive: a kind more, which the previous
-- binary never makes.
ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'claude-routine', 'http', 'postgres', 'incoming', 'jira'));
-- Scripts call a Jira connection too, once its owner allows POST; it carries
-- no plain headers.
ALTER TABLE connections DROP CONSTRAINT connections_methods_ck;
ALTER TABLE connections ADD CONSTRAINT connections_methods_ck CHECK (
    methods <@ ARRAY['POST', 'PUT', 'PATCH', 'DELETE']::text[]
    AND (cardinality(methods) = 0 OR kind IN ('http', 'jira'))
    AND (plain_headers = '{}'::jsonb OR kind = 'http')
);

-- +goose Down
DELETE FROM connections WHERE kind = 'jira';
ALTER TABLE connections DROP CONSTRAINT connections_methods_ck;
ALTER TABLE connections ADD CONSTRAINT connections_methods_ck CHECK (
    methods <@ ARRAY['POST', 'PUT', 'PATCH', 'DELETE']::text[]
    AND (cardinality(methods) = 0 OR kind = 'http')
    AND (plain_headers = '{}'::jsonb OR kind = 'http')
);
ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'claude-routine', 'http', 'postgres', 'incoming'));
