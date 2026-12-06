-- +goose Up
--
-- Scripts call the APIs they read (docs/adr/0028). An http connection's owner
-- lists the methods scripts may send it, none by default, so every source
-- that exists stays read-only; and any connection that reads or is called
-- may carry plain headers, sent with every request and shown to everyone who
-- may use it.
--
-- A call is kept as a delivery, with what it was asked to do and what the API
-- answered: the status, the answer cut short (cleared at 30 days) and how long
-- it took. A run's calls to one connection are made in order, so they are
-- read by run, connection and action index.
--
-- Additive: columns the previous binary does not read.
SET LOCAL lock_timeout = '5s';

ALTER TABLE connections ADD COLUMN methods text[] NOT NULL DEFAULT '{}';
ALTER TABLE connections ADD COLUMN plain_headers jsonb NOT NULL DEFAULT '{}';
ALTER TABLE connections ADD CONSTRAINT connections_methods_ck CHECK (
    methods <@ ARRAY['POST', 'PUT', 'PATCH', 'DELETE']::text[]
    AND (cardinality(methods) = 0 OR kind = 'http')
    AND (plain_headers = '{}'::jsonb OR kind = 'http')
);

ALTER TABLE automation_deliveries ADD COLUMN method text;
ALTER TABLE automation_deliveries ADD COLUMN path text;
ALTER TABLE automation_deliveries ADD COLUMN headers jsonb;
ALTER TABLE automation_deliveries ADD COLUMN form boolean NOT NULL DEFAULT false;
ALTER TABLE automation_deliveries ADD COLUMN answer_status integer;
ALTER TABLE automation_deliveries ADD COLUMN answer text;
ALTER TABLE automation_deliveries ADD COLUMN took_ms integer;
CREATE INDEX automation_deliveries_run_idx ON automation_deliveries (run_id, connection_id, action_index);

-- +goose Down
DROP INDEX automation_deliveries_run_idx;
DELETE FROM automation_deliveries WHERE method IS NOT NULL;
ALTER TABLE automation_deliveries DROP COLUMN took_ms;
ALTER TABLE automation_deliveries DROP COLUMN answer;
ALTER TABLE automation_deliveries DROP COLUMN answer_status;
ALTER TABLE automation_deliveries DROP COLUMN form;
ALTER TABLE automation_deliveries DROP COLUMN headers;
ALTER TABLE automation_deliveries DROP COLUMN path;
ALTER TABLE automation_deliveries DROP COLUMN method;
ALTER TABLE connections DROP CONSTRAINT connections_methods_ck;
ALTER TABLE connections DROP COLUMN plain_headers;
ALTER TABLE connections DROP COLUMN methods;
