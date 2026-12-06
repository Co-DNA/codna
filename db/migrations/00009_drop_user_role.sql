-- +goose Up
--
-- The contract half of 00002 (docs/adr/0013-no-administrators.md). users.role
-- has been unread since then, and since 2026-10-15 no query names it.
--
-- This is the first migration that takes something away, so the build before
-- it matters: an upgrade that fails goes back to that build on this schema.
-- A build from 2026-10-15 on, which is every release, runs without the
-- column. One from before names it
-- in every user query, because sqlc writes `SELECT *` out as the columns of
-- the day, and fails on every lookup.
--
-- Dropping a column changes only the catalog; it gives up after five seconds
-- rather than wait behind a long transaction.
SET LOCAL lock_timeout = '5s';
ALTER TABLE users DROP COLUMN role;
DROP TYPE user_role;

-- +goose Down
-- Who was an admin is not restored: everyone comes back a member, as everyone
-- has been since 00002. Management gets back the admin role 00002 gave it for
-- the binary before that.
CREATE TYPE user_role AS ENUM ('admin', 'member');
ALTER TABLE users ADD COLUMN role user_role NOT NULL DEFAULT 'member';
UPDATE users SET role = 'admin' WHERE kind = 'management';
