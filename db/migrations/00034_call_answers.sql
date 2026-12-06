-- +goose Up
--
-- A call's answer runs the next step (docs/adr/0030): a call may carry what
-- its next step is to be handed back ("then"), and the step of the chain that
-- next step is. When the call is finished, its record links to the run its
-- answer started, or says why none did (the automation was switched off).
--
-- Additive: columns the previous binary does not read.
SET LOCAL lock_timeout = '5s';

ALTER TABLE automation_deliveries ADD COLUMN then_value jsonb;
ALTER TABLE automation_deliveries ADD COLUMN then_step integer;
ALTER TABLE automation_deliveries ADD COLUMN next_run_id uuid;
ALTER TABLE automation_deliveries ADD COLUMN then_note text;

-- +goose Down
ALTER TABLE automation_deliveries DROP COLUMN then_note;
ALTER TABLE automation_deliveries DROP COLUMN next_run_id;
ALTER TABLE automation_deliveries DROP COLUMN then_step;
ALTER TABLE automation_deliveries DROP COLUMN then_value;
