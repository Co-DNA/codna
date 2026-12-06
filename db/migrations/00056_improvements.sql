-- +goose Up
--
-- An agent's instructions, or a report's template, can be tried against a
-- change on past work, and the change is suggested (docs/adr/0053).
--
-- improvements: one Improve, started by someone who can edit the page: what
-- was improved (an agent's instructions, or a page an automation's asks are
-- given), what they said was wrong, how it went, what it found, the review
-- page it wrote and the suggestion it made. Its cost is the sum of its
-- chat_uses.
--
-- chat_uses.purpose takes 'improve', and improvement_id ties each use to its
-- improvement: an improvement is paid from its starter's chat budget, as an
-- ask is.
--
-- Additive: one new table, one nullable column, and a CHECK that allows one
-- value more. The previous binary writes only values it already did.
SET LOCAL lock_timeout = '5s';

CREATE TABLE improvements (
    id            uuid        PRIMARY KEY,
    kind          text        NOT NULL CHECK (kind IN ('agent', 'automation')),
    agent_id      uuid        REFERENCES users (id) ON DELETE CASCADE,
    automation_id uuid        REFERENCES automations (id) ON DELETE CASCADE,
    page_id       uuid        REFERENCES documents (id) ON DELETE SET NULL,
    started_by    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    note          text        NOT NULL DEFAULT '',
    status        text        NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'done', 'failed')),
    result        jsonb,
    review_id     uuid        REFERENCES documents (id) ON DELETE SET NULL,
    suggestion_id uuid        REFERENCES edit_suggestions (id) ON DELETE SET NULL,
    error         text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz,
    CONSTRAINT improvements_target_ck CHECK (
        (kind = 'agent' AND agent_id IS NOT NULL AND automation_id IS NULL) OR
        (kind = 'automation' AND automation_id IS NOT NULL AND agent_id IS NULL))
);
CREATE INDEX improvements_agent_idx ON improvements (agent_id, created_at DESC) WHERE agent_id IS NOT NULL;
CREATE INDEX improvements_automation_idx ON improvements (automation_id, created_at DESC) WHERE automation_id IS NOT NULL;

ALTER TABLE chat_uses DROP CONSTRAINT chat_uses_purpose_check;
ALTER TABLE chat_uses ADD CONSTRAINT chat_uses_purpose_check CHECK (purpose IN ('chat', 'memory', 'improve'));
ALTER TABLE chat_uses ADD COLUMN improvement_id uuid REFERENCES improvements (id) ON DELETE SET NULL;
CREATE INDEX chat_uses_improvement_idx ON chat_uses (improvement_id) WHERE improvement_id IS NOT NULL;

-- +goose Down
DROP INDEX chat_uses_improvement_idx;
ALTER TABLE chat_uses DROP COLUMN improvement_id;
DELETE FROM chat_uses WHERE purpose = 'improve';
ALTER TABLE chat_uses DROP CONSTRAINT chat_uses_purpose_check;
ALTER TABLE chat_uses ADD CONSTRAINT chat_uses_purpose_check CHECK (purpose IN ('chat', 'memory'));
DROP TABLE improvements;
