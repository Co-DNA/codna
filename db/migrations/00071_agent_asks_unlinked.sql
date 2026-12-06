-- An agent's responsible people read the questions it was asked without who
-- asked (docs/adr/0051), yet each kept question still pointed at the
-- exchange and the chat use it came from, and through them at the asker.
-- New ones are kept without those links; this drops them from the ones kept
-- already. The columns stay, unused.
-- +goose Up
UPDATE agent_asks SET exchange_id = NULL, use_id = NULL
WHERE exchange_id IS NOT NULL OR use_id IS NOT NULL;

-- +goose Down
-- The links are not put back: nothing kept them.
SELECT 1;
