-- Connections (docs/adr/0023, docs/adr/0025): where automations may post. The
-- instance's are made by management (owner_id NULL); people make their own and
-- share them for use. Scripts name them.

-- name: CreateConnection :one
INSERT INTO connections (
    id, owner_id, name, kind, url_sealed, host, header_name, header_sealed, description, example, enabled,
    address_hash
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, sqlc.narg(address_hash))
RETURNING *;

-- name: GetConnection :one
SELECT * FROM connections WHERE id = $1;

-- The instance's connection of a name.
-- name: GetConnectionByName :one
SELECT * FROM connections WHERE name = $1 AND owner_id IS NULL;

-- A person's own connection of a name.
-- name: GetOwnConnection :one
SELECT * FROM connections WHERE owner_id = sqlc.arg(owner_id) AND name = sqlc.arg(name);

-- Every connection, with whose it is: for management.
-- name: ListConnections :many
SELECT sqlc.embed(c), u.email AS owner_email, u.name AS owner_name, u.is_active AS owner_active
FROM connections c
LEFT JOIN users u ON u.id = c.owner_id
ORDER BY c.owner_id IS NOT NULL, u.email, c.name;

-- One connection, with whose it is.
-- name: GetConnectionWithOwner :one
SELECT sqlc.embed(c), u.email AS owner_email, u.name AS owner_name, u.is_active AS owner_active
FROM connections c
LEFT JOIN users u ON u.id = c.owner_id
WHERE c.id = $1;

-- What a person may use: their own, those shared with them or a group of
-- theirs (Everyone included) for use, and the instance's. A share to see its
-- data only (adr/0038) lets no script of theirs name it.
-- name: ConnectionsFor :many
SELECT sqlc.embed(c), u.email AS owner_email, u.name AS owner_name, u.is_active AS owner_active
FROM connections c
LEFT JOIN users u ON u.id = c.owner_id
WHERE c.owner_id IS NULL
   OR c.owner_id = sqlc.arg(user_id)
   OR EXISTS (
       SELECT 1 FROM connection_access a
       WHERE a.connection_id = c.id AND a.permission = 'use' AND (
           (a.principal_type = 'user' AND a.principal_id = sqlc.arg(user_id))
           OR (a.principal_type = 'group' AND (
               a.principal_id IN (SELECT gm.group_id FROM group_members gm WHERE gm.user_id = sqlc.arg(user_id))
               OR a.principal_id IN (SELECT g.id FROM groups g WHERE g.kind = 'everyone'))))
   )
ORDER BY c.owner_id IS NULL, c.owner_id = sqlc.arg(user_id) DESC, c.name, u.email;

-- name: OwnConnectionNames :many
SELECT name FROM connections WHERE owner_id = $1;

-- name: UpdateConnection :one
UPDATE connections SET
    url_sealed    = sqlc.arg(url_sealed),
    host          = sqlc.arg(host),
    header_name   = sqlc.narg(header_name),
    header_sealed = sqlc.narg(header_sealed),
    description   = sqlc.arg(description),
    example       = sqlc.arg(example),
    enabled       = sqlc.arg(enabled),
    updated_at    = now()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteConnection :exec
DELETE FROM connections WHERE id = $1;

-- A departed person's connections, for whoever takes them over: arriving
-- switched off, under a name free among the new owner's.
-- name: ConnectionsOwnedBy :many
SELECT * FROM connections WHERE owner_id = $1 ORDER BY name;

-- name: MoveConnection :exec
UPDATE connections SET owner_id = sqlc.arg(owner_id), name = sqlc.arg(name), enabled = false, updated_at = now()
WHERE id = sqlc.arg(id);

-- Who a connection is shared with: to see its data, or to use it as well
-- (adr/0038).

-- Shares it, or changes what a share allows. No row is touched when it was
-- shared so already.
-- name: GrantConnection :execrows
INSERT INTO connection_access (connection_id, principal_type, principal_id, granted_by, permission)
VALUES ($1, $2, $3, $4, sqlc.arg(permission))
ON CONFLICT (connection_id, principal_type, principal_id)
DO UPDATE SET permission = EXCLUDED.permission, granted_by = EXCLUDED.granted_by, created_at = now()
WHERE connection_access.permission <> EXCLUDED.permission;

-- Takes a share back, answering what it allowed; none when there was none.
-- name: RevokeConnection :many
DELETE FROM connection_access
WHERE connection_id = $1 AND principal_type = $2 AND principal_id = $3
RETURNING permission;

-- name: ConnectionAccess :many
SELECT a.connection_id, a.principal_type, a.principal_id, a.created_at, a.permission,
       coalesce(u.email, g.slug, '')::text AS label, coalesce(u.name, g.name, '')::text AS name,
       coalesce(g.kind = 'everyone', false)::boolean AS everyone
FROM connection_access a
LEFT JOIN users u ON a.principal_type = 'user' AND u.id = a.principal_id
LEFT JOIN groups g ON a.principal_type = 'group' AND g.id = a.principal_id
WHERE a.connection_id = ANY(sqlc.arg(connection_ids)::uuid[])
ORDER BY a.created_at;

-- The active people whose scripts a person's connection reaches: its owner,
-- those it is shared with for use, and the members of the groups it is shared
-- with so, Everyone being every person.
-- name: ConnectionUsers :many
SELECT u.id FROM users u
WHERE u.kind = 'person' AND u.is_active AND (
    u.id = (SELECT c.owner_id FROM connections c WHERE c.id = sqlc.arg(connection_id))
    OR EXISTS (
        SELECT 1 FROM connection_access a
        WHERE a.connection_id = sqlc.arg(connection_id) AND a.permission = 'use' AND (
            (a.principal_type = 'user' AND a.principal_id = u.id)
            OR (a.principal_type = 'group' AND (
                a.principal_id IN (SELECT gm.group_id FROM group_members gm WHERE gm.user_id = u.id)
                OR a.principal_id IN (SELECT g.id FROM groups g WHERE g.kind = 'everyone'))))
    )
)
ORDER BY u.id;

-- The three capabilities an instance switches on, kept in settings as
-- automations.<name> = 'on'. Absent is off.
-- name: SetSetting :exec
INSERT INTO settings (key, value) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now();

-- name: SettingsWithPrefix :many
SELECT key, value FROM settings WHERE key LIKE sqlc.arg(prefix)::text || '%';

-- Deliveries: one post a run made, carried out by the outbox after commit.

-- name: CreateDelivery :exec
INSERT INTO automation_deliveries (
    id, automation_id, run_id, action_index, connection_id, connection, payload
) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: GetDelivery :one
SELECT * FROM automation_deliveries WHERE id = $1;

-- name: FinishDelivery :exec
UPDATE automation_deliveries SET
    status = sqlc.arg(status), attempts = sqlc.arg(attempts),
    last_error = sqlc.narg(last_error), link = sqlc.narg(link), finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'queued';

-- name: DeliveryAttemptFailed :exec
UPDATE automation_deliveries SET attempts = sqlc.arg(attempts), last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id) AND status = 'queued';

-- A call to an API (adr/0028): a delivery with what it was asked to do, and
-- the media links it carries (adr/0055).
-- name: CreateCall :exec
INSERT INTO automation_deliveries (
    id, automation_id, run_id, action_index, connection_id, connection, payload, method, path, headers, form,
    then_value, then_step, media
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, sqlc.narg(then_value), sqlc.narg(then_step), sqlc.narg(media));

-- The run a call's answer started (adr/0030), or why none did.
-- name: SetCallNext :exec
UPDATE automation_deliveries SET next_run_id = sqlc.narg(next_run_id), then_note = sqlc.narg(then_note)
WHERE id = sqlc.arg(id);

-- A run's calls to one connection, in the order its script made them.
-- name: CallsForRun :many
SELECT * FROM automation_deliveries
WHERE run_id = sqlc.arg(run_id) AND connection_id = sqlc.arg(connection_id) AND method IS NOT NULL
  AND import IS NULL
ORDER BY action_index;

-- name: FinishCall :exec
UPDATE automation_deliveries SET
    status = sqlc.arg(status), attempts = sqlc.arg(attempts), last_error = sqlc.narg(last_error),
    answer_status = sqlc.narg(answer_status), answer = sqlc.narg(answer), took_ms = sqlc.narg(took_ms),
    finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'queued';

-- What APIs answered is kept 30 days, as what sources answered is.
-- name: ClearCallAnswersBefore :execrows
UPDATE automation_deliveries SET answer = NULL
WHERE answer IS NOT NULL AND created_at < $1;

-- The methods scripts may send an http connection, and its plain headers.
-- name: SetConnectionCalls :exec
UPDATE connections SET methods = sqlc.arg(methods), plain_headers = sqlc.arg(plain_headers), updated_at = now()
WHERE id = sqlc.arg(id);

-- name: DeliveriesForRuns :many
SELECT * FROM automation_deliveries WHERE run_id = ANY(sqlc.arg(run_ids)::uuid[]);

-- How each connection's posts went: counts since a time, and when its last
-- post landed and its last failed, and why, whenever they were. Never what
-- was posted.
-- name: ConnectionHealth :many
SELECT c.id,
       w.delivered::int AS delivered,
       w.failed::int AS failed,
       w.queued::int AS queued,
       ld.finished_at AS last_delivered_at,
       lf.finished_at AS last_failed_at,
       lf.last_error AS last_failure
FROM connections c
CROSS JOIN LATERAL (
    SELECT count(*) FILTER (WHERE d.status = 'delivered') AS delivered,
           count(*) FILTER (WHERE d.status = 'failed') AS failed,
           count(*) FILTER (WHERE d.status = 'queued') AS queued
    FROM automation_deliveries d
    WHERE d.connection_id = c.id AND d.created_at >= sqlc.arg(since)
) w
LEFT JOIN LATERAL (
    SELECT d.finished_at FROM automation_deliveries d
    WHERE d.connection_id = c.id AND d.status = 'delivered'
    ORDER BY d.created_at DESC LIMIT 1
) ld ON true
LEFT JOIN LATERAL (
    SELECT d.finished_at, d.last_error FROM automation_deliveries d
    WHERE d.connection_id = c.id AND d.status = 'failed'
    ORDER BY d.created_at DESC LIMIT 1
) lf ON true;

-- What uses a connection: the automations whose script names it in quotes,
-- or that posted to it since a time (a script may build the name), and whose
-- they are. Never what they are called or say. For a person's connection,
-- only the automations of people who may use it: another's "ads" is not it.
-- name: AutomationsUsingConnection :many
SELECT a.enabled, u.id AS owner_id, u.name AS owner_name, u.email AS owner_email
FROM automations a
JOIN users u ON u.id = a.owner_id
WHERE (sqlc.narg(users)::uuid[] IS NULL OR a.owner_id = ANY(sqlc.narg(users)::uuid[]))
  AND (a.script ~ sqlc.arg(pattern)::text
   OR a.connection_id = sqlc.arg(connection_id)::uuid
   OR EXISTS (
       SELECT 1 FROM automation_deliveries d
       WHERE d.automation_id = a.id AND d.connection_id = sqlc.arg(connection_id)::uuid
         AND d.created_at >= sqlc.arg(since)
   ))
ORDER BY u.name, u.id;

/* ------------------------------------------------------------- incoming -- */

-- The incoming connection an address leads to (docs/adr/0027), by the hash of
-- its secret part, with whether its owner is still here.
-- name: GetIncomingConnection :one
SELECT sqlc.embed(c), u.is_active AS owner_active
FROM connections c
LEFT JOIN users u ON u.id = c.owner_id
WHERE c.address_hash = $1 AND c.kind = 'incoming';

-- The signature an incoming connection checks, or none (adr/0027).
-- name: SetConnectionSignature :exec
UPDATE connections SET
    signature        = sqlc.narg(signature),
    signature_header = sqlc.narg(signature_header),
    signature_sealed = sqlc.narg(signature_sealed),
    updated_at       = now()
WHERE id = sqlc.arg(id);

-- A new address: the old one stops at once.
-- name: SetConnectionAddress :exec
UPDATE connections SET url_sealed = $2, address_hash = $3, updated_at = now() WHERE id = $1;

-- A request kept, or nothing when the same delivery came before: a retry.
-- name: CreateIncomingRequest :execrows
INSERT INTO incoming_requests (
    id, connection_id, status, method, content_type, remote, query, headers, body, delivery_id, reason
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, sqlc.narg(delivery_id), $10)
ON CONFLICT (connection_id, delivery_id) WHERE delivery_id IS NOT NULL DO NOTHING;

-- name: GetIncomingRequest :one
SELECT * FROM incoming_requests WHERE id = $1;

-- The latest a connection was sent, with how many runs each started.
-- name: LatestIncomingRequests :many
SELECT sqlc.embed(r),
       (SELECT count(*) FROM automation_runs ar WHERE ar.event_id = r.id)::int AS runs
FROM incoming_requests r
WHERE r.connection_id = $1
ORDER BY r.received_at DESC
LIMIT $2;

-- The latest request a connection took, the one an automation is tried on.
-- name: LatestTakenRequest :one
SELECT * FROM incoming_requests
WHERE connection_id = $1 AND status = 202
ORDER BY received_at DESC
LIMIT 1;

-- How many requests each incoming connection took and refused since a time,
-- and when it last took one. Never what they said.
-- name: IncomingHealth :many
SELECT c.id AS connection_id,
       w.received::int AS received,
       w.refused::int AS refused,
       lr.received_at AS last_received_at
FROM connections c
CROSS JOIN LATERAL (
    SELECT count(*) FILTER (WHERE r.status = 202) AS received,
           count(*) FILTER (WHERE r.status <> 202) AS refused
    FROM incoming_requests r
    WHERE r.connection_id = c.id AND r.received_at >= sqlc.arg(since)
) w
CROSS JOIN LATERAL (
    SELECT max(r.received_at) AS received_at FROM incoming_requests r
    WHERE r.connection_id = c.id AND r.status = 202
) lr
WHERE c.kind = 'incoming';

-- name: PruneIncomingRequests :execrows
DELETE FROM incoming_requests WHERE received_at < $1;

/* --------------------------------------------- signing in with OAuth (0032) -- */

-- name: CreateOAuthApp :one
INSERT INTO oauth_apps (id, name, provider, client_id, secret_sealed, tenant, authorize_url, token_url, revoke_url, scopes)
VALUES ($1, $2, $3, $4, $5, sqlc.narg(tenant), $6, $7, sqlc.narg(revoke_url), $8)
RETURNING *;

-- name: UpdateOAuthApp :one
UPDATE oauth_apps SET client_id = $2, secret_sealed = $3, tenant = sqlc.narg(tenant), authorize_url = $4,
    token_url = $5, revoke_url = sqlc.narg(revoke_url), scopes = $6, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: GetOAuthApp :one
SELECT * FROM oauth_apps WHERE id = $1;

-- name: GetOAuthAppByName :one
SELECT * FROM oauth_apps WHERE name = $1;

-- name: ListOAuthApps :many
SELECT * FROM oauth_apps ORDER BY name;

-- name: DeleteOAuthApp :exec
DELETE FROM oauth_apps WHERE id = $1;

-- How many connections sign in through an app, before it is removed.
-- name: OAuthAppUses :one
SELECT count(*)::int FROM connections WHERE oauth_app_id = $1;

-- A connection that signs in through an app, and the scopes it asks for.
-- name: SetConnectionOAuth :exec
UPDATE connections SET oauth_app_id = $2, oauth_scopes = $3,
    needs_signin = sqlc.narg(needs_signin), updated_at = now()
WHERE id = $1;

-- What signing in gave a connection: its access token (as its header), its
-- refresh token, when the access token expires, and whose account it is.
-- name: SetConnectionTokens :exec
UPDATE connections SET header_name = 'Authorization', header_sealed = sqlc.arg(header_sealed),
    refresh_sealed = COALESCE(sqlc.narg(refresh_sealed), refresh_sealed),
    access_expires_at = sqlc.arg(access_expires_at),
    oauth_account = COALESCE(sqlc.narg(oauth_account), oauth_account),
    needs_signin = NULL, updated_at = now()
WHERE id = sqlc.arg(id);

-- name: SetNeedsSignin :exec
UPDATE connections SET needs_signin = $2, updated_at = now() WHERE id = $1;

-- Taken under a lock, so two reads at once refresh once.
-- name: LockConnection :one
SELECT * FROM connections WHERE id = $1 FOR UPDATE;

-- name: CreateOAuthSignin :exec
INSERT INTO oauth_signins (state, connection_id, person_id, verifier_sealed) VALUES ($1, $2, $3, $4);

-- A sign-in's state is used once, within ten minutes.
-- name: TakeOAuthSignin :one
DELETE FROM oauth_signins WHERE state = $1 AND created_at > now() - interval '10 minutes'
RETURNING *;

-- name: PruneOAuthSignins :execrows
DELETE FROM oauth_signins WHERE created_at < now() - interval '10 minutes';

-- Its tokens go with the app: what it signed in as stays, to say so.
-- name: AppRemovedFromConnections :exec
UPDATE connections SET needs_signin = 'the app it signed in through was removed', header_name = NULL, header_sealed = NULL,
  refresh_sealed = NULL, access_expires_at = NULL, updated_at = now()
WHERE oauth_app_id = $1;

-- An app whose token address moved to another host: the tokens its
-- connections hold were given by the old one, and are not sent to the new.
-- name: AppMovedFromConnections :execrows
UPDATE connections SET needs_signin = 'the app it signed in through now signs in somewhere else', header_name = NULL, header_sealed = NULL,
  refresh_sealed = NULL, access_expires_at = NULL, updated_at = now()
WHERE oauth_app_id = $1;

-- An import (adr/0055): a GET whose answer becomes a recording, with where
-- its page goes.
-- name: CreateMediaImport :exec
INSERT INTO automation_deliveries (
    id, automation_id, run_id, action_index, connection_id, connection, payload, method, path, import,
    then_value, then_step
) VALUES (
    sqlc.arg(id), sqlc.arg(automation_id), sqlc.arg(run_id), sqlc.arg(action_index), sqlc.arg(connection_id),
    sqlc.arg(connection), 'null', NULL, sqlc.arg(path), sqlc.arg(import), sqlc.narg(then_value), sqlc.narg(then_step)
);

-- How many imports an automation asked for since a time, for its daily limit.
-- name: ImportsSince :one
SELECT count(*)::int FROM automation_deliveries
WHERE automation_id = sqlc.arg(automation_id) AND import IS NOT NULL AND created_at >= sqlc.arg(since);

-- The page an import made, kept the moment it is made: an import taken
-- again after that only finishes, and makes no second page.
-- name: MediaImportFiled :exec
UPDATE automation_deliveries SET document_id = sqlc.arg(document_id), byte_size = sqlc.arg(byte_size)
WHERE id = sqlc.arg(id) AND status = 'queued';

-- The import a worker takes next: the oldest waiting whose time has come and
-- that no living worker holds. Held for the lease, which the worker renews
-- while the file streams in; one whose worker died is taken again once its
-- lease has run out.
-- name: ClaimMediaImport :one
UPDATE automation_deliveries SET claimed_until = now() + sqlc.arg(lease)::interval, attempts = attempts + 1
WHERE id = (
    SELECT d.id FROM automation_deliveries d
    WHERE d.import IS NOT NULL AND d.status = 'queued'
      AND (d.claimed_until IS NULL OR d.claimed_until < now())
      AND (d.next_try_at IS NULL OR d.next_try_at <= now())
    ORDER BY d.created_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: RenewMediaImport :exec
UPDATE automation_deliveries SET claimed_until = now() + sqlc.arg(lease)::interval
WHERE id = sqlc.arg(id) AND status = 'queued';

-- An import to be tried again later, saying why it was not made now.
-- name: MediaImportLater :exec
UPDATE automation_deliveries SET
    claimed_until = NULL, next_try_at = now() + sqlc.arg(wait)::interval, last_error = sqlc.arg(last_error),
    answer_status = sqlc.narg(answer_status)
WHERE id = sqlc.arg(id) AND status = 'queued';

-- name: FinishMediaImport :exec
UPDATE automation_deliveries SET
    status = sqlc.arg(status), last_error = sqlc.narg(last_error), answer_status = sqlc.narg(answer_status),
    took_ms = sqlc.narg(took_ms), document_id = sqlc.narg(document_id), byte_size = sqlc.narg(byte_size),
    claimed_until = NULL, finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'queued';

-- A link a call carries to a recording (adr/0055), made as the call is.
-- name: CreateMediaLink :exec
INSERT INTO media_links (id, token_hash, document_id, owner_id, automation_id, run_id, delivery_id, connection, expires_at)
SELECT sqlc.arg(id), sqlc.arg(token_hash), sqlc.arg(document_id), a.owner_id, a.id, sqlc.arg(run_id),
       sqlc.arg(delivery_id), sqlc.arg(connection), sqlc.arg(expires_at)
FROM automations a WHERE a.id = sqlc.arg(automation_id);

-- name: MediaLinkByHash :one
SELECT * FROM media_links WHERE token_hash = $1;

-- A use is kept as it arrives, status 0, and its answer once given: a client
-- that hangs up mid-file is still on the record.
-- name: AddMediaLinkUse :exec
INSERT INTO media_link_uses (id, link_id, range_asked, status, address)
VALUES (sqlc.arg(id), sqlc.arg(link_id), sqlc.narg(range_asked), sqlc.arg(status), sqlc.narg(address));

-- name: AnsweredMediaLinkUse :exec
UPDATE media_link_uses SET status = sqlc.arg(status) WHERE id = sqlc.arg(id);

-- The links a run's calls carried, with the page each was to, how often each
-- was used, and its latest uses.
-- name: MediaLinksForRuns :many
SELECT l.id, l.run_id, l.delivery_id, l.connection, l.expires_at, l.created_at,
       l.document_id, d.space AS doc_space, d.path AS doc_path, d.slug AS doc_slug,
       (SELECT count(*) FROM media_link_uses u WHERE u.link_id = l.id)::int AS uses,
       coalesce((SELECT jsonb_agg(jsonb_build_object('at', u.at, 'range', u.range_asked, 'status', u.status, 'address', u.address) ORDER BY u.at DESC)
                 FROM (SELECT * FROM media_link_uses u WHERE u.link_id = l.id ORDER BY u.at DESC LIMIT 20) u), '[]')::jsonb AS latest
FROM media_links l
LEFT JOIN documents d ON d.id = l.document_id
WHERE l.run_id = ANY(sqlc.arg(run_ids)::uuid[])
ORDER BY l.created_at;

-- Links and their uses go after 30 days, as the rest of a run's record does.
-- name: PruneMediaLinks :execrows
DELETE FROM media_links WHERE created_at < $1;
