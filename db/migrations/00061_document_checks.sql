-- +goose Up
--
-- A wiki page's check (docs/adr/0056): a person marks it checked until a
-- date, or with no end; anyone who can read it marks it outdated, with a
-- reason. Each mark is a row, added and never changed but for
-- expired_notified_at, so a page keeps the whole story of who checked it and
-- who found it wrong.
--
-- Where a page stands is read from its rows by seq:
--
--   * its base is its latest 'checked' or 'unchecked' row: checked until a
--     date (expired once it has passed), or the check taken off;
--   * on top of the base, its latest 'outdated' row after it is a flag, unless
--     a 'cleared' row came after that: the outdated mark taken off, which
--     puts the page back to its base.
--
-- codna_check_state says it in SQL, for filters and the hourly run; the Go
-- in internal/check says it for everything shown, and a test holds the two
-- to the same answers.
--
-- by_user_id is who made the mark: a person, an agent account, or the owner
-- of the automation whose script made it (by_automation_id, via
-- 'automation:<name>'), as a script's suggested change names its owner
-- (adr/0035). via is the AI tool, as versions record one (adr/0033).
--
-- Additive: a new table, its indexes and one function. The previous binary
-- knows none of them.
SET LOCAL lock_timeout = '5s';

CREATE TABLE document_checks (
    id                  uuid PRIMARY KEY,
    seq                 bigint NOT NULL GENERATED ALWAYS AS IDENTITY,
    document_id         uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    state               text NOT NULL,
    by_user_id          uuid REFERENCES users (id) ON DELETE SET NULL,
    by_automation_id    uuid REFERENCES automations (id) ON DELETE SET NULL,
    via                 text,
    version             integer NOT NULL,
    until               timestamptz,
    reason              text,
    created_at          timestamptz NOT NULL DEFAULT now(),
    expired_notified_at timestamptz,
    CONSTRAINT document_checks_state_ck CHECK (state IN ('checked', 'unchecked', 'outdated', 'cleared')),
    CONSTRAINT document_checks_until_ck CHECK (until IS NULL OR state = 'checked'),
    CONSTRAINT document_checks_reason_ck CHECK ((state = 'outdated') = (reason IS NOT NULL))
);
CREATE UNIQUE INDEX document_checks_seq_idx ON document_checks (seq);
CREATE INDEX document_checks_document_idx ON document_checks (document_id, seq DESC);
CREATE INDEX document_checks_by_idx ON document_checks (by_user_id, created_at DESC);
-- The checks that may run out and have not been told: what the hourly run
-- looks through.
CREATE INDEX document_checks_due_idx ON document_checks (until)
    WHERE state = 'checked' AND until IS NOT NULL AND expired_notified_at IS NULL;

-- codna_check_state is where a page stands at a time: checked, expired,
-- outdated or unchecked.
-- +goose StatementBegin
CREATE FUNCTION codna_check_state(doc uuid, at timestamptz) RETURNS text
LANGUAGE sql STABLE AS $$
    WITH base AS (
        SELECT seq, state, until FROM document_checks
        WHERE document_id = doc AND state IN ('checked', 'unchecked')
        ORDER BY seq DESC LIMIT 1
    ), flag AS (
        SELECT 1 AS flagged FROM document_checks o
        WHERE o.document_id = doc AND o.state = 'outdated'
          AND o.seq > COALESCE((SELECT seq FROM base), 0)
          AND NOT EXISTS (
              SELECT 1 FROM document_checks x
              WHERE x.document_id = doc AND x.state = 'cleared' AND x.seq > o.seq
          )
        LIMIT 1
    )
    SELECT CASE
        WHEN EXISTS (SELECT 1 FROM flag) THEN 'outdated'
        WHEN (SELECT state FROM base) = 'checked'
             AND ((SELECT until FROM base) IS NULL OR (SELECT until FROM base) > at) THEN 'checked'
        WHEN (SELECT state FROM base) = 'checked' THEN 'expired'
        ELSE 'unchecked'
    END
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION codna_check_state(uuid, timestamptz);
DROP TABLE document_checks;
