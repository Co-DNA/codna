-- +goose Up
--
-- A chat's answer runs on the server, not inside the request that asked for
-- it (docs/adr/0070): closing the window or losing the network no longer
-- stops it, and a window that comes back follows it from where it was.
--
-- Each conversation carries its state, for the page and the desktop app to
-- show: idle (answered, open for the next message), working, waiting (on the
-- person's Do it / Don't), failed or stopped, with a line saying why.
-- seen_at is when its person last looked at it, so a failed or stopped
-- answer stays marked until they have.
--
-- The process running an answer holds a lease on its conversation
-- (lease_holder, lease_until), renewed while it works. Another process may
-- take the conversation only once the lease has run out, so two servers never
-- answer the same conversation at once, and an answer cut short by a restart
-- is found and marked failed. stop_requested is Stop pressed while another
-- process holds the lease: the holder sees it as it renews.
--
-- A change of state signals codna_live as `chat user:<owner>`, so the
-- person's open pages and apps ask again.
--
-- Additive: new columns with defaults and a trigger. The previous binary
-- reads none of them, and logs the new signal as one it does not know.
SET LOCAL lock_timeout = '5s';

ALTER TABLE chat_conversations
    ADD COLUMN state text NOT NULL DEFAULT 'idle'
        CHECK (state IN ('idle', 'working', 'waiting', 'failed', 'stopped')),
    ADD COLUMN state_reason text NOT NULL DEFAULT '',
    ADD COLUMN seen_at timestamptz,
    ADD COLUMN lease_holder text,
    ADD COLUMN lease_until timestamptz,
    ADD COLUMN stop_requested boolean NOT NULL DEFAULT false;

-- What waits for its person already says so.
UPDATE chat_conversations SET state = 'waiting' WHERE waiting IS NOT NULL AND closed_at IS NULL;

CREATE INDEX chat_conversations_working_idx ON chat_conversations (lease_until) WHERE state = 'working';

-- +goose StatementBegin
CREATE FUNCTION codna_live_chat() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_live', 'chat user:' || NEW.owner_id::text);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER chat_conversations_live
    AFTER UPDATE OF state, closed_at ON chat_conversations
    FOR EACH ROW
    WHEN (OLD.state IS DISTINCT FROM NEW.state OR OLD.closed_at IS DISTINCT FROM NEW.closed_at)
    EXECUTE FUNCTION codna_live_chat();

-- +goose Down
DROP TRIGGER chat_conversations_live ON chat_conversations;
DROP FUNCTION codna_live_chat();
DROP INDEX chat_conversations_working_idx;
ALTER TABLE chat_conversations
    DROP COLUMN stop_requested,
    DROP COLUMN lease_until,
    DROP COLUMN lease_holder,
    DROP COLUMN seen_at,
    DROP COLUMN state_reason,
    DROP COLUMN state;
