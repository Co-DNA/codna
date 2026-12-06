-- +goose Up
--
-- A group's chat (docs/adr/0050, step 2). Groups stand for departments, and
-- management can give one a chat model and a monthly budget.
--
-- chat_groups.model is the model the group's members chat with by default;
-- they may pick it, any other model their groups are given, or the
-- instance's default. NULL gives them nothing beyond the instance's default.
--
-- chat_groups.budget_cents is a monthly budget counted for each member: a
-- person with no budget of their own gets the highest of their groups', and
-- only without one the instance's default (the setting chat.budget_cents).
-- NULL sets none; 0 switches the chat off for members without a budget of
-- their own or a higher one from another group.
--
-- Additive: one new table. The previous binary knows nothing of it and
-- gives everyone the instance's default, as before.
SET LOCAL lock_timeout = '5s';

CREATE TABLE chat_groups (
    group_id     uuid PRIMARY KEY REFERENCES groups(id) ON DELETE CASCADE,
    model        text CHECK (model <> ''),
    budget_cents bigint CHECK (budget_cents >= 0),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE chat_groups;
