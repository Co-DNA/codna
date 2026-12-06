-- +goose Up
--
-- A step can run later (docs/adr/0031): a run asks for its automation to run
-- again at a time, handed back what it asked for ("then"), as a step of its
-- chain. A key names a waiting step: asking again replaces it.
--
-- The scheduler claims a due step (status claimed) and runs it, then marks it
-- ran, linking the run. A step due while its automation is off is dropped,
-- saying why. Each runs at most once: one claimed by a process that died
-- stays claimed rather than running twice. Finished ones are kept 30 days,
-- so the owner sees what ran and what was dropped.
--
-- Additive: a table the previous binary does not read.
SET LOCAL lock_timeout = '5s';

CREATE TABLE automation_laters (
    id            uuid PRIMARY KEY,
    automation_id uuid NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    due_at        timestamptz NOT NULL,
    key           text,
    then_value    jsonb NOT NULL DEFAULT 'null',
    step          integer NOT NULL,
    asked_by_run  uuid NOT NULL,
    status        text NOT NULL DEFAULT 'waiting',
    run_id        uuid,
    note          text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz,
    CONSTRAINT automation_laters_status_ck
        CHECK (status IN ('waiting', 'claimed', 'ran', 'dropped', 'cancelled', 'replaced'))
);
CREATE INDEX automation_laters_due_idx ON automation_laters (due_at) WHERE status = 'waiting';
CREATE INDEX automation_laters_automation_idx ON automation_laters (automation_id, due_at);
CREATE UNIQUE INDEX automation_laters_key_idx ON automation_laters (automation_id, key)
    WHERE status = 'waiting' AND key IS NOT NULL;

-- +goose Down
DROP TABLE automation_laters;
