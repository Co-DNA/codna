-- +goose Up
--
-- Suggested changes to a page (docs/adr/0024): edits in edit_document's shape,
-- kept until someone who can edit the page accepts or rejects them. Accepting
-- applies them to the page as it is then, as an ordinary revision; this row
-- keeps who suggested what and why, and how it was decided.
--
-- edits_hash is a hash of the edits, title and tags. Unique per document, it
-- is what makes a rejection durable: the same change suggested again finds
-- the row it was, as a rejected link does.
--
-- A trigger tells whoever decides that their inbox changed, as one does for
-- suggested links (00007): the page's creator and its write grantees, and
-- the suggester once a decision is made.
--
-- Additive: one new table and its trigger. The previous binary knows neither.
SET LOCAL lock_timeout = '5s';

CREATE TABLE edit_suggestions (
    id               uuid PRIMARY KEY,
    document_id      uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    base_version     integer NOT NULL,
    edits            jsonb NOT NULL,
    title            text,
    tags             text[],
    reason           text NOT NULL,
    diff             text NOT NULL,
    edits_hash       bytea NOT NULL,
    suggested_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    status           text NOT NULL DEFAULT 'pending',
    decided_by       uuid REFERENCES users (id) ON DELETE SET NULL,
    decided_at       timestamptz,
    decision_reason  text,
    accepted_version integer,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT edit_suggestions_status_ck CHECK (status IN ('pending', 'accepted', 'rejected', 'withdrawn')),
    CONSTRAINT edit_suggestions_reason_ck CHECK (btrim(reason) <> '')
);
CREATE UNIQUE INDEX edit_suggestions_change_key ON edit_suggestions (document_id, edits_hash);
CREATE INDEX edit_suggestions_pending_idx ON edit_suggestions (document_id) WHERE status = 'pending';
CREATE INDEX edit_suggestions_suggester_idx ON edit_suggestions (suggested_by, created_at DESC);

-- +goose StatementBegin
CREATE FUNCTION codna_live_edit_suggestion() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_live', 'inbox user:' || d.created_by::text)
       FROM documents d WHERE d.id = NEW.document_id;
    PERFORM pg_notify('codna_live', 'inbox ' || a.principal_type::text || ':' || a.principal_id::text)
       FROM document_access a WHERE a.document_id = NEW.document_id AND a.permission = 'write';
    IF TG_OP = 'UPDATE' AND NEW.suggested_by IS NOT NULL THEN
        PERFORM pg_notify('codna_live', 'inbox user:' || NEW.suggested_by::text);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER edit_suggestions_live
    AFTER INSERT OR UPDATE OF status ON edit_suggestions
    FOR EACH ROW EXECUTE FUNCTION codna_live_edit_suggestion();

-- +goose Down
DROP TRIGGER edit_suggestions_live ON edit_suggestions;
DROP FUNCTION codna_live_edit_suggestion();
DROP TABLE edit_suggestions;
