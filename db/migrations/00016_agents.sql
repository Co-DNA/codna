-- +goose Up
--
-- Agents (docs/adr/0021): a third kind of member, beside people and
-- management. An agent is a users row with kind 'agent', so grants, revisions
-- and usage name it like anyone else; what only an agent has is here.
--
-- Additive for the schema. A previous binary looks agents up nowhere it looks
-- people up (every such query says kind = 'person'), so an agent's token is
-- refused by it rather than taken for a person's.
ALTER TABLE users DROP CONSTRAINT users_kind_ck;
ALTER TABLE users ADD CONSTRAINT users_kind_ck CHECK (kind IN ('person', 'management', 'agent'));

CREATE TABLE agents (
    user_id     uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    -- How people name it in a share: agent:support-bot.
    slug        text NOT NULL,
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    -- Deleting an agent keeps the row, so its grants and its pages' history
    -- still have a name; its slug is free again.
    deleted_at  timestamptz,
    CONSTRAINT agents_slug_ck CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$')
);
CREATE UNIQUE INDEX agents_slug_key ON agents (slug) WHERE deleted_at IS NULL;

-- Who answers for an agent: they alone share with it, and they stand in for
-- it as the creator of what it wrote. Management names them.
CREATE TABLE agent_responsible (
    agent_id uuid NOT NULL REFERENCES agents (user_id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    added_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, user_id)
);
CREATE INDEX agent_responsible_user_idx ON agent_responsible (user_id);

-- +goose Down
DROP TABLE agent_responsible;
DROP TABLE agents;
DELETE FROM users WHERE kind = 'agent';
ALTER TABLE users DROP CONSTRAINT users_kind_ck;
ALTER TABLE users ADD CONSTRAINT users_kind_ck CHECK (kind IN ('person', 'management'));
