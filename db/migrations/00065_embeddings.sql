-- +goose Up
--
-- Search by meaning (docs/adr/0064). Each page is cut into passages and each
-- passage embedded; the vectors live in the search engine, which is derived.
-- document_embeddings is what Postgres keeps of it: which text of a page was
-- embedded last (content_hash) and under which title, since each passage is
-- embedded with its page's title, by which model, into how many passages, so
-- a worker knows which pages wait. A page that could not be embedded keeps why
-- (error) and is tried again later.
--
-- embedding_uses is what embedding cost, a row a day for the pages and one
-- for the queries: it counts against the instance's model budget with asks
-- and chat messages.
--
-- Additive: two new tables. The previous binary knows neither.
SET LOCAL lock_timeout = '5s';

CREATE TABLE document_embeddings (
    document_id  uuid PRIMARY KEY REFERENCES documents (id) ON DELETE CASCADE,
    content_hash bytea       NOT NULL,
    title        text        NOT NULL DEFAULT '',
    model        text        NOT NULL,
    passages     integer     NOT NULL DEFAULT 0,
    error        text,
    embedded_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE embedding_uses (
    day         date    NOT NULL,
    purpose     text    NOT NULL,
    model       text    NOT NULL,
    calls       integer NOT NULL DEFAULT 0,
    tokens      bigint  NOT NULL DEFAULT 0,
    cost_micros bigint  NOT NULL DEFAULT 0,
    PRIMARY KEY (day, purpose, model),
    CONSTRAINT embedding_uses_purpose_ck CHECK (purpose IN ('pages', 'queries'))
);

-- +goose Down
DROP TABLE embedding_uses;
DROP TABLE document_embeddings;
