-- +goose Up
--
-- Which AI tool read or edited a page (docs/adr/0033).
--
-- mcp_clients names each OAuth client a person connected an AI tool
-- through, by what the tool said it was in its MCP initialize (clientInfo),
-- keyed by the access token's azp. A revision's via says how it was made
-- (web, api, mcp:<tool>, suggestion, automation, import, cli), and an edit
-- suggestion's via which tool suggested it. document_reads counts the pages
-- a person's AI tools opened, per person, tool, page and day, never what
-- they were asked; it is kept 90 days, as agent_reads is.
--
-- Additive: a table and columns the previous binary does not read.
SET LOCAL lock_timeout = '5s';

CREATE TABLE mcp_clients (
    client_id  text        PRIMARY KEY,
    name       text        NOT NULL,
    version    text        NOT NULL DEFAULT '',
    first_seen timestamptz NOT NULL,
    last_seen  timestamptz NOT NULL
);

ALTER TABLE document_revisions ADD COLUMN via text;
ALTER TABLE edit_suggestions ADD COLUMN via text;

CREATE TABLE document_reads (
    document_id uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    via         text        NOT NULL,
    day         date        NOT NULL,
    count       bigint      NOT NULL DEFAULT 0,
    last_at     timestamptz NOT NULL,
    PRIMARY KEY (document_id, user_id, via, day)
);
CREATE INDEX document_reads_user_idx ON document_reads (user_id, last_at DESC);
CREATE INDEX document_reads_day_idx ON document_reads (day);

-- +goose Down
DROP TABLE document_reads;
ALTER TABLE edit_suggestions DROP COLUMN via;
ALTER TABLE document_revisions DROP COLUMN via;
DROP TABLE mcp_clients;
