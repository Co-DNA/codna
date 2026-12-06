-- +goose Up
--
-- Teams recordings can come from two Microsoft tenants (docs/adr/0041): a
-- company whose people sit in two tenants registers an app in each. An
-- organiser belongs to the tenant they were found in, and their recordings
-- are downloaded with that tenant's app. Rows from before have no tenant: the
-- importer gives them the first tenant's ID on its next run.
ALTER TABLE teams_organisers ADD COLUMN tenant_id text;

-- +goose Down
ALTER TABLE teams_organisers DROP COLUMN tenant_id;
