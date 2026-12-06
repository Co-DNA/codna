-- +goose Up
--
-- Images and files belong to a page (docs/adr/0015). A page at
-- wiki:engineering/onboarding keeps its files in onboarding.files/ beside it,
-- and refers to one with an ordinary relative link,
-- ![diagram](onboarding.files/diagram.png). This table is what that folder
-- holds: one row per file, owned by one document, readable by whoever can
-- read the document. The bytes are in storage under storage_key, never
-- under the name.
--
-- A file never changes after upload. It is kept for as long as its page
-- exists, since any revision may show it; the one exception is a file no
-- revision has ever named, which maintenance collects after thirty days.
-- referenced_at is when maintenance first found it named, after which it
-- is never looked for again.
--
-- Additive: a new table the previous binary never reads.
SET LOCAL lock_timeout = '5s';

CREATE TABLE attachments (
    id            uuid PRIMARY KEY,
    -- Purging a page purges its files: maintenance collects their keys
    -- first and deletes the bytes after the rows are gone.
    document_id   uuid   NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    -- Its name in the page's folder of files: lowercase-slug stem and the
    -- extension of what the bytes are.
    name          text   NOT NULL,
    -- Sniffed from the bytes at upload, never taken from the client.
    mime_type     text   NOT NULL,
    byte_size     bigint NOT NULL,
    sha256        bytea  NOT NULL,
    storage_key   text   NOT NULL,
    created_by    uuid   REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    referenced_at timestamptz
);
CREATE UNIQUE INDEX attachments_name_key ON attachments (document_id, name);
CREATE INDEX attachments_sha_idx ON attachments (document_id, sha256);
-- What maintenance looks through: files not yet seen named.
CREATE INDEX attachments_unreferenced_idx ON attachments (created_at) WHERE referenced_at IS NULL;

-- +goose Down
-- The rows go; the bytes stay in storage, under files/, for a re-upgrade or
-- for someone to collect by hand.
DROP TABLE attachments;
