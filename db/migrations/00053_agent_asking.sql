-- +goose Up
--
-- An agent account can be asked (docs/adr/0051): CoDNA runs it, read only,
-- for the people allowed to ask it, and answers as the agent.
--
-- agent_asking: what its responsible people gave it to be run (the page of
-- its instructions, read whether or not it is shared with the agent, and a
-- model the chat may use), and management's monthly cap on what asking it
-- may cost, if any.
--
-- agent_askers: who may ask it, people and groups (Everyone among them).
-- Asking is not reading: it opens none of the agent's pages.
--
-- agent_exchanges: an asker's exchange with the agent, the agent's own
-- messages, so a later ask in the same conversation continues it. scope is
-- where it started (a chat conversation, an MCP session) and the only place
-- it continues.
--
-- agent_asks: each question and its answer, which the agent's responsible
-- people read for 90 days, without who asked; deleted after that.
--
-- chat_uses.agent_id: an ask's cost is a use of the asker's chat budget
-- (docs/adr/0050), recorded with the agent asked: who asked stays in the
-- counts, and an agent's month is summed against its cap.
--
-- Additive: four new tables and one nullable column. The previous binary
-- ignores them all.
SET LOCAL lock_timeout = '5s';

CREATE TABLE agent_asking (
    agent_id        uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    instructions_id uuid REFERENCES documents(id) ON DELETE SET NULL,
    model           text CHECK (model <> ''),
    cap_cents       bigint CHECK (cap_cents >= 0),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE agent_askers (
    agent_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    principal_type text NOT NULL CHECK (principal_type IN ('user', 'group')),
    principal_id   uuid NOT NULL,
    granted_by     uuid REFERENCES users(id) ON DELETE SET NULL,
    granted_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, principal_type, principal_id)
);
CREATE INDEX agent_askers_principal_idx ON agent_askers (principal_type, principal_id);

CREATE TABLE agent_exchanges (
    id         uuid PRIMARY KEY,
    agent_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    asker_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope      text NOT NULL,
    messages   jsonb NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX agent_exchanges_updated_idx ON agent_exchanges (updated_at);

CREATE TABLE agent_asks (
    id          uuid PRIMARY KEY,
    agent_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    exchange_id uuid REFERENCES agent_exchanges(id) ON DELETE SET NULL,
    use_id      uuid REFERENCES chat_uses(id) ON DELETE SET NULL,
    question    text NOT NULL,
    answer      text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX agent_asks_agent_idx ON agent_asks (agent_id, created_at DESC);

ALTER TABLE chat_uses ADD COLUMN agent_id uuid REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX chat_uses_agent_idx ON chat_uses (agent_id, created_at) WHERE agent_id IS NOT NULL;

-- +goose Down
DROP INDEX chat_uses_agent_idx;
ALTER TABLE chat_uses DROP COLUMN agent_id;
DROP TABLE agent_asks;
DROP TABLE agent_exchanges;
DROP TABLE agent_askers;
DROP TABLE agent_asking;
