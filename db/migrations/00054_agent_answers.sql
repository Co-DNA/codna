-- +goose Up
--
-- An agent account's answers are posted to a connection (docs/adr/0045,
-- step 3): when a question an agent asked is answered or expires, CoDNA
-- posts what went back to the connection set on the agent, with that
-- connection's credentials, and retries as posts are retried.
--
-- agent_answers: the one connection an agent's answers go to, and who set
-- it. A responsible person sets one of the connections they may use, and
-- the post rides on that: it stops when they no longer answer for the agent
-- or may no longer use the connection. Management sets one of the
-- instance's (by_management, set_by NULL).
--
-- question_deliveries: each answer posted, at most one a question, with
-- how it went: what automation_deliveries is for a script's posts.
--
-- Additive: two new tables. The previous binary ignores them.
SET LOCAL lock_timeout = '5s';

CREATE TABLE agent_answers (
    agent_id      uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    connection_id uuid NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
    set_by        uuid REFERENCES users(id) ON DELETE SET NULL,
    by_management boolean NOT NULL DEFAULT false,
    set_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE question_deliveries (
    id            uuid PRIMARY KEY,
    question_id   uuid NOT NULL UNIQUE REFERENCES questions(id) ON DELETE CASCADE,
    agent_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    connection_id uuid REFERENCES connections(id) ON DELETE SET NULL,
    connection    text NOT NULL,
    payload       jsonb NOT NULL,
    status        text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'delivered', 'failed')),
    attempts      integer NOT NULL DEFAULT 0,
    last_error    text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz
);
CREATE INDEX question_deliveries_agent_idx ON question_deliveries (agent_id, created_at DESC);

-- +goose Down
DROP TABLE question_deliveries;
DROP TABLE agent_answers;
