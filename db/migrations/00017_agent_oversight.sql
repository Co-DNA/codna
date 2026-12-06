-- +goose Up
--
-- What the people responsible for an agent see of it (docs/adr/0021): which
-- pages it read, and who looked through its eyes. Counts by day and by hour,
-- so neither grows with every call. What it was asked is not kept: that is
-- the agent's builder's, not CoDNA's.
--
-- Additive: the previous binary never writes or reads them.
CREATE TABLE agent_reads (
    agent_id    uuid        NOT NULL REFERENCES agents (user_id) ON DELETE CASCADE,
    document_id uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    day         date        NOT NULL,
    count       bigint      NOT NULL DEFAULT 0,
    last_at     timestamptz NOT NULL,
    PRIMARY KEY (agent_id, document_id, day)
);
CREATE INDEX agent_reads_recent_idx ON agent_reads (agent_id, last_at DESC);

-- A responsible person viewing as the agent, one row per person per hour.
CREATE TABLE agent_views (
    agent_id  uuid        NOT NULL REFERENCES agents (user_id) ON DELETE CASCADE,
    viewer_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    hour      timestamptz NOT NULL,
    requests  bigint      NOT NULL DEFAULT 0,
    last_at   timestamptz NOT NULL,
    PRIMARY KEY (agent_id, viewer_id, hour)
);
CREATE INDEX agent_views_recent_idx ON agent_views (agent_id, last_at DESC);

-- +goose Down
DROP TABLE agent_views;
DROP TABLE agent_reads;
