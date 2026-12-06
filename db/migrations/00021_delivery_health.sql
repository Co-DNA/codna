-- +goose Up
--
-- How each connection's posts are going, for the people who manage it
-- (docs/adr/0023): counts over the last week, and the last post that landed
-- and the last that failed. Deliveries were indexed by automation alone; these
-- read them by connection. Failures are few, so the second index stays small
-- and finds the last one without walking every post that landed.
--
-- Additive: two indexes the previous binary neither needs nor minds.
SET LOCAL lock_timeout = '5s';
CREATE INDEX automation_deliveries_connection_idx
    ON automation_deliveries (connection_id, created_at DESC);
CREATE INDEX automation_deliveries_failed_idx
    ON automation_deliveries (connection_id, created_at DESC) WHERE status = 'failed';

-- +goose Down
DROP INDEX automation_deliveries_failed_idx;
DROP INDEX automation_deliveries_connection_idx;
