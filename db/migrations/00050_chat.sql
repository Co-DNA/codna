-- +goose Up
--
-- A person talks to CoDNA in one chat (docs/adr/0050). The chat acts as its
-- person with CoDNA's own MCP tools, on the instance's models, within a
-- monthly budget of the person's own.
--
-- chat_conversations: one open conversation per person at a time (closed_at
-- NULL); Start over closes it. A closed one stays readable by its person and
-- is deleted 90 days after it closed. waiting holds the tool calls the person
-- has been asked about and has not yet decided, with the results of the
-- calls in the same turn that ran without asking, until every one is
-- decided. Management never reads a conversation.
--
-- chat_messages: what was said, in order. content is a list of blocks
-- (text, a tool call, a tool's result) in CoDNA's own shape, so a
-- conversation can move from one provider's model to another's.
--
-- chat_uses: what each message cost, by person and model, and the names of
-- the tools it called; never what was written. Kept apart from the
-- conversation, so the record of spending outlives it, as an ask's does
-- (model_asks, 00027). The month's chat spend counts against the person's
-- budget and, with automations' asks, against the instance's.
--
-- chat_budgets: a person's own monthly budget, set by management, in place
-- of the instance's default for everyone (the setting chat.budget_cents).
--
-- Additive: four new tables. The previous binary knows none of them.
SET LOCAL lock_timeout = '5s';

CREATE TABLE chat_conversations (
    id         uuid PRIMARY KEY,
    owner_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title      text NOT NULL DEFAULT '',
    waiting    jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    closed_at  timestamptz
);

-- One open conversation per person.
CREATE UNIQUE INDEX chat_conversations_open_idx ON chat_conversations (owner_id) WHERE closed_at IS NULL;
CREATE INDEX chat_conversations_closed_idx ON chat_conversations (owner_id, closed_at DESC) WHERE closed_at IS NOT NULL;

CREATE TABLE chat_messages (
    id              uuid PRIMARY KEY,
    conversation_id uuid NOT NULL REFERENCES chat_conversations(id) ON DELETE CASCADE,
    seq             integer NOT NULL,
    role            text NOT NULL CHECK (role IN ('user', 'assistant')),
    content         jsonb NOT NULL,
    model           text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (conversation_id, seq)
);

CREATE TABLE chat_uses (
    id          uuid PRIMARY KEY,
    person_id   uuid NOT NULL REFERENCES users(id),
    model       text NOT NULL,
    calls       integer NOT NULL DEFAULT 0,
    tools       text[] NOT NULL DEFAULT '{}',
    tokens_in   bigint NOT NULL DEFAULT 0,
    tokens_out  bigint NOT NULL DEFAULT 0,
    cost_micros bigint NOT NULL DEFAULT 0,
    status      text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'waiting', 'stopped', 'failed')),
    error       text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);

CREATE INDEX chat_uses_person_idx ON chat_uses (person_id, created_at);
CREATE INDEX chat_uses_created_idx ON chat_uses (created_at);

CREATE TABLE chat_budgets (
    person_id    uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    budget_cents bigint NOT NULL CHECK (budget_cents >= 0),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE chat_budgets;
DROP TABLE chat_uses;
DROP TABLE chat_messages;
DROP TABLE chat_conversations;
