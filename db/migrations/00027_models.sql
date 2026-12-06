-- +goose Up
--
-- A script may ask a model (docs/adr/0026): the provider keys an instance's
-- management adds, sealed like connections' secrets; the model each
-- automation names; and every ask, queued by its run and carried out after it
-- commits, with what it cost at list price. The models allowed, the default,
-- the monthly budget and price corrections are kept in settings as model.*.
--
-- Additive: two new tables and a column the previous binary does not read.
SET LOCAL lock_timeout = '5s';

CREATE TABLE model_keys (
    provider   text        PRIMARY KEY,
    key_sealed bytea       NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT model_keys_provider_ck CHECK (provider IN ('anthropic', 'gemini', 'openai'))
);

ALTER TABLE automations ADD COLUMN model text;

CREATE TABLE model_asks (
    id              uuid        PRIMARY KEY,
    automation_id   uuid        REFERENCES automations (id) ON DELETE SET NULL,
    automation_name text        NOT NULL DEFAULT '',
    run_id          uuid,
    action_index    integer     NOT NULL DEFAULT 0,
    owner_id        uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    model           text        NOT NULL,
    prompt          text        NOT NULL,
    documents       uuid[]      NOT NULL DEFAULT '{}',
    into_address    text        NOT NULL,
    title           text        NOT NULL DEFAULT '',
    preview         boolean     NOT NULL DEFAULT false,
    status          text        NOT NULL DEFAULT 'queued',
    attempts        integer     NOT NULL DEFAULT 0,
    tokens_in       bigint      NOT NULL DEFAULT 0,
    tokens_out      bigint      NOT NULL DEFAULT 0,
    -- What it cost at the model's list price, in millionths of a dollar.
    cost_micros     bigint      NOT NULL DEFAULT 0,
    error           text,
    document_id     uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    finished_at     timestamptz,
    CONSTRAINT model_asks_status_ck CHECK (status IN ('queued', 'done', 'failed'))
);
CREATE INDEX model_asks_created_idx ON model_asks (created_at);
CREATE INDEX model_asks_run_idx ON model_asks (run_id);

-- +goose Down
DROP TABLE model_asks;
ALTER TABLE automations DROP COLUMN model;
DROP TABLE model_keys;
