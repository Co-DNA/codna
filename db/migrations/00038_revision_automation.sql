-- +goose Up
--
-- Which automation wrote a version (docs/adr/0036). via says an automation
-- made it; this says which, so a dashboard can tell its readers what keeps
-- its numbers current, and its owner can run it again from the page.
--
-- Additive: a column the previous binary does not read.
SET LOCAL lock_timeout = '5s';

ALTER TABLE document_revisions
    ADD COLUMN automation_id uuid REFERENCES automations (id) ON DELETE SET NULL;
CREATE INDEX document_revisions_automation_idx ON document_revisions (document_id, version DESC)
    WHERE automation_id IS NOT NULL;

-- +goose Down
DROP INDEX document_revisions_automation_idx;
ALTER TABLE document_revisions DROP COLUMN automation_id;
