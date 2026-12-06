-- +goose Up
--
-- No administrators: docs/adr/0013.
--
-- Nobody sees everything any more. Running the instance -- people, groups,
-- tokens, status -- is done by management, a built-in principal that every
-- manage token and the command line act as, and that can never read what the
-- instance holds.
--
-- This is the expand half. users.role stays and is no longer read, so the
-- previous binary keeps working while an upgrade swaps it out, and after a
-- rollback by image. A later migration drops it.

-- The management principal reserves the empty email: an identity-provider
-- token without an email is refused before any lookup by email, so nothing can
-- ever be linked to it.
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM users WHERE email = '') THEN
        RAISE EXCEPTION 'a user has an empty email, which the management principal reserves';
    END IF;
END $$;
-- +goose StatementEnd

-- A person, or management. Text with a CHECK rather than an enum, as the
-- header of 00001 explains.
ALTER TABLE users ADD COLUMN kind text NOT NULL DEFAULT 'person'
    CONSTRAINT users_kind_ck CHECK (kind IN ('person', 'management'));
CREATE UNIQUE INDEX users_one_management ON users (kind) WHERE kind = 'management';

-- role = 'admin' is for the previous binary only, which authorises a service
-- token by its owner's role. Nothing here reads it.
INSERT INTO users (id, email, name, role, kind)
VALUES ('00000000-0000-0000-0000-000000000001', '', 'Management', 'admin', 'management');

-- Every token is a manage token now, owned by management rather than by the
-- admin who issued it. Admin and read tokens acted as a person who could read
-- everything; there is no such person any more, so they are revoked.
UPDATE service_tokens SET revoked_at = now() WHERE scope <> 'manage' AND revoked_at IS NULL;
UPDATE service_tokens SET user_id = '00000000-0000-0000-0000-000000000001' WHERE scope = 'manage';
ALTER TABLE service_tokens DROP CONSTRAINT service_tokens_scope_check;
ALTER TABLE service_tokens ADD CONSTRAINT service_tokens_scope_ck
    CHECK (scope = 'manage' OR revoked_at IS NOT NULL);

-- Everyone: a built-in group every person is in, without a row per person.
-- Membership is added where a person's groups are read, so people who join
-- later are in it from their first request and nothing has to keep it up to
-- date.
ALTER TABLE groups ADD COLUMN kind text NOT NULL DEFAULT 'custom'
    CONSTRAINT groups_kind_ck CHECK (kind IN ('custom', 'everyone'));
CREATE UNIQUE INDEX groups_one_everyone ON groups (kind) WHERE kind = 'everyone';
UPDATE groups SET slug = 'everyone-' || left(replace(id::text, '-', ''), 8) WHERE slug = 'everyone';
INSERT INTO groups (id, slug, name, description, kind)
VALUES ('00000000-0000-0000-0000-000000000002', 'everyone', 'Everyone',
        'Every person here, including people who join later.', 'everyone');

-- Deleting a group deletes every grant made to it. The previous binary does
-- not know Everyone is special, so the database refuses for it.
-- +goose StatementBegin
CREATE FUNCTION codna_keep_everyone() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'the everyone group is built in and cannot be deleted';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
CREATE TRIGGER groups_keep_everyone BEFORE DELETE ON groups
    FOR EACH ROW WHEN (OLD.kind = 'everyone') EXECUTE FUNCTION codna_keep_everyone();

-- What management did, append-only, and never content: an action, through
-- what, and to whom. action has no CHECK on purpose -- an audit log must never
-- fail to record.
CREATE TABLE management_audit (
    id                 uuid PRIMARY KEY,
    action             text NOT NULL,
    via                text NOT NULL
        CONSTRAINT management_audit_via_ck CHECK (via IN ('token', 'cli')),
    token_id           uuid REFERENCES service_tokens (id) ON DELETE SET NULL,
    target_user_id     uuid REFERENCES users (id) ON DELETE SET NULL,
    target_group_id    uuid,
    target_document_id uuid,
    details            jsonb NOT NULL DEFAULT '{}',
    request_id         text,
    created_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX management_audit_created_idx ON management_audit (created_at DESC);
CREATE INDEX management_audit_user_idx ON management_audit (target_user_id, created_at DESC)
    WHERE target_user_id IS NOT NULL;
CREATE INDEX management_audit_document_idx ON management_audit (target_document_id, created_at DESC)
    WHERE target_document_id IS NOT NULL;

-- +goose Down
DROP TABLE management_audit;

DROP TRIGGER groups_keep_everyone ON groups;
DROP FUNCTION codna_keep_everyone();
DELETE FROM document_access
 WHERE principal_type = 'group' AND principal_id = '00000000-0000-0000-0000-000000000002';
DELETE FROM share_suggestion_decisions
 WHERE principal_type = 'group' AND principal_id = '00000000-0000-0000-0000-000000000002';
DELETE FROM groups WHERE id = '00000000-0000-0000-0000-000000000002';
DROP INDEX groups_one_everyone;
ALTER TABLE groups DROP COLUMN kind;

ALTER TABLE service_tokens DROP CONSTRAINT service_tokens_scope_ck;
ALTER TABLE service_tokens ADD CONSTRAINT service_tokens_scope_check
    CHECK (scope IN ('admin', 'read', 'manage'));
-- Manage tokens go back to the earliest active admin, as the code before this
-- expects. With no admin left, they go with the management row.
UPDATE service_tokens t SET user_id = a.id
  FROM (SELECT id FROM users
         WHERE kind = 'person' AND role = 'admin' AND is_active
         ORDER BY created_at LIMIT 1) a
 WHERE t.user_id = '00000000-0000-0000-0000-000000000001';
DELETE FROM users WHERE id = '00000000-0000-0000-0000-000000000001';
DROP INDEX users_one_management;
ALTER TABLE users DROP COLUMN kind;

-- Not restored: admin and read tokens revoked by Up (issue new ones), and a
-- group whose slug Up renamed from "everyone". Run `codna reindex` afterwards;
-- documents shared with Everyone lost that grant.
