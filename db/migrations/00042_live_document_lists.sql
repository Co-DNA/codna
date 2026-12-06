-- +goose Up
--
-- Live updates for the lists a person has open (internal/live): a page made,
-- moved, renamed, retagged, deleted, restored, quarantined or given to
-- someone else changes the sidebar tree, Home and the folder pages of whoever
-- can see it. Until now only a share said so, and a page its creator made --
-- through an agent, an automation, an import or another tab -- appeared in
-- the tabs they already had open only at the next reload.
--
-- The payload is the one a share sends, "access <principal>": what this
-- person can see has changed. It goes to the page's creator and, when it
-- already existed, to everyone it is shared with. A new page's grants -- a
-- folder share reaching it -- are said by the share trigger beside them.
--
-- Not on a save that leaves all of that as it was: the page itself hears it
-- (00018), and a list shows nothing of it. Saying it to everyone a handbook
-- is shared with would wake every open tab in the company at every save.
--
-- Additive: a function and two triggers, on a signal the previous binary
-- already understands.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
CREATE FUNCTION codna_live_document_list() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_live', 'access user:' || NEW.created_by::text);
    IF TG_OP = 'UPDATE' THEN
        IF OLD.created_by IS DISTINCT FROM NEW.created_by THEN
            PERFORM pg_notify('codna_live', 'access user:' || OLD.created_by::text);
        END IF;
        PERFORM pg_notify('codna_live', 'access ' || a.principal_type::text || ':' || a.principal_id::text)
           FROM document_access a WHERE a.document_id = NEW.id;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER documents_list_live_insert
    AFTER INSERT ON documents
    FOR EACH ROW EXECUTE FUNCTION codna_live_document_list();

CREATE TRIGGER documents_list_live
    AFTER UPDATE ON documents
    FOR EACH ROW
    WHEN (OLD.space IS DISTINCT FROM NEW.space
       OR OLD.path IS DISTINCT FROM NEW.path
       OR OLD.slug IS DISTINCT FROM NEW.slug
       OR OLD.title IS DISTINCT FROM NEW.title
       OR OLD.tags IS DISTINCT FROM NEW.tags
       OR OLD.status IS DISTINCT FROM NEW.status
       OR OLD.created_by IS DISTINCT FROM NEW.created_by
       OR OLD.deleted_at IS DISTINCT FROM NEW.deleted_at
       OR OLD.quarantined_at IS DISTINCT FROM NEW.quarantined_at)
    EXECUTE FUNCTION codna_live_document_list();

-- +goose Down
DROP TRIGGER documents_list_live ON documents;
DROP TRIGGER documents_list_live_insert ON documents;
DROP FUNCTION codna_live_document_list();
