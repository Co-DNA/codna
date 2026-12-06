-- +goose Up
--
-- An incoming connection may check who sent a request (docs/adr/0027, step 2):
-- a scheme apps sign with, the header it is in where the owner names one, and
-- the secret the app was given, sealed like every connection's secret.
-- Without one, the address alone is the credential.
--
-- A request refused is kept with why, so its owner sees what was wrong: a
-- signature that did not match, one too old, a body too large.
--
-- Additive: columns the previous binary does not read.
SET LOCAL lock_timeout = '5s';

ALTER TABLE connections ADD COLUMN signature text;
ALTER TABLE connections ADD COLUMN signature_header text;
ALTER TABLE connections ADD COLUMN signature_sealed bytea;
ALTER TABLE connections ADD CONSTRAINT connections_signature_ck CHECK (
    (signature IS NULL) = (signature_sealed IS NULL)
    AND (signature IS NULL OR kind = 'incoming')
    AND (signature IS NULL OR signature IN ('github', 'stripe', 'standard-webhooks', 'hmac-sha256'))
    AND (signature_header IS NULL OR signature = 'hmac-sha256')
    AND (signature IS DISTINCT FROM 'hmac-sha256' OR signature_header IS NOT NULL)
);

ALTER TABLE incoming_requests ADD COLUMN reason text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE incoming_requests DROP COLUMN reason;
ALTER TABLE connections DROP CONSTRAINT connections_signature_ck;
ALTER TABLE connections DROP COLUMN signature_sealed;
ALTER TABLE connections DROP COLUMN signature_header;
ALTER TABLE connections DROP COLUMN signature;
