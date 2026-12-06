-- +goose Up
--
-- Standing folder shares (docs/adr/0014): "share se/ with dana@example.com, write"
-- covers the owner's documents in that folder now and the ones they put there
-- later. Giving someone a folder used to mean sharing every page in it and
-- writing an automation per folder and recipient for the pages to come.
--
-- A folder share is a rule about the owner's own documents, because only an
-- owner can share a document: it never reaches anyone else's pages in the
-- same folder. It grants nothing by itself. Each document it reaches gets an
-- ordinary grant, with grant_reason 'folder', so search, the access list, and
-- revoking work on it as on any other.
--
-- Additive: a new table, and a reason the previous binary never writes and
-- reads as text.
SET LOCAL lock_timeout = '5s';

CREATE TABLE folder_shares (
    id             uuid PRIMARY KEY,
    owner_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    space          space NOT NULL,
    -- A folder and every folder beneath it; '' is the whole space.
    path           text NOT NULL,
    principal_type principal_type NOT NULL,
    principal_id   uuid NOT NULL,
    permission     permission NOT NULL DEFAULT 'read',
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX folder_shares_key
    ON folder_shares (owner_id, space, path, principal_type, principal_id);
CREATE INDEX folder_shares_principal_idx ON folder_shares (principal_type, principal_id);

ALTER TABLE document_access DROP CONSTRAINT document_access_reason_ck;
ALTER TABLE document_access ADD CONSTRAINT document_access_reason_ck CHECK (grant_reason IN
    ('direct','bulk_tag','link_suggestion','script','import','folder'));

-- +goose Down
-- A grant a folder share made stays a grant: it is recorded as a direct one,
-- which is what it is without the rule behind it.
UPDATE document_access SET grant_reason = 'direct' WHERE grant_reason = 'folder';
ALTER TABLE document_access DROP CONSTRAINT document_access_reason_ck;
ALTER TABLE document_access ADD CONSTRAINT document_access_reason_ck CHECK (grant_reason IN
    ('direct','bulk_tag','link_suggestion','script','import'));
DROP TABLE folder_shares;
