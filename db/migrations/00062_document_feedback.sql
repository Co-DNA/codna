-- +goose Up
--
-- Whether a page helped the AI tools that used it (docs/adr/0057): one
-- verdict per person, tool, page and day, helped or fell short, with a note
-- saying what was missing when it fell short. A later verdict that day
-- replaces the earlier. Shown by tool and without names, as reads are
-- (docs/adr/0033); kept 90 days and pruned with them.
--
-- via is the tool, as document_reads keeps it ('mcp:<tool>'), or 'agent'
-- for an agent account, which user_id names.
--
-- Additive: a new table and its indexes. The previous binary knows neither.
SET LOCAL lock_timeout = '5s';

CREATE TABLE document_feedback (
    document_id uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    via         text        NOT NULL,
    day         date        NOT NULL,
    verdict     text        NOT NULL,
    note        text,
    version     integer     NOT NULL,
    at          timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (document_id, user_id, via, day),
    CONSTRAINT document_feedback_verdict_ck CHECK (verdict IN ('helped', 'fell_short')),
    CONSTRAINT document_feedback_note_ck CHECK ((verdict = 'fell_short') = (note IS NOT NULL))
);
CREATE INDEX document_feedback_document_idx ON document_feedback (document_id, day DESC);
CREATE INDEX document_feedback_user_idx ON document_feedback (user_id, at DESC);
CREATE INDEX document_feedback_day_idx ON document_feedback (day);

-- +goose Down
DROP TABLE document_feedback;
