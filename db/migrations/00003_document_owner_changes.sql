-- +goose Up
--
-- Ownership moves when someone leaves: management hands a deactivated
-- person's documents to someone who stays (docs/adr/0013). documents.created_by
-- is the owner, and is rewritten; this table remembers what it was, so a
-- document's history still says who made it and who has it now.
CREATE TABLE document_owner_changes (
    id          uuid PRIMARY KEY,
    document_id uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    from_user   uuid REFERENCES users (id) ON DELETE SET NULL,
    to_user     uuid REFERENCES users (id) ON DELETE SET NULL,
    -- Every document one transfer moved shares its id.
    transfer_id uuid NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX document_owner_changes_document_idx ON document_owner_changes (document_id, created_at DESC);
CREATE INDEX document_owner_changes_transfer_idx ON document_owner_changes (transfer_id);

-- +goose Down
-- The owners stay as they are; only the record of who had them before goes.
DROP TABLE document_owner_changes;
