-- +goose NO TRANSACTION
-- +goose Up
--
-- A third kind of automation, beside event and schedule: one that listens to
-- an incoming connection, and runs when another app sends to its address
-- (docs/adr/0027). A value is added to an enum outside a transaction, and
-- used only by the next migration.
--
-- Additive: the previous binary never reads a kind it did not write.
ALTER TYPE automation_kind ADD VALUE IF NOT EXISTS 'incoming';

-- +goose Down
-- Postgres cannot take a value out of an enum. The next migration's down
-- removes every automation of this kind, so the value is left unused.
SELECT 1;
