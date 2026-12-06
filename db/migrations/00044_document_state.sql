-- +goose Up
--
-- A dashboard keeps what people change in it (docs/adr/0042): a tick, a
-- note, a deadline moved. It is kept beside the page, not in it: one row for
-- each key, so two people changing different keys at once keep both, and a
-- change is no version of the page. Each key says who had the dashboard open
-- when it was last changed, and when.
--
-- It goes with its page: a page deleted for good takes its state with it. A
-- person removed leaves what they changed, with nobody named.
--
-- A page being read hears that its state changed (internal/live), as it
-- hears of a new version (00018): "state doc:<id>", to the streams watching
-- that document.
--
-- Additive: a table and a trigger. The previous binary reads neither, and
-- says at warn that it heard a signal it does not know, until the new one
-- is running.
SET LOCAL lock_timeout = '5s';

CREATE TABLE document_state (
    document_id uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    key         text        NOT NULL,
    value       jsonb       NOT NULL,
    changed_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    changed_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (document_id, key),
    CONSTRAINT document_state_key_ck CHECK (key <> '' AND char_length(key) <= 128)
);

-- +goose StatementBegin
CREATE FUNCTION codna_live_document_state() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM pg_notify('codna_live', 'state doc:' || OLD.document_id::text);
    ELSE
        PERFORM pg_notify('codna_live', 'state doc:' || NEW.document_id::text);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER document_state_live
    AFTER INSERT OR UPDATE OR DELETE ON document_state
    FOR EACH ROW EXECUTE FUNCTION codna_live_document_state();

-- +goose Down
DROP TRIGGER document_state_live ON document_state;
DROP FUNCTION codna_live_document_state();
DROP TABLE document_state;
