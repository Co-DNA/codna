-- +goose Up
--
-- Incoming connections (docs/adr/0027): another app sends to an address CoDNA
-- gives, and the automations listening to it run.
--
-- An incoming connection's url_sealed holds the secret part of its address,
-- sealed like any connection's secret, so its owner can be shown it again;
-- address_hash is that part's SHA-256, by which a request finds it. It has no
-- host: nothing is sent anywhere.
--
-- An incoming automation names the connection it listens to. Removing the
-- connection leaves it listening to nothing, which its page says.
--
-- incoming_requests keeps what was sent, for 7 days, with how the sender was
-- answered: so the owner sees what arrived, and an agent writes the script
-- for it. Its id is the id of the event that started the runs, which is how a
-- run's record leads back to the request. A delivery id, when the sender gave
-- one, is unique per connection: a retry starts nothing.
--
-- Additive: a kind more, two columns and a table the previous binary does not
-- read.
SET LOCAL lock_timeout = '5s';

ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'claude-routine', 'http', 'postgres', 'incoming'));
ALTER TABLE connections ADD COLUMN address_hash bytea;
CREATE UNIQUE INDEX connections_address_idx ON connections (address_hash) WHERE address_hash IS NOT NULL;
ALTER TABLE connections ADD CONSTRAINT connections_address_ck
    CHECK ((kind = 'incoming') = (address_hash IS NOT NULL));

ALTER TABLE automations ADD COLUMN connection_id uuid REFERENCES connections (id) ON DELETE SET NULL;
ALTER TABLE automations DROP CONSTRAINT automations_shape_ck;
ALTER TABLE automations ADD CONSTRAINT automations_shape_ck CHECK (
    (kind = 'event'    AND cardinality(trigger_events) > 0 AND schedule IS NULL) OR
    (kind = 'schedule' AND schedule IS NOT NULL) OR
    (kind = 'incoming' AND schedule IS NULL)
);
CREATE INDEX automations_listening_idx ON automations (connection_id)
    WHERE enabled AND kind = 'incoming';

CREATE TABLE incoming_requests (
    id            uuid PRIMARY KEY,
    connection_id uuid NOT NULL REFERENCES connections (id) ON DELETE CASCADE,
    received_at   timestamptz NOT NULL DEFAULT now(),
    -- What the sender was answered: 202 taken, 413 too large, 415 a body
    -- that is not text.
    status        integer NOT NULL,
    method        text NOT NULL,
    content_type  text NOT NULL DEFAULT '',
    remote        text NOT NULL DEFAULT '',
    query         jsonb NOT NULL DEFAULT '{}',
    headers       jsonb NOT NULL DEFAULT '{}',
    body          bytea NOT NULL DEFAULT '',
    delivery_id   text
);
CREATE INDEX incoming_requests_connection_idx ON incoming_requests (connection_id, received_at DESC);
CREATE UNIQUE INDEX incoming_requests_delivery_idx ON incoming_requests (connection_id, delivery_id)
    WHERE delivery_id IS NOT NULL;
CREATE INDEX incoming_requests_received_idx ON incoming_requests (received_at);

-- Which runs a request started.
CREATE INDEX automation_runs_event_idx ON automation_runs (event_id) WHERE event_id IS NOT NULL;

-- +goose Down
DROP INDEX automation_runs_event_idx;
DROP TABLE incoming_requests;
DELETE FROM automations WHERE kind = 'incoming';
DROP INDEX automations_listening_idx;
ALTER TABLE automations DROP CONSTRAINT automations_shape_ck;
ALTER TABLE automations ADD CONSTRAINT automations_shape_ck CHECK (
    (kind = 'event'    AND cardinality(trigger_events) > 0 AND schedule IS NULL) OR
    (kind = 'schedule' AND schedule IS NOT NULL)
);
ALTER TABLE automations DROP COLUMN connection_id;
DELETE FROM connections WHERE kind = 'incoming';
ALTER TABLE connections DROP CONSTRAINT connections_address_ck;
DROP INDEX connections_address_idx;
ALTER TABLE connections DROP COLUMN address_hash;
ALTER TABLE connections DROP CONSTRAINT connections_kind_ck;
ALTER TABLE connections ADD CONSTRAINT connections_kind_ck
    CHECK (kind IN ('webhook', 'slack', 'claude-routine', 'http', 'postgres'));
