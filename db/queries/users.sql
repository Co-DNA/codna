-- CreateUser makes a person, with their password hash if they have one, in
-- one statement so an account never exists half-made. Management is the one
-- built-in row the migration makes; nothing creates another.
-- name: CreateUser :one
INSERT INTO users (id, email, name, password_hash)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- AdoptUserName takes a person's name from their identity provider, but only
-- over a placeholder: a person added without a name is named by their email,
-- and one an earlier sign-in named by the part before its @ (a Dex username)
-- is no better off. A name somebody chose is never overwritten. Conditional
-- here rather than in Go, so two sign-ins at once cannot undo a rename
-- between them.
-- name: AdoptUserName :one
UPDATE users SET name = $2
WHERE id = $1 AND (name = email OR name = split_part(email, '@', 1))
RETURNING *;

-- SetOwnName is a person naming themselves. People only: management has no
-- name to set.
-- name: SetOwnName :one
UPDATE users SET name = $2
WHERE id = $1 AND kind = 'person'
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- People only, here and in every lookup an outside value can reach: an email
-- typed into a share, a login, an identity provider's claim. Management is not
-- a person and must never be found as one.
-- name: GetUserByEmail :one
SELECT * FROM users WHERE lower(email) = lower(sqlc.arg(email)::text) AND kind = 'person';

-- name: ListUsers :many
SELECT * FROM users
WHERE kind = 'person'
  AND (sqlc.narg(active_only)::bool IS NOT TRUE OR is_active)
ORDER BY name
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- GroupIDsForUser feeds Actor.GroupIDs. Membership is expanded at
-- authentication time and never baked into the search index, so adding someone
-- to a group costs no reindexing.
--
-- Everyone is added here for every person rather than stored as a row per
-- person, so someone who joins later is in it from their first request.
-- name: GroupIDsForUser :many
SELECT gm.group_id FROM group_members gm WHERE gm.user_id = $1
UNION
SELECT g.id FROM groups g
WHERE g.kind = 'everyone'
  AND EXISTS (SELECT 1 FROM users u WHERE u.id = $1 AND u.kind = 'person')
ORDER BY 1;

-- name: CreateGroup :one
INSERT INTO groups (id, slug, name, description, created_by)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: AddGroupMember :exec
INSERT INTO group_members (group_id, user_id)
VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: GetGroup :one
SELECT * FROM groups WHERE id = $1;

-- name: GetGroupBySlug :one
SELECT * FROM groups WHERE slug = $1;

-- name: GroupMemberIDs :many
SELECT user_id FROM group_members WHERE group_id = $1;

-- UsersByIDs puts names to ids for display: revision authors, document
-- creators. Not gated: access lists and group rosters already show every
-- member's name and email, so this discloses nothing new.
-- name: UsersByIDs :many
SELECT id, email, name FROM users WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: SetPasswordHash :exec
UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1;

-- name: LinkIdentity :one
INSERT INTO identities (id, user_id, issuer, subject, email_at_link, last_seen_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (issuer, subject)
DO UPDATE SET last_seen_at = now()
RETURNING *;

-- GetUserByIdentity resolves an IdP subject to a CoDNA user.
-- Matching is on (issuer, subject) and never on email; see ADR 0012.
-- name: GetUserByIdentity :one
SELECT u.* FROM identities i
JOIN users u ON u.id = i.user_id
WHERE i.issuer = $1 AND i.subject = $2 AND u.kind = 'person';

-- name: TouchIdentity :exec
UPDATE identities SET last_seen_at = now() WHERE issuer = $1 AND subject = $2;

-- name: ListIdentities :many
SELECT * FROM identities WHERE user_id = $1 ORDER BY created_at;

-- Sessions are stored under a hash of the token, never the token itself, so a
-- database leak does not hand over live sessions.
-- name: CreateSession :one
INSERT INTO sessions (id, user_id, expires_at, user_agent)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetSession :one
SELECT s.*, u.email, u.name, u.is_active
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.id = $1 AND s.expires_at > now() AND u.kind = 'person';

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = $1;

-- name: DeleteUserSessions :execrows
DELETE FROM sessions WHERE user_id = $1;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= now();

-- Whether a user already has an identity at this issuer.
--
-- Guards the email-linking fallback: once an account is linked at an issuer, a
-- different subject presenting the same email must not attach to it. Email
-- addresses get reassigned; subjects do not. See ADR 0012.
-- name: HasIdentityAtIssuer :one
SELECT EXISTS (
    SELECT 1 FROM identities WHERE user_id = $1 AND issuer = $2
)::bool;

-- ListGroups carries the member count, because a group's size is the first
-- thing anyone wants when deciding whether to share with it. Everyone's is the
-- number of people who can sign in: it has no member rows to count.
-- name: ListGroups :many
SELECT g.*,
       (CASE WHEN g.kind = 'everyone'
             THEN (SELECT count(*) FROM users u WHERE u.kind = 'person' AND u.is_active)
             ELSE count(gm.user_id) END)::bigint AS member_count
FROM groups g
LEFT JOIN group_members gm ON gm.group_id = g.id
GROUP BY g.id
ORDER BY (g.kind = 'everyone') DESC, g.name;

-- name: UpdateGroup :one
UPDATE groups SET name = $2, description = $3 WHERE id = $1
RETURNING *;

-- name: DeleteGroup :exec
DELETE FROM groups WHERE id = $1;

-- name: RemoveGroupMember :execrows
DELETE FROM group_members WHERE group_id = $1 AND user_id = $2;

-- name: GroupMembers :many
SELECT u.*, gm.added_at
FROM group_members gm
JOIN users u ON u.id = gm.user_id
WHERE gm.group_id = $1 AND u.kind = 'person'
ORDER BY u.name;

-- KnownPeople is who a person can name when sharing, and only people they
-- could already learn about: everyone in a named group, whose members any
-- person may list (GroupMembers), and whoever they have shared with or been
-- shared with by, each of which they saw at the time. Everyone's members are
-- not listed, nor is management, anyone deactivated, or the person asking.
--
-- The shares a person made are found by who made them, not through the
-- documents they created: an editor shares too (adr/0020), and a page they
-- shared is somebody else's. access_events_granted_by_actor_idx serves it.
-- name: KnownPeople :many
WITH known AS (
    SELECT gm.user_id AS id
    FROM group_members gm
    JOIN groups g ON g.id = gm.group_id
    WHERE g.kind <> 'everyone'
    UNION
    SELECT ae.principal_id
    FROM access_events ae
    WHERE ae.actor_id = sqlc.arg(user_id)
      AND ae.principal_type = 'user'
      AND ae.action = 'granted'
    UNION
    SELECT ae.actor_id
    FROM access_events ae
    WHERE ae.principal_type = 'user'
      AND ae.principal_id = sqlc.arg(user_id)
      AND ae.action = 'granted'
)
SELECT u.id, u.email, u.name
FROM known k
JOIN users u ON u.id = k.id
WHERE u.kind = 'person'
  AND u.is_active
  AND u.id <> sqlc.arg(user_id)
ORDER BY u.name, u.email
LIMIT sqlc.arg(row_limit);

-- GroupsForUser is what a person sees of their own memberships, which is how
-- they understand why they can see what they can see. Everyone included, as
-- in GroupIDsForUser.
-- name: GroupsForUser :many
SELECT g.* FROM group_members gm
JOIN groups g ON g.id = gm.group_id
WHERE gm.user_id = $1
UNION
SELECT g.* FROM groups g
WHERE g.kind = 'everyone'
  AND EXISTS (SELECT 1 FROM users u WHERE u.id = $1 AND u.kind = 'person')
ORDER BY name;

-- A deleted group's grants go with it. Leaving orphaned rows behind would mean
-- a future group reusing the id inherits access nobody granted it.
-- name: DeleteGroupAccess :exec
DELETE FROM document_access
WHERE principal_type = 'group' AND principal_id = $1;

-- name: DocumentIDsSharedWithGroup :many
SELECT DISTINCT document_id FROM document_access
WHERE principal_type = 'group' AND principal_id = $1;

-- name: SetUserActive :one
UPDATE users SET is_active = $2, updated_at = now() WHERE id = $1
RETURNING *;
