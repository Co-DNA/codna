-- +goose Up

-- What a person's agents asked, and the last page each one's model wrote,
-- are read by person and by automation (docs/adr/0026): the Agents page,
-- each agent's own page, and a person's settings.
CREATE INDEX model_asks_owner_idx ON model_asks (owner_id, created_at);
CREATE INDEX model_asks_automation_idx ON model_asks (automation_id, finished_at DESC) WHERE status = 'done';

-- +goose Down

DROP INDEX model_asks_automation_idx;
DROP INDEX model_asks_owner_idx;
