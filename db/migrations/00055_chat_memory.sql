-- +goose Up
--
-- A person's chat learns into a memory page they own (docs/adr/0052).
--
-- chat_memory: each person's memory, by the id of its page in output (which
-- they may move or rename), whether they turned it off, how far the nightly
-- run has read their conversations, and the morning note it left: what it
-- learned, the page's versions before and after, so Undo can restore it, and
-- the pages it thinks are wrong, which the person may offer a fix to.
--
-- chat_messages.wrong: the Wrong mark on an answer, with its note if any;
-- wrong_at is when it was set, so the nightly run reads a mark made today on
-- an answer from last week.
--
-- chat_uses.purpose: a nightly run is a use of its person's chat budget,
-- recorded as memory; changed says whether it changed the page. What the
-- memory says is never recorded.
--
-- Additive: one new table, four nullable or defaulted columns. The previous
-- binary ignores them all.
SET LOCAL lock_timeout = '5s';

CREATE TABLE chat_memory (
    person_id     uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    document_id   uuid REFERENCES documents(id) ON DELETE SET NULL,
    off           boolean NOT NULL DEFAULT false,
    learned_until timestamptz,
    note          jsonb,
    updated_at    timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE chat_messages ADD COLUMN wrong jsonb;
ALTER TABLE chat_messages ADD COLUMN wrong_at timestamptz;
CREATE INDEX chat_messages_wrong_idx ON chat_messages (wrong_at) WHERE wrong_at IS NOT NULL;

ALTER TABLE chat_uses ADD COLUMN purpose text NOT NULL DEFAULT 'chat' CHECK (purpose IN ('chat', 'memory'));
ALTER TABLE chat_uses ADD COLUMN changed boolean;

-- +goose Down
ALTER TABLE chat_uses DROP COLUMN changed;
ALTER TABLE chat_uses DROP COLUMN purpose;
DROP INDEX chat_messages_wrong_idx;
ALTER TABLE chat_messages DROP COLUMN wrong_at;
ALTER TABLE chat_messages DROP COLUMN wrong;
DROP TABLE chat_memory;
