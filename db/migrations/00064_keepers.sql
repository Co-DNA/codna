-- +goose Up
--
-- The keeper (docs/adr/0063). A person may switch one on (keepers); each
-- night it reads the raw pages of theirs that changed since kept_until, and
-- proposes changes to wiki pages, each from one raw page. A proposal
-- (keeper_proposals) is held: only its person sees it, until they send it on
-- to the page's editors as an ordinary suggestion (suggestion_id), apply it
-- themselves, or drop it. It is kept apart from edit_suggestions so that
-- nothing that reads suggestions, this binary or an older one, can show a
-- held proposal to a page's editors.
--
-- edits_hash is a hash of the edits. Unique per person and page, it is what
-- keeps a dropped proposal from being made again.
--
-- A night is paid from the person's chat budget and recorded in chat_uses as
-- 'keeper'.
--
-- Additive: two new tables, their indexes and trigger, and one more value a
-- column may hold. The previous binary knows neither table and never writes
-- the value.
SET LOCAL lock_timeout = '5s';

CREATE TABLE keepers (
    person_id  uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    is_on      boolean     NOT NULL DEFAULT false,
    kept_until timestamptz,
    note       jsonb,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE keeper_proposals (
    id            uuid PRIMARY KEY,
    person_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    document_id   uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    source_id     uuid        REFERENCES documents (id) ON DELETE SET NULL,
    base_version  integer     NOT NULL,
    edits         jsonb       NOT NULL,
    edits_hash    bytea       NOT NULL,
    reason        text        NOT NULL,
    diff          text        NOT NULL,
    status        text        NOT NULL DEFAULT 'held',
    suggestion_id uuid        REFERENCES edit_suggestions (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    decided_at    timestamptz,
    CONSTRAINT keeper_proposals_status_ck CHECK (status IN ('held', 'sent', 'applied', 'dropped')),
    CONSTRAINT keeper_proposals_reason_ck CHECK (btrim(reason) <> '')
);
CREATE UNIQUE INDEX keeper_proposals_change_key ON keeper_proposals (person_id, document_id, edits_hash);
CREATE INDEX keeper_proposals_held_idx ON keeper_proposals (person_id, created_at DESC) WHERE status = 'held';

-- A proposal made or decided changes its person's inbox, and nobody else's.
-- +goose StatementBegin
CREATE FUNCTION codna_live_keeper_proposal() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_live', 'inbox user:' || NEW.person_id::text);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER keeper_proposals_live
    AFTER INSERT OR UPDATE OF status ON keeper_proposals
    FOR EACH ROW EXECUTE FUNCTION codna_live_keeper_proposal();

ALTER TABLE chat_uses DROP CONSTRAINT chat_uses_purpose_check;
ALTER TABLE chat_uses ADD CONSTRAINT chat_uses_purpose_check CHECK (purpose IN ('chat', 'memory', 'improve', 'keeper'));

-- +goose Down
DELETE FROM chat_uses WHERE purpose = 'keeper';
ALTER TABLE chat_uses DROP CONSTRAINT chat_uses_purpose_check;
ALTER TABLE chat_uses ADD CONSTRAINT chat_uses_purpose_check CHECK (purpose IN ('chat', 'memory', 'improve'));
DROP TRIGGER keeper_proposals_live ON keeper_proposals;
DROP FUNCTION codna_live_keeper_proposal();
DROP TABLE keeper_proposals;
DROP TABLE keepers;
