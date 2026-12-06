-- +goose Up
--
-- What a person was looking at when they wrote to their chat (docs/adr/0050):
-- the page, a passage of it they selected, or a folder. Shown above their
-- message, and told to the model with it, so "this" means that page. Kept
-- with the message, so a conversation read later still says what each
-- message was about.
--
-- Additive: one nullable column. The previous binary does not read it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE chat_messages ADD COLUMN context jsonb;

-- +goose Down
ALTER TABLE chat_messages DROP COLUMN context;
