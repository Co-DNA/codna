-- +goose Up
--
-- Live updates (internal/live): the pages a person has open hear that
-- something they can see, or something waiting on them, has changed, and ask
-- again. Postgres says so here, beside the rows, so every way a share or a
-- notification is made -- the API, MCP, an automation, the command line, a
-- quarantine -- is heard without any of them having to remember to.
--
-- The payload is what changed and for whom: "access user:<id>",
-- "inbox group:<id>". Never which document: a page that hears it asks the
-- API again, as its person, and the API decides what they may see.
--
-- Row-level, unlike events_notify, because the payload names the row's
-- principal. A bulk share still signals each principal once: Postgres drops
-- a notification identical to one already sent in the same transaction, and
-- a rolled-back transaction sends none.
--
-- Additive: functions and triggers only. The previous binary does not listen
-- on codna_live, and a notification nobody listens for costs nothing. Adding
-- a trigger locks its table briefly, but queues behind any long transaction
-- on it; better to fail and be retried than to stall every share behind it.
SET LOCAL lock_timeout = '5s';

-- A share given, changed or taken away: what its principal can see changed.
-- +goose StatementBegin
CREATE FUNCTION codna_live_access() RETURNS trigger AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        PERFORM pg_notify('codna_live', 'access ' || OLD.principal_type::text || ':' || OLD.principal_id::text);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        PERFORM pg_notify('codna_live', 'access ' || NEW.principal_type::text || ':' || NEW.principal_id::text);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER document_access_live
    AFTER INSERT OR UPDATE OR DELETE ON document_access
    FOR EACH ROW EXECUTE FUNCTION codna_live_access();

-- A notification raised, read, answered or dismissed: the badge and the
-- inbox of its recipient, in every tab they have open.
-- +goose StatementBegin
CREATE FUNCTION codna_live_notification() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_live', 'inbox user:' || NEW.recipient_id::text);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER notifications_live
    AFTER INSERT OR UPDATE OF status ON notifications
    FOR EACH ROW EXECUTE FUNCTION codna_live_notification();

-- A link proposed into a page, or decided on. It raises no notification, so
-- it is said here to whoever decides: the page's creator, and whoever it is
-- shared with for writing -- the people SuggestionsAwaitingDecision lists it
-- for.
-- +goose StatementBegin
CREATE FUNCTION codna_live_suggestion() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_live', 'inbox user:' || d.created_by::text)
       FROM documents d WHERE d.id = NEW.source_id;
    PERFORM pg_notify('codna_live', 'inbox ' || a.principal_type::text || ':' || a.principal_id::text)
       FROM document_access a WHERE a.document_id = NEW.source_id AND a.permission = 'write';
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER link_suggestions_live
    AFTER INSERT OR UPDATE OF status ON link_suggestions
    FOR EACH ROW EXECUTE FUNCTION codna_live_suggestion();

-- +goose Down
DROP TRIGGER link_suggestions_live ON link_suggestions;
DROP TRIGGER notifications_live ON notifications;
DROP TRIGGER document_access_live ON document_access;
DROP FUNCTION codna_live_suggestion();
DROP FUNCTION codna_live_notification();
DROP FUNCTION codna_live_access();
