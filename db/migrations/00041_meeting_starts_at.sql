-- +goose Up

-- A meeting may be planned for a time instead of started at once (docs/meetings.md).
-- `starts_at` is that time; `opens_at` when the meetings service opens its room, shortly
-- before. Until then the service says 'scheduled', and the page has the guest link to
-- share and people to invite, but no call to join. A meeting started at once has neither.
ALTER TABLE meetings ADD COLUMN starts_at timestamptz;
ALTER TABLE meetings ADD COLUMN opens_at timestamptz;

-- +goose Down
ALTER TABLE meetings DROP COLUMN opens_at;
ALTER TABLE meetings DROP COLUMN starts_at;
