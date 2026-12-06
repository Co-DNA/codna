-- +goose Up
--
-- Break-glass without reading (docs/adr/0013): management can take a
-- document out of circulation -- every share removed, and no new one possible
-- -- without opening it. Its owner still sees it; nobody else does.
--
-- A quarantine is the grants moved aside rather than a rule the visibility
-- queries and the search filter would all have to learn: with the grants
-- gone, the existing machinery shows the document to its owner alone.
ALTER TABLE documents ADD COLUMN quarantined_at timestamptz;
CREATE INDEX documents_quarantined_idx ON documents (quarantined_at) WHERE quarantined_at IS NOT NULL;

-- One row per quarantine, kept after release so the history says what was
-- done and why. saved_grants is the sharing it took away, for release to
-- give back.
CREATE TABLE document_quarantines (
    id               uuid PRIMARY KEY,
    document_id      uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    reason           text NOT NULL,
    saved_grants     jsonb NOT NULL,
    quarantined_at   timestamptz NOT NULL DEFAULT now(),
    released_at      timestamptz,
    restored_sharing boolean
);
CREATE UNIQUE INDEX document_quarantines_active ON document_quarantines (document_id) WHERE released_at IS NULL;

-- +goose Down
-- Refused while anything is quarantined: dropping the column would put a
-- quarantined document back into circulation, unshared but re-sharable, with
-- the record of why gone.
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM documents WHERE quarantined_at IS NOT NULL) THEN
        RAISE EXCEPTION 'release every quarantined document before migrating down';
    END IF;
END $$;
-- +goose StatementEnd
DROP TABLE document_quarantines;
DROP INDEX documents_quarantined_idx;
ALTER TABLE documents DROP COLUMN quarantined_at;
