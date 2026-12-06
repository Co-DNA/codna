-- +goose Up
--
-- Where an instance's automations may post, and what they posted
-- (docs/adr/0023).
--
-- A connection is made, changed and removed by management alone. Scripts
-- name it; they never see its URL, which for a Slack webhook is itself the
-- secret, nor its header. Both are sealed with CODNA_SECRETS_KEY. host is
-- the one part shown, so a person can see where a post goes.
--
-- A delivery is one post a run made: written in the run's transaction with
-- the event that carries it out, so a run that rolls back posts nothing, and
-- carried out after it commits, by the outbox. Its payload is what was sent,
-- for whoever reads the run. A delivery is not tied to its run's row, which
-- is recorded after the run's actions commit; run_id and action_index find
-- it from there.
--
-- Additive: two new tables. The previous binary knows neither.
SET LOCAL lock_timeout = '5s';

CREATE TABLE connections (
    id            uuid PRIMARY KEY,
    name          text NOT NULL UNIQUE,
    kind          text NOT NULL,
    url_sealed    bytea NOT NULL,
    host          text NOT NULL,
    header_name   text,
    header_sealed bytea,
    description   text NOT NULL DEFAULT '',
    example       text NOT NULL DEFAULT '',
    enabled       boolean NOT NULL DEFAULT true,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT connections_kind_ck CHECK (kind IN ('webhook', 'slack')),
    CONSTRAINT connections_name_ck CHECK (name ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
    CONSTRAINT connections_header_ck CHECK ((header_name IS NULL) = (header_sealed IS NULL))
);

CREATE TABLE automation_deliveries (
    id            uuid PRIMARY KEY,
    automation_id uuid NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    run_id        uuid NOT NULL,
    action_index  integer NOT NULL,
    connection_id uuid REFERENCES connections (id) ON DELETE SET NULL,
    connection    text NOT NULL,
    payload       jsonb NOT NULL,
    status        text NOT NULL DEFAULT 'queued',
    attempts      integer NOT NULL DEFAULT 0,
    last_error    text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz,
    CONSTRAINT automation_deliveries_status_ck CHECK (status IN ('queued', 'delivered', 'failed')),
    UNIQUE (run_id, action_index)
);
CREATE INDEX automation_deliveries_automation_idx ON automation_deliveries (automation_id, created_at DESC);

-- +goose Down
DROP TABLE automation_deliveries;
DROP TABLE connections;
