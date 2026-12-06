-- +goose Up
--
-- Imports: an export archive -- Notion, Confluence, a markdown folder, files
-- from Google Drive -- uploaded from the web and filed into raw as a folder of
-- pages (docs/ingestion.md, docs/adr/0016). The archive itself is an ordinary
-- ingestion, kept byte-for-byte; this records the job that reads it.
--
-- The job runs in the background, because a large export takes longer than a
-- request should wait and longer than the outbox's lease. A worker claims a
-- queued import under a row lock and holds it with a lease it renews while it
-- works, so a worker that dies leaves the import to be picked up again rather
-- than stuck.
--
-- Additive: two new tables the previous binary never reads.
SET LOCAL lock_timeout = '5s';

CREATE TABLE imports (
    id            uuid PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    -- The stored archive.
    ingestion_id  uuid NOT NULL REFERENCES ingestions (id) ON DELETE RESTRICT,
    -- notion, confluence, markdown or files: what the archive was read as.
    format        text NOT NULL,
    space         space NOT NULL DEFAULT 'raw',
    -- The folder the pages land in. An import into a folder an earlier import
    -- of theirs filled is a re-import, and updates those pages.
    path          text NOT NULL,
    status        text NOT NULL DEFAULT 'queued',
    -- Pages written so far, of how many: what the progress bar shows.
    done          integer NOT NULL DEFAULT 0,
    total         integer NOT NULL DEFAULT 0,
    -- What landed, what was skipped and why. Written when the import ends.
    report        jsonb NOT NULL DEFAULT '{}',
    error         text,
    attempts      integer NOT NULL DEFAULT 0,
    worker_id     text,
    lease_until   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    started_at    timestamptz,
    finished_at   timestamptz,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT imports_status_ck CHECK (status IN ('queued','running','done','failed'))
);
CREATE INDEX imports_user_idx ON imports (user_id, created_at DESC);
CREATE INDEX imports_folder_idx ON imports (user_id, space, path);
CREATE INDEX imports_pending_idx ON imports (created_at) WHERE status IN ('queued','running');

-- Which document each page of an import became, keyed by the page's identity
-- in its source: a Notion page id, a Confluence page id, a path in the
-- archive. A re-import finds its pages here, wherever they have been moved.
-- A row is written as each page is, so an import that restarts after a crash
-- finds the pages it already wrote rather than writing them twice.
CREATE TABLE import_pages (
    import_id    uuid NOT NULL REFERENCES imports (id) ON DELETE CASCADE,
    source_key   text NOT NULL,
    document_id  uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    PRIMARY KEY (import_id, source_key)
);
CREATE INDEX import_pages_document_idx ON import_pages (document_id);

-- +goose Down
DROP TABLE import_pages;
DROP TABLE imports;
