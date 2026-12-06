-- +goose Up
--
-- Live updates for an open page (internal/live): a page being read or
-- written hears that a new version of it was saved, or that it went away,
-- and looks again -- so an editor learns of someone else's save while there
-- is still time to merge it, not when Save is refused.
--
-- The payload is "document doc:<id>", and only streams that asked to watch
-- that document, and could read it when they asked, are woken by it. They
-- are told its version, looked up as their person, never what changed.
--
-- On a new version, a deletion or restore, or a quarantine: the changes that
-- alter what a reader of the page sees. Not on the columns nothing shows.
--
-- Additive: a function and a trigger. The previous binary ignores a signal
-- it does not know, and says so in its log at warn, once per save; that
-- lasts only until the new binary is running.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
CREATE FUNCTION codna_live_document() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_live', 'document doc:' || NEW.id::text);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER documents_live
    AFTER UPDATE ON documents
    FOR EACH ROW
    WHEN (OLD.version IS DISTINCT FROM NEW.version
       OR OLD.deleted_at IS DISTINCT FROM NEW.deleted_at
       OR OLD.quarantined_at IS DISTINCT FROM NEW.quarantined_at)
    EXECUTE FUNCTION codna_live_document();

-- +goose Down
DROP TRIGGER documents_live ON documents;
DROP FUNCTION codna_live_document();
