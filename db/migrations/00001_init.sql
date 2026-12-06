-- +goose Up
--
-- Until 2026-10-06 the schema was maintained as this single migration and
-- amended in place, rather than accumulating corrective migrations for a shape
-- that had never existed anywhere. Since then a production instance holds real
-- data on it, so this file is frozen: every change is a new migration after it.

-- Enums are used where the set of values is closed by design. Sets expected to
-- grow (event_type, notification_type, grant_reason) are text with a CHECK, so
-- adding a value is a one-line migration rather than an ALTER TYPE that cannot
-- be rolled back cleanly.
CREATE TYPE space           AS ENUM ('raw', 'wiki', 'output');
CREATE TYPE user_role       AS ENUM ('admin', 'member');
CREATE TYPE permission      AS ENUM ('read', 'write');
CREATE TYPE principal_type  AS ENUM ('user', 'group');
CREATE TYPE document_status AS ENUM ('draft', 'active', 'archived');
CREATE TYPE link_state      AS ENUM ('resolved', 'stale_text', 'pending', 'broken');
CREATE TYPE decision_status AS ENUM ('pending', 'accepted', 'rejected');
CREATE TYPE automation_kind AS ENUM ('event', 'schedule');
CREATE TYPE run_status      AS ENUM ('ok', 'failed', 'timeout', 'rejected');

-- ---------------------------------------------------------------- identity --

CREATE TABLE users (
    id         uuid PRIMARY KEY,
    email      text        NOT NULL,
    name       text        NOT NULL,
    role       user_role   NOT NULL DEFAULT 'member',
    is_active  boolean     NOT NULL DEFAULT true,
    -- argon2id. Nullable: accounts that authenticate only through an identity
    -- provider never have one, which is also what makes moving a deployment to
    -- SSO a configuration change rather than a migration.
    password_hash text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
-- lower(email) rather than the citext extension: identical behaviour here, one
-- less extension for a self-hoster to install.
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

-- Web UI sessions.
--
-- The primary key is a SHA-256 of the session token, never the token itself,
-- so a database leak yields no usable sessions. SHA-256 rather than argon2 is
-- correct here: the token is 32 random bytes, so there is no low-entropy
-- secret an attacker could grind against.
CREATE TABLE sessions (
    id         text PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    user_agent text,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expiry_idx ON sessions (expires_at);

-- Service tokens: long-lived credentials for operators and their tooling --
-- a provisioner, a backup job, a monitoring console. They act as the admin
-- who created them and are accepted by the REST API only, never by /mcp,
-- which stays on identity-provider tokens (docs/adr/0012).
--
-- Stored as a SHA-256 of the token, for the same reason sessions are. The
-- prefix is the first few characters of the plaintext, kept so a person can
-- tell their tokens apart in a list without any of them being shown again.
CREATE TABLE service_tokens (
    id           uuid PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         text NOT NULL,
    token_hash   text NOT NULL UNIQUE,
    prefix       text NOT NULL,
    scope        text NOT NULL CHECK (scope IN ('admin', 'read', 'manage')),
    expires_at   timestamptz,
    last_used_at timestamptz,
    revoked_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX service_tokens_user_idx ON service_tokens (user_id);

-- An identity provider subject mapped to a Codna user.
--
-- Keyed on (issuer, subject), never on email. IdP addresses are mutable and
-- get reassigned: give a departed employee's address to a new hire and
-- email-matching would hand the newcomer every document the previous holder
-- owned. The subject claim is stable for the lifetime of the account.
CREATE TABLE identities (
    id            uuid PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    issuer        text NOT NULL,
    subject       text NOT NULL,
    -- The address at link time, kept for audit. Never used for matching.
    email_at_link text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_seen_at  timestamptz
);
CREATE UNIQUE INDEX identities_issuer_subject_key ON identities (issuer, subject);
CREATE INDEX identities_user_idx ON identities (user_id);

CREATE TABLE groups (
    id          uuid PRIMARY KEY,
    slug        text NOT NULL,
    name        text NOT NULL,
    description text,
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX groups_slug_key ON groups (slug);

CREATE TABLE group_members (
    group_id uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users (id)  ON DELETE CASCADE,
    added_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_members_user_idx ON group_members (user_id);

-- --------------------------------------------------------------- documents --

CREATE TABLE documents (
    id                  uuid PRIMARY KEY,
    space               space           NOT NULL,
    path                text            NOT NULL DEFAULT '',
    slug                text            NOT NULL,
    title               text            NOT NULL,
    content             text            NOT NULL DEFAULT '',
    frontmatter_extra   jsonb           NOT NULL DEFAULT '{}',
    tags                text[]          NOT NULL DEFAULT '{}',
    status              document_status NOT NULL DEFAULT 'active',
    version             integer         NOT NULL DEFAULT 1,
    content_hash        bytea           NOT NULL,
    created_by          uuid            NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    updated_by          uuid            REFERENCES users (id) ON DELETE SET NULL,
    source_ingestion_id uuid,
    created_at          timestamptz     NOT NULL DEFAULT now(),
    updated_at          timestamptz     NOT NULL DEFAULT now(),
    deleted_at          timestamptz,
    purge_after         timestamptz
);
-- Partial, so a tombstone does not block a new document taking its address.
CREATE UNIQUE INDEX documents_address_key
    ON documents (space, path, slug) WHERE deleted_at IS NULL;
CREATE INDEX documents_space_status_idx ON documents (space, status) WHERE deleted_at IS NULL;
CREATE INDEX documents_created_by_idx   ON documents (created_by);
CREATE INDEX documents_updated_at_idx   ON documents (updated_at DESC);
CREATE INDEX documents_tags_idx         ON documents USING gin (tags);
CREATE INDEX documents_purge_idx        ON documents (purge_after) WHERE deleted_at IS NOT NULL;
-- Folder listings and the sidebar tree filter on (space, path) with
-- LIKE 'folder/%'; text_pattern_ops is what lets that use a btree.
CREATE INDEX documents_space_path_idx    ON documents (space, path text_pattern_ops) WHERE deleted_at IS NULL;

CREATE TABLE document_revisions (
    id                uuid PRIMARY KEY,
    document_id       uuid    NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    version           integer NOT NULL,
    title             text    NOT NULL,
    path              text    NOT NULL,
    slug              text    NOT NULL,
    content           text    NOT NULL,
    tags              text[]  NOT NULL DEFAULT '{}',
    frontmatter_extra jsonb   NOT NULL DEFAULT '{}',
    change_kind       text    NOT NULL,
    change_summary    text,
    author_id         uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT document_revisions_kind_ck CHECK (change_kind IN
        ('create','content','move','rename','tags','status','restore','delete'))
);
CREATE UNIQUE INDEX document_revisions_version_key ON document_revisions (document_id, version);
CREATE INDEX document_revisions_doc_idx ON document_revisions (document_id, version DESC);

CREATE TABLE document_path_history (
    id          uuid PRIMARY KEY,
    document_id uuid  NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    space       space NOT NULL,
    path        text  NOT NULL,
    slug        text  NOT NULL,
    valid_from  timestamptz NOT NULL,
    valid_to    timestamptz NOT NULL DEFAULT now(),
    revision_id uuid REFERENCES document_revisions (id) ON DELETE SET NULL
);
CREATE INDEX document_path_history_addr_idx ON document_path_history (space, path, slug);
CREATE INDEX document_path_history_doc_idx  ON document_path_history (document_id);

-- -------------------------------------------------------------- link graph --

CREATE TABLE document_links (
    id                  uuid PRIMARY KEY,
    source_id           uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    target_id           uuid REFERENCES documents (id) ON DELETE SET NULL,
    href_as_written     text NOT NULL,
    resolved_address    text,
    link_text           text,
    occurrence_count    integer NOT NULL DEFAULT 1,
    state               link_state NOT NULL,
    first_seen_revision uuid REFERENCES document_revisions (id) ON DELETE SET NULL,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX document_links_edge_key ON document_links (source_id, href_as_written);
CREATE INDEX document_links_target_idx ON document_links (target_id) WHERE target_id IS NOT NULL;
CREATE INDEX document_links_state_idx  ON document_links (state) WHERE state <> 'resolved';

CREATE TABLE link_suggestions (
    id           uuid PRIMARY KEY,
    source_id    uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    target_id    uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    reason       text NOT NULL,
    score        real,
    rationale    text,
    suggested_by uuid REFERENCES users (id) ON DELETE SET NULL,
    status       decision_status NOT NULL DEFAULT 'pending',
    decided_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    decided_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT link_suggestions_reason_ck CHECK (reason IN
        ('vector_similar','tag_overlap','co_citation','agent_proposed')),
    CONSTRAINT link_suggestions_no_self CHECK (source_id <> target_id)
);
-- Unique on the pair is what makes a rejection durable: without it an agent
-- re-proposes the same link forever and users learn to ignore suggestions.
CREATE UNIQUE INDEX link_suggestions_pair_key ON link_suggestions (source_id, target_id);
CREATE INDEX link_suggestions_pending_idx ON link_suggestions (source_id) WHERE status = 'pending';

-- ------------------------------------------------------------------ access --

CREATE TABLE document_access (
    id             uuid PRIMARY KEY,
    document_id    uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    principal_type principal_type NOT NULL,
    principal_id   uuid NOT NULL,
    permission     permission NOT NULL DEFAULT 'read',
    granted_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    grant_reason   text NOT NULL DEFAULT 'direct',
    batch_id       uuid,
    created_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT document_access_reason_ck CHECK (grant_reason IN
        ('direct','bulk_tag','link_suggestion','script','import'))
);
CREATE UNIQUE INDEX document_access_key
    ON document_access (document_id, principal_type, principal_id);
CREATE INDEX document_access_principal_idx ON document_access (principal_type, principal_id);
CREATE INDEX document_access_batch_idx ON document_access (batch_id) WHERE batch_id IS NOT NULL;

-- Append-only. document_access is current state and cannot answer "what was I
-- given access to recently?" -- a re-grant overwrites, a revoke leaves nothing.
CREATE TABLE access_events (
    id             uuid PRIMARY KEY,
    document_id    uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    principal_type principal_type NOT NULL,
    principal_id   uuid NOT NULL,
    permission     permission,
    action         text NOT NULL,
    actor_id       uuid REFERENCES users (id) ON DELETE SET NULL,
    grant_reason   text,
    batch_id       uuid,
    created_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT access_events_action_ck CHECK (action IN ('granted','revoked','permission_changed'))
);
CREATE INDEX access_events_principal_idx
    ON access_events (principal_type, principal_id, created_at DESC);
CREATE INDEX access_events_document_idx ON access_events (document_id, created_at DESC);

CREATE TABLE share_suggestion_decisions (
    id             uuid PRIMARY KEY,
    document_id    uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    principal_type principal_type NOT NULL,
    principal_id   uuid NOT NULL,
    decided_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    status         decision_status NOT NULL DEFAULT 'rejected',
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX share_suggestion_decisions_key
    ON share_suggestion_decisions (document_id, principal_type, principal_id);

-- ------------------------------------------------------------- automations --

CREATE TABLE automations (
    id             uuid PRIMARY KEY,
    name           text NOT NULL,
    description    text,
    kind           automation_kind NOT NULL,
    enabled        boolean NOT NULL DEFAULT true,
    trigger_events text[] NOT NULL DEFAULT '{}',
    scope          jsonb  NOT NULL DEFAULT '{}',
    schedule       text,
    timezone       text NOT NULL DEFAULT 'UTC',
    next_run_at    timestamptz,
    last_run_at    timestamptz,
    script         text NOT NULL,
    script_hash    bytea NOT NULL,
    owner_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT automations_shape_ck CHECK (
        (kind = 'event'    AND cardinality(trigger_events) > 0 AND schedule IS NULL) OR
        (kind = 'schedule' AND schedule IS NOT NULL)
    )
);
CREATE INDEX automations_due_idx ON automations (next_run_at)
    WHERE enabled AND kind = 'schedule';
CREATE INDEX automations_trigger_idx ON automations USING gin (trigger_events)
    WHERE enabled AND kind = 'event';
CREATE INDEX automations_owner_idx ON automations (owner_id);

CREATE TABLE automation_runs (
    id            uuid PRIMARY KEY,
    automation_id uuid NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    event_id      uuid,
    status        run_status NOT NULL,
    duration_ms   integer,
    memory_peak   bigint,
    limit_hit     text,
    actions       jsonb NOT NULL DEFAULT '[]',
    reads         integer NOT NULL DEFAULT 0,
    logs          text,
    error         text,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX automation_runs_automation_idx ON automation_runs (automation_id, created_at DESC);

-- ---------------------------------------------------------------- plumbing --

-- Deployment-wide facts that are neither configuration (which lives in the
-- environment) nor content. The instance id is generated once, here, and is
-- what tells two Codna deployments apart to a tool that manages several.
CREATE TABLE settings (
    key        text PRIMARY KEY,
    value      text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO settings (key, value) VALUES ('instance_id', gen_random_uuid()::text);

-- The transactional outbox. Written in the same transaction as the change it
-- describes, so Postgres and Typesense cannot silently diverge.
CREATE TABLE events (
    id           uuid PRIMARY KEY,
    event_type   text NOT NULL,
    subject_type text NOT NULL,
    subject_id   uuid,
    document_id  uuid REFERENCES documents (id) ON DELETE CASCADE,
    actor_id     uuid REFERENCES users (id) ON DELETE SET NULL,
    revision_id  uuid REFERENCES document_revisions (id) ON DELETE SET NULL,
    payload      jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz,
    attempts     integer NOT NULL DEFAULT 0,
    last_error   text,
    -- Claim lease. SKIP LOCKED only holds a row for the duration of the
    -- claiming statement; once it commits the row is unlocked but not yet
    -- processed, so without a lease another worker immediately re-claims it.
    -- claimed_at marks a row as in-flight, and an expired lease means the
    -- worker holding it died and the event should be retried.
    claimed_at   timestamptz,
    claimed_by   text
);
CREATE INDEX events_unprocessed_idx ON events (created_at) WHERE processed_at IS NULL;

-- Wake the outbox worker the moment an event lands, so the search index
-- converges in milliseconds rather than on the next poll. The worker still
-- polls as a floor: a missed notification then delays work instead of losing
-- it, which matters because NOTIFY is not delivered to a worker that is
-- between connections.
--
-- Statement-level, not row-level: a bulk insert should wake the worker once.
-- +goose StatementBegin
CREATE FUNCTION codna_notify_event() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_events', '');
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER events_notify
    AFTER INSERT ON events
    FOR EACH STATEMENT
    EXECUTE FUNCTION codna_notify_event();
CREATE INDEX events_claimed_idx ON events (claimed_at) WHERE processed_at IS NULL;
CREATE INDEX events_document_idx ON events (document_id, created_at DESC);

CREATE TABLE notifications (
    id                uuid PRIMARY KEY,
    recipient_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    type              text NOT NULL,
    subject_type      text NOT NULL,
    subject_id        uuid,
    payload           jsonb NOT NULL DEFAULT '{}',
    requires_decision boolean NOT NULL DEFAULT false,
    status            text NOT NULL DEFAULT 'unread',
    batch_id          uuid,
    created_at        timestamptz NOT NULL DEFAULT now(),
    read_at           timestamptz,
    resolved_at       timestamptz,
    CONSTRAINT notifications_status_ck CHECK (status IN ('unread','read','resolved','dismissed'))
);
CREATE INDEX notifications_inbox_idx ON notifications (recipient_id, status, created_at DESC);
CREATE INDEX notifications_pending_idx ON notifications (recipient_id)
    WHERE requires_decision AND status IN ('unread','read');

CREATE TABLE ingestions (
    id          uuid PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    filename    text NOT NULL,
    mime_type   text NOT NULL,
    byte_size   bigint NOT NULL DEFAULT 0,
    storage_key text,
    source      text,
    status      text NOT NULL DEFAULT 'pending',
    error       text,
    document_id uuid REFERENCES documents (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ingestions_status_ck CHECK (status IN ('pending','processing','ready','failed'))
);
CREATE INDEX ingestions_user_idx   ON ingestions (user_id, created_at DESC);
CREATE INDEX ingestions_status_idx ON ingestions (status) WHERE status <> 'ready';

-- Added after both tables exist: documents and ingestions reference each other.
ALTER TABLE documents ADD CONSTRAINT documents_source_ingestion_fk
    FOREIGN KEY (source_ingestion_id) REFERENCES ingestions (id) ON DELETE SET NULL;

-- +goose Down
DROP TABLE IF EXISTS settings, service_tokens, sessions, identities, ingestions, notifications, events, automation_runs, automations,
    share_suggestion_decisions, access_events, document_access, link_suggestions,
    document_links, document_path_history, document_revisions, documents,
    group_members, groups, users CASCADE;
DROP FUNCTION IF EXISTS codna_notify_event() CASCADE;
DROP TYPE IF EXISTS run_status, automation_kind, decision_status, link_state,
    document_status, principal_type, permission, user_role, space;
