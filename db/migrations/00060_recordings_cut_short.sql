-- +goose Up
--
-- A recording whose file arrived cut short: a download that stopped part-way,
-- which still opens and shows its whole length, but holds only its first
-- minutes. What is known of it, as JSON (recording.CutShort): what the whole
-- file comes to, how long it says it is, and how much of its sound is here.
-- Null for a whole file, and for every recording from before this.
--
-- Additive: a column the previous binary does not read.
SET LOCAL lock_timeout = '5s';
ALTER TABLE recordings ADD COLUMN cut_short jsonb;

-- +goose Down
SET LOCAL lock_timeout = '5s';
ALTER TABLE recordings DROP COLUMN cut_short;
