-- +goose Up
--
-- A person keeps several open chat conversations (docs/adr/0070, phase 2):
-- "one open conversation at a time" goes. Each answers on its own, and a
-- person may have a few answering at once (chat.MaxAnswering).
--
-- The unique index on a person's open conversation becomes a plain one, by
-- when each last moved, for the list of open conversations. The previous
-- binary still runs: it reads the open conversation as "the one" and finds
-- one of several, and its insert's ON CONFLICT no longer has an index to
-- name, so it fails to open a new one until it is replaced.
SET LOCAL lock_timeout = '5s';

DROP INDEX chat_conversations_open_idx;
CREATE INDEX chat_conversations_open_idx ON chat_conversations (owner_id, updated_at DESC) WHERE closed_at IS NULL;

-- +goose Down
-- Back to one open conversation each: all but the latest are closed.
UPDATE chat_conversations c SET closed_at = now(), waiting = NULL
WHERE closed_at IS NULL AND EXISTS (
    SELECT 1 FROM chat_conversations n
    WHERE n.owner_id = c.owner_id AND n.closed_at IS NULL
      AND (n.updated_at, n.id) > (c.updated_at, c.id));
DROP INDEX chat_conversations_open_idx;
CREATE UNIQUE INDEX chat_conversations_open_idx ON chat_conversations (owner_id) WHERE closed_at IS NULL;
