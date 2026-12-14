-- +goose Up
--
-- Where a conversation came from (docs/adr/0070, phase 4). '' is the
-- person's own, started in a chat. 'mcp:<client>' holds the sessions an AI
-- tool started over MCP, such as Claude Code: one open conversation per
-- person and tool, its sub-sessions the sessions that tool started, so the
-- person sees them in their chat and in Activity like any other.
-- 'fork:<id>' is a copy of the conversation id, made to try another way
-- from where it stood.
--
-- Additive: the previous binary ignores the column.
SET LOCAL lock_timeout = '5s';

ALTER TABLE chat_conversations ADD COLUMN origin text NOT NULL DEFAULT '';

CREATE INDEX chat_conversations_origin_idx ON chat_conversations (owner_id, origin)
    WHERE origin <> '' AND closed_at IS NULL;

-- +goose Down
DROP INDEX chat_conversations_origin_idx;
ALTER TABLE chat_conversations DROP COLUMN origin;
