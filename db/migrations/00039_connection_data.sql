-- +goose Up
--
-- A page holding data an automation got through a connection is read only by
-- those who may see that connection's data (docs/adr/0038).
--
-- Additive: a column and tables the previous binary does not read, and a
-- function it does not call.
SET LOCAL lock_timeout = '5s';

-- A connection is shared to see its data, or to use it as well: a script of
-- theirs may name it. Every share made before was for use.
ALTER TABLE connection_access
    ADD COLUMN permission text NOT NULL DEFAULT 'use' CHECK (permission IN ('see', 'use'));

-- The connections whose data a page holds. A mark stays as long as the page:
-- its earlier versions hold the data still. owner_id is whose the connection
-- was when the mark was made, NULL for the instance's, so a removed connection
-- is still answered for: by its owner alone, or by every person for the
-- instance's.
CREATE TABLE document_sources (
    document_id   uuid        NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    connection_id uuid        REFERENCES connections (id) ON DELETE SET NULL,
    owner_id      uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE NULLS NOT DISTINCT (document_id, connection_id, owner_id)
);
CREATE INDEX document_sources_connection_idx ON document_sources (connection_id);

-- The connections whose data an automation may carry from one run to the
-- next, in its state: every page it writes is marked with them too. Cleared
-- with its state.
CREATE TABLE automation_sources (
    automation_id uuid        NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    connection_id uuid        REFERENCES connections (id) ON DELETE SET NULL,
    owner_id      uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE NULLS NOT DISTINCT (automation_id, connection_id, owner_id)
);

-- An ask's answer is written after its run, so the run's marks go with it:
-- the connections it had data from, and the pages it read.
ALTER TABLE model_asks
    ADD COLUMN sources      uuid[] NOT NULL DEFAULT '{}',
    ADD COLUMN source_pages uuid[] NOT NULL DEFAULT '{}';

-- The pages someone may not read for the data they hold: each holds data
-- from a connection that is not theirs, nor the instance's while they are a
-- person, nor shared with them or a group of theirs, to see or to use. groups
-- is every group they are in, Everyone included, as the queries that call it
-- pass it. A query asks once, `d.id NOT IN (SELECT codna_hidden_documents(…))`,
-- rather than once a row: the marked pages are few. internal/domain's
-- Source.Sees is the same rule.
-- +goose StatementBegin
CREATE FUNCTION codna_hidden_documents(actor uuid, groups uuid[]) RETURNS SETOF uuid
LANGUAGE sql STABLE AS $$
    SELECT DISTINCT s.document_id
    FROM document_sources s
    LEFT JOIN connections c ON c.id = s.connection_id
    WHERE NOT (
          CASE WHEN c.id IS NULL THEN s.owner_id ELSE c.owner_id END IS NOT DISTINCT FROM actor
          OR (CASE WHEN c.id IS NULL THEN s.owner_id ELSE c.owner_id END IS NULL
              AND EXISTS (SELECT 1 FROM users u WHERE u.id = actor AND u.kind = 'person'))
          OR EXISTS (
              SELECT 1 FROM connection_access a
              WHERE a.connection_id = c.id
                AND ((a.principal_type = 'user' AND a.principal_id = actor)
                  OR (a.principal_type = 'group' AND a.principal_id = ANY(groups)))))
$$;
-- +goose StatementEnd

-- A connection shared, its share changed or taken away: which pages its
-- principal sees changed, as with a page's own share (00007).
CREATE TRIGGER connection_access_live
    AFTER INSERT OR UPDATE OR DELETE ON connection_access
    FOR EACH ROW EXECUTE FUNCTION codna_live_access();

-- +goose Down
DROP TRIGGER connection_access_live ON connection_access;
DROP FUNCTION codna_hidden_documents(uuid, uuid[]);
ALTER TABLE model_asks DROP COLUMN source_pages, DROP COLUMN sources;
DROP TABLE automation_sources;
DROP TABLE document_sources;
ALTER TABLE connection_access DROP COLUMN permission;
