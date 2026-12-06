-- +goose Up
--
-- An outside service works as an app (docs/adr/0055).
--
-- A call may carry media links: the stand-ins its script's codna.mediaLink
-- gave, each the page whose recording it stands for and how long its link
-- lasts. The link is made when the call is made, and only a hash of its token
-- is kept, beside each use of it, for the run's record.
--
-- An import is a delivery too: a GET to a connection whose answer becomes a
-- recording. It says where the page goes (import), and once made, which page
-- and how many bytes. Its method is left empty, so a binary from before this
-- never takes it for a call. A worker takes one at a time (claimed_until, renewed
-- while it streams), and one to be tried again waits (next_try_at).
--
-- A recording's source may be 'import'.
--
-- Additive: columns and tables the previous binary does not read, and a wider
-- check.
SET LOCAL lock_timeout = '5s';

ALTER TABLE automation_deliveries ADD COLUMN media jsonb;
ALTER TABLE automation_deliveries ADD COLUMN import jsonb;
ALTER TABLE automation_deliveries ADD COLUMN document_id uuid REFERENCES documents (id) ON DELETE SET NULL;
ALTER TABLE automation_deliveries ADD COLUMN byte_size bigint;
ALTER TABLE automation_deliveries ADD COLUMN claimed_until timestamptz;
ALTER TABLE automation_deliveries ADD COLUMN next_try_at timestamptz;
CREATE INDEX automation_deliveries_imports_idx ON automation_deliveries (created_at)
    WHERE import IS NOT NULL AND status = 'queued';
-- How many an automation imported lately, for its daily limit.
CREATE INDEX automation_deliveries_imported_idx ON automation_deliveries (automation_id, created_at)
    WHERE import IS NOT NULL;
-- A page deleted for good clears the import that made it.
CREATE INDEX automation_deliveries_document_idx ON automation_deliveries (document_id)
    WHERE document_id IS NOT NULL;

CREATE TABLE media_links (
    id            uuid PRIMARY KEY,
    token_hash    bytea NOT NULL UNIQUE,
    document_id   uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    owner_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    automation_id uuid NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    run_id        uuid NOT NULL,
    delivery_id   uuid NOT NULL REFERENCES automation_deliveries (id) ON DELETE CASCADE,
    connection    text NOT NULL,
    expires_at    timestamptz NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX media_links_run_idx ON media_links (run_id);
CREATE INDEX media_links_created_idx ON media_links (created_at);

CREATE TABLE media_link_uses (
    id          uuid PRIMARY KEY,
    link_id     uuid NOT NULL REFERENCES media_links (id) ON DELETE CASCADE,
    at          timestamptz NOT NULL DEFAULT now(),
    range_asked text,
    status      integer NOT NULL,
    address     text
);
CREATE INDEX media_link_uses_link_idx ON media_link_uses (link_id, at DESC);

ALTER TABLE recordings DROP CONSTRAINT recordings_source_ck;
ALTER TABLE recordings ADD CONSTRAINT recordings_source_ck
    CHECK (source IN ('upload', 'browser', 'meeting', 'teams', 'import'));
-- An imported recording's connection, which its page says in every version.
ALTER TABLE recordings ADD COLUMN connection text;

-- +goose Down
ALTER TABLE recordings DROP COLUMN connection;
DELETE FROM recordings WHERE source = 'import';
ALTER TABLE recordings DROP CONSTRAINT recordings_source_ck;
ALTER TABLE recordings ADD CONSTRAINT recordings_source_ck
    CHECK (source IN ('upload', 'browser', 'meeting', 'teams'));
DROP TABLE media_link_uses;
DROP TABLE media_links;
DELETE FROM automation_deliveries WHERE import IS NOT NULL;
DROP INDEX automation_deliveries_document_idx;
DROP INDEX automation_deliveries_imported_idx;
DROP INDEX automation_deliveries_imports_idx;
ALTER TABLE automation_deliveries DROP COLUMN next_try_at;
ALTER TABLE automation_deliveries DROP COLUMN claimed_until;
ALTER TABLE automation_deliveries DROP COLUMN byte_size;
ALTER TABLE automation_deliveries DROP COLUMN document_id;
ALTER TABLE automation_deliveries DROP COLUMN import;
ALTER TABLE automation_deliveries DROP COLUMN media;
