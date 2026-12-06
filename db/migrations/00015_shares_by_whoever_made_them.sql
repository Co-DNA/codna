-- +goose Up
--
-- Anyone who can edit a page can share it (docs/adr/0020), so the shares a
-- person made are no longer found through the documents they created. Who they
-- shared with -- the people their share picker offers (KnownPeople) -- is now
-- read from the access log by who made each grant, which this index serves.
--
-- Additive: the previous binary never asks by actor, and an index it does not
-- use costs it nothing.
CREATE INDEX access_events_granted_by_actor_idx
    ON access_events (actor_id)
    WHERE action = 'granted' AND principal_type = 'user';

-- +goose Down
DROP INDEX access_events_granted_by_actor_idx;
