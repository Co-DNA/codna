-- +goose Up
--
-- A person brings their own model keys (docs/adr/0071).
--
-- person_model_keys: a person's key for a provider, sealed like the
-- instance's (model_keys), with the models the provider listed for it when
-- it was set or last checked. Nobody reads a key back, its person included.
--
-- person_model_choice: the model a person's chat starts with, theirs or one
-- the instance gives them; a model since gone falls back to the default.
--
-- chat_uses.own_key: the call ran on the person's own key. Their provider
-- bills them, so it counts against no budget: not theirs, their group's, nor
-- the instance's. Its cost is still recorded, at list price where CoDNA knows
-- one, so they see what it came to.
--
-- Additive: two new tables and a defaulted column the previous binary
-- ignores.
SET LOCAL lock_timeout = '5s';

CREATE TABLE person_model_keys (
    person_id  uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider   text        NOT NULL,
    key_sealed bytea       NOT NULL,
    models     text[]      NOT NULL DEFAULT '{}',
    checked_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (person_id, provider),
    CONSTRAINT person_model_keys_provider_ck CHECK (provider IN ('anthropic', 'gemini', 'openai'))
);

CREATE TABLE person_model_choice (
    person_id  uuid        PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    model      text        NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE chat_uses ADD COLUMN own_key boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE chat_uses DROP COLUMN own_key;
DROP TABLE person_model_choice;
DROP TABLE person_model_keys;
