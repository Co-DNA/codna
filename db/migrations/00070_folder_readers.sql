-- Who reads a folder, for its gaps (docs/adr/0058). A page only its maker
-- can read no longer makes them a reader of a folder other people keep
-- pages in: anyone could put one there and see what colleagues' AI tools
-- failed to find. A page counts when someone else made it and shared it
-- with them, when it is their own and shared with someone, or when it is
-- their own and the folder holds nobody else's.
-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION codna_sees_folder(actor uuid, groups uuid[], fspace text, fpath text) RETURNS boolean
LANGUAGE sql STABLE AS $$
    WITH there AS (
        SELECT d.id, d.created_by FROM documents d
        WHERE d.deleted_at IS NULL
          AND d.space::text = fspace
          AND (d.path = fpath OR d.path LIKE fpath || '/%')
    )
    SELECT EXISTS (
        SELECT 1 FROM there d
        WHERE d.id NOT IN (SELECT codna_hidden_documents(actor, groups))
          AND (
              (d.created_by IS DISTINCT FROM actor AND EXISTS (
                  SELECT 1 FROM document_access a
                  WHERE a.document_id = d.id
                    AND ((a.principal_type = 'user' AND a.principal_id = actor)
                      OR (a.principal_type = 'group' AND a.principal_id = ANY(groups)))
              ))
              OR (d.created_by = actor AND EXISTS (
                  SELECT 1 FROM document_access a
                  WHERE a.document_id = d.id
                    AND NOT (a.principal_type = 'user' AND a.principal_id = actor)
              ))
              OR (d.created_by = actor AND NOT EXISTS (
                  SELECT 1 FROM there o WHERE o.created_by IS DISTINCT FROM actor
              ))
          )
    )
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION codna_sees_folder(actor uuid, groups uuid[], fspace text, fpath text) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM documents d
        WHERE d.deleted_at IS NULL
          AND d.space::text = fspace
          AND (d.path = fpath OR d.path LIKE fpath || '/%')
          AND (
              d.created_by = actor
              OR EXISTS (
                  SELECT 1 FROM document_access a
                  WHERE a.document_id = d.id
                    AND ((a.principal_type = 'user' AND a.principal_id = actor)
                      OR (a.principal_type = 'group' AND a.principal_id = ANY(groups)))
              )
          )
          AND d.id NOT IN (SELECT codna_hidden_documents(actor, groups))
    )
$$;
-- +goose StatementEnd
