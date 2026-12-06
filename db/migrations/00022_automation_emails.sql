-- +goose Up
--
-- Email an automation's run sent to the instance's members (docs/adr/0023).
-- One row per recipient: each is sent, retried and recorded on its own, and
-- the rows an automation wrote over the last day are what its daily limit
-- counts. Written in the run's transaction with the event that sends it, so a
-- run that rolls back emails nobody; sent after it commits, by the outbox.
--
-- The subject and body are the script's, kept for the run's record and the
-- retries. The footer naming the automation is added when it is sent.
--
-- Additive: one new table the previous binary does not know.
SET LOCAL lock_timeout = '5s';

CREATE TABLE automation_emails (
    id            uuid PRIMARY KEY,
    automation_id uuid NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    run_id        uuid NOT NULL,
    action_index  integer NOT NULL,
    recipient_id  uuid REFERENCES users (id) ON DELETE SET NULL,
    address       text NOT NULL,
    subject       text NOT NULL,
    body          text NOT NULL,
    status        text NOT NULL DEFAULT 'queued',
    attempts      integer NOT NULL DEFAULT 0,
    last_error    text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz,
    CONSTRAINT automation_emails_status_ck CHECK (status IN ('queued', 'delivered', 'failed')),
    UNIQUE (run_id, action_index, recipient_id)
);
CREATE INDEX automation_emails_automation_idx ON automation_emails (automation_id, created_at DESC);

-- +goose Down
DROP TABLE automation_emails;
