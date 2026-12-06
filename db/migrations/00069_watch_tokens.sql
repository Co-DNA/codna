-- A watch token: a service token that reads how the instance is doing --
-- status and usage -- and can change nothing, for a monitor or a dashboard
-- that should not hold a credential able to transfer what a person owns.
-- +goose Up
ALTER TABLE service_tokens DROP CONSTRAINT service_tokens_scope_ck;
ALTER TABLE service_tokens ADD CONSTRAINT service_tokens_scope_ck
    CHECK (scope IN ('manage', 'watch') OR revoked_at IS NOT NULL);

-- +goose Down
UPDATE service_tokens SET revoked_at = now() WHERE scope = 'watch' AND revoked_at IS NULL;
ALTER TABLE service_tokens DROP CONSTRAINT service_tokens_scope_ck;
ALTER TABLE service_tokens ADD CONSTRAINT service_tokens_scope_ck
    CHECK (scope = 'manage' OR revoked_at IS NOT NULL);
