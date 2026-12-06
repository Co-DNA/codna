-- +goose Up
--
-- People make their own connections and share them for use (docs/adr/0025).
--
-- owner_id is whoever made it; NULL is the instance's, made by management, as
-- every connection was before. Names are unique per owner, so two people may
-- each have an "ads", and the instance's names stay unique among themselves.
--
-- connection_access lets the people and groups an owner names use a
-- connection: a script of theirs may name it. It grants nothing else; nobody
-- but the owner changes a connection, and nobody reads its secrets back.
--
-- Additive: a column the previous binary does not read, a table it does not
-- know, and the name unique per owner instead of across the instance. Until
-- someone makes a connection of their own, every name is still unique.
SET LOCAL lock_timeout = '5s';

ALTER TABLE connections ADD COLUMN owner_id uuid REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE connections DROP CONSTRAINT connections_name_key;
CREATE UNIQUE INDEX connections_instance_name_idx ON connections (name) WHERE owner_id IS NULL;
CREATE UNIQUE INDEX connections_owner_name_idx ON connections (owner_id, name) WHERE owner_id IS NOT NULL;

CREATE TABLE connection_access (
    connection_id  uuid           NOT NULL REFERENCES connections (id) ON DELETE CASCADE,
    principal_type principal_type NOT NULL,
    principal_id   uuid           NOT NULL,
    granted_by     uuid           NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at     timestamptz    NOT NULL DEFAULT now(),
    PRIMARY KEY (connection_id, principal_type, principal_id)
);
CREATE INDEX connection_access_principal_idx ON connection_access (principal_type, principal_id);

-- What people do to their connections is in management's audit too, made
-- through 'person' and naming them, so management can see who changed where an
-- instance's data may go.
ALTER TABLE management_audit DROP CONSTRAINT management_audit_via_ck;
ALTER TABLE management_audit ADD CONSTRAINT management_audit_via_ck CHECK (via IN ('token', 'cli', 'person'));

-- +goose Down
DELETE FROM management_audit WHERE via = 'person';
ALTER TABLE management_audit DROP CONSTRAINT management_audit_via_ck;
ALTER TABLE management_audit ADD CONSTRAINT management_audit_via_ck CHECK (via IN ('token', 'cli'));
DROP TABLE connection_access;
DELETE FROM connections WHERE owner_id IS NOT NULL;
DROP INDEX connections_owner_name_idx;
DROP INDEX connections_instance_name_idx;
ALTER TABLE connections ADD CONSTRAINT connections_name_key UNIQUE (name);
ALTER TABLE connections DROP COLUMN owner_id;
