-- +goose Up
--
-- A connection can sign in with OAuth (docs/adr/0032). Management registers
-- the instance's OAuth apps, each internal to the company's own Google Cloud
-- project or Microsoft tenant, or any OAuth 2.0 provider by its addresses,
-- with the scopes people may ask for. Its secret is sealed.
--
-- An http connection signed in through one keeps its access token where a
-- pasted one is kept (header_name Authorization, header_sealed "Bearer …"),
-- and its refresh token sealed beside it; CoDNA refreshes the access token
-- before it expires. When refreshing fails, needs_signin says why until its
-- owner signs in again.
--
-- A sign-in in progress is kept for ten minutes: its state, which the
-- provider hands back, and its PKCE verifier, sealed.
--
-- Additive: a table and columns the previous binary does not read.
SET LOCAL lock_timeout = '5s';

CREATE TABLE oauth_apps (
    id             uuid PRIMARY KEY,
    name           text NOT NULL UNIQUE,
    provider       text NOT NULL,
    client_id      text NOT NULL,
    secret_sealed  bytea NOT NULL,
    tenant         text,
    authorize_url  text NOT NULL,
    token_url      text NOT NULL,
    revoke_url     text,
    scopes         text[] NOT NULL DEFAULT '{}',
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT oauth_apps_provider_ck CHECK (provider IN ('google', 'microsoft', 'oauth2')),
    CONSTRAINT oauth_apps_name_ck CHECK (name ~ '^[a-z0-9][a-z0-9-]{0,62}$')
);

ALTER TABLE connections ADD COLUMN oauth_app_id uuid REFERENCES oauth_apps (id) ON DELETE SET NULL;
ALTER TABLE connections ADD COLUMN oauth_scopes text[] NOT NULL DEFAULT '{}';
ALTER TABLE connections ADD COLUMN oauth_account text;
ALTER TABLE connections ADD COLUMN refresh_sealed bytea;
ALTER TABLE connections ADD COLUMN access_expires_at timestamptz;
ALTER TABLE connections ADD COLUMN needs_signin text;

CREATE TABLE oauth_signins (
    state           text PRIMARY KEY,
    connection_id   uuid NOT NULL REFERENCES connections (id) ON DELETE CASCADE,
    person_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    verifier_sealed bytea NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE oauth_signins;
ALTER TABLE connections DROP COLUMN needs_signin;
ALTER TABLE connections DROP COLUMN access_expires_at;
ALTER TABLE connections DROP COLUMN refresh_sealed;
ALTER TABLE connections DROP COLUMN oauth_account;
ALTER TABLE connections DROP COLUMN oauth_scopes;
ALTER TABLE connections DROP COLUMN oauth_app_id;
DROP TABLE oauth_apps;
