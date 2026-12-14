-- +goose Up
--
-- A conversation can start sub-sessions (docs/adr/0070, phase 3): a
-- conversation of its own, with a parent, that works on a brief and leaves
-- a report. parent_id is the conversation that started it; a sub-session
-- has no sub-sessions of its own. name is how the parent and the person
-- point at it, unique among its siblings. mode is what it may change
-- without asking: write (pages, as its person; sharing, deleting and
-- sending outside still ask), ask (every change asks, as a conversation
-- does), suggest (only suggestions, comments, questions and feedback) or
-- read (nothing). cap_micros is what it may spend, 0 for no cap of its own.
-- report is what it left when it ended, for the parent. spawn_ok is the
-- person's yes to the conversation starting sub-sessions, asked once.
--
-- Two states join: done (a sub-session finished its brief) and
-- waiting_sessions (a conversation waits for its sub-sessions' reports).
--
-- chat_uses.conversation_id is the conversation a use was for, so a
-- sub-session's spending is known against its cap.
--
-- Additive, but for the state check: the previous binary never writes the
-- new states, and shows a conversation in one as it shows an unknown one.
SET LOCAL lock_timeout = '5s';

ALTER TABLE chat_conversations
    ADD COLUMN parent_id uuid REFERENCES chat_conversations(id) ON DELETE CASCADE,
    ADD COLUMN name text NOT NULL DEFAULT '',
    ADD COLUMN mode text NOT NULL DEFAULT 'ask' CHECK (mode IN ('write', 'ask', 'suggest', 'read')),
    ADD COLUMN cap_micros bigint NOT NULL DEFAULT 0 CHECK (cap_micros >= 0),
    ADD COLUMN report jsonb,
    ADD COLUMN spawn_ok boolean NOT NULL DEFAULT false;

ALTER TABLE chat_conversations DROP CONSTRAINT chat_conversations_state_check;
ALTER TABLE chat_conversations ADD CONSTRAINT chat_conversations_state_check
    CHECK (state IN ('idle', 'working', 'waiting', 'failed', 'stopped', 'done', 'waiting_sessions'));

CREATE INDEX chat_conversations_parent_idx ON chat_conversations (parent_id) WHERE parent_id IS NOT NULL;

ALTER TABLE chat_uses
    ADD COLUMN conversation_id uuid REFERENCES chat_conversations(id) ON DELETE SET NULL;
CREATE INDEX chat_uses_conversation_idx ON chat_uses (conversation_id) WHERE conversation_id IS NOT NULL;

-- +goose Down
DROP INDEX chat_uses_conversation_idx;
ALTER TABLE chat_uses DROP COLUMN conversation_id;
DELETE FROM chat_conversations WHERE parent_id IS NOT NULL;
UPDATE chat_conversations SET state = 'idle' WHERE state IN ('done', 'waiting_sessions');
ALTER TABLE chat_conversations DROP CONSTRAINT chat_conversations_state_check;
ALTER TABLE chat_conversations ADD CONSTRAINT chat_conversations_state_check
    CHECK (state IN ('idle', 'working', 'waiting', 'failed', 'stopped'));
DROP INDEX chat_conversations_parent_idx;
ALTER TABLE chat_conversations
    DROP COLUMN spawn_ok,
    DROP COLUMN report,
    DROP COLUMN cap_micros,
    DROP COLUMN mode,
    DROP COLUMN name,
    DROP COLUMN parent_id;
