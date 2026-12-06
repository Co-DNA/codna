-- +goose Up
--
-- Why an automation was switched off for failing. Its owner was told once, in
-- the inbox, and after that an automation turned off by CoDNA looked exactly
-- like one its owner had turned off: "Off", with the reason five runs down
-- its history. disabled_reason keeps the sentence the inbox gave, and
-- disabled_at when, until the automation is switched on again.
--
-- Additive: the previous binary names its columns explicitly and neither
-- reads nor writes these, so it keeps working while an upgrade replaces it.
SET LOCAL lock_timeout = '5s';
ALTER TABLE automations
    ADD COLUMN disabled_reason text,
    ADD COLUMN disabled_at     timestamptz;

-- +goose Down
ALTER TABLE automations DROP COLUMN disabled_at, DROP COLUMN disabled_reason;
