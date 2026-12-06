-- +goose Up
--
-- An automation keeps what it needs between runs (docs/adr/0029): a JSON
-- object of at most 64 KB, given frozen to each run and changed only by its
-- actions, key by key, in the run's transaction. A run's record keeps the
-- state it was given, cleared at 30 days as its inputs are, so a run can be
-- replayed from it.
--
-- Additive: columns the previous binary does not read.
SET LOCAL lock_timeout = '5s';

ALTER TABLE automations ADD COLUMN state jsonb NOT NULL DEFAULT '{}';
ALTER TABLE automations ADD CONSTRAINT automations_state_ck CHECK (jsonb_typeof(state) = 'object');
ALTER TABLE automation_runs ADD COLUMN state jsonb;

-- +goose Down
ALTER TABLE automation_runs DROP COLUMN state;
ALTER TABLE automations DROP CONSTRAINT automations_state_ck;
ALTER TABLE automations DROP COLUMN state;
