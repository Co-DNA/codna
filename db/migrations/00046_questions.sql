-- +goose Up
--
-- Questions put to people (docs/adr/0045). An agent, a script or a person's
-- AI tool asks people or groups a question with the answers they may give;
-- one of them answers it once, in the web pages, and the answer goes back to
-- whoever asked. CoDNA records the answer and carries out nothing.
--
-- asked_by is who asked: a person, an agent, or the owner of the automation
-- whose script asked (automation_id). put_to is the people and groups it was
-- put to as written (email, group:slug), for showing; question_recipients is
-- whom that reached when it was put, groups expanded and the excluded
-- people taken out, which is who may answer.
--
-- body, draft and answers are what everyone is shown, and shown is a hash of
-- them: they never change, even while the question waits. Once a question
-- has ended (answered, expired or withdrawn), its answer never changes
-- either. A trigger refuses both, so the record holds whatever code runs.
--
-- then_value and then_step are an asking script's next step (docs/adr/0030):
-- next_run_id is the run its answer started, then_note why none did.
--
-- Live updates, as suggested changes have (00024): whoever it reaches is told
-- their inbox changed when it is put, and they and its asker when it ends.
--
-- Additive: two new tables, their triggers and functions. The previous
-- binary knows none of them.
SET LOCAL lock_timeout = '5s';

CREATE TABLE questions (
    id            uuid PRIMARY KEY,
    asked_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    automation_id uuid REFERENCES automations (id) ON DELETE SET NULL,
    via           text,
    put_to        jsonb NOT NULL,
    excluded      uuid[] NOT NULL DEFAULT '{}',
    body          text NOT NULL,
    draft         text,
    answers       jsonb NOT NULL,
    shown         text NOT NULL,
    due_at        timestamptz,
    remind_at     timestamptz,
    reminded_at   timestamptz,
    data          jsonb,
    then_value    jsonb,
    then_step     integer,
    status        text NOT NULL DEFAULT 'waiting',
    answer        text,
    comment       text,
    answer_draft  text,
    ended_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    ended_at      timestamptz,
    next_run_id   uuid,
    then_note     text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT questions_status_ck CHECK (status IN ('waiting', 'answered', 'expired', 'withdrawn')),
    CONSTRAINT questions_body_ck CHECK (btrim(body) <> ''),
    CONSTRAINT questions_answered_ck CHECK (status <> 'answered' OR answer IS NOT NULL)
);
CREATE INDEX questions_asker_idx ON questions (asked_by, created_at DESC);
CREATE INDEX questions_due_idx ON questions (due_at) WHERE status = 'waiting';
CREATE INDEX questions_remind_idx ON questions (remind_at) WHERE status = 'waiting' AND reminded_at IS NULL;
CREATE INDEX questions_automation_idx ON questions (automation_id) WHERE status = 'waiting';

CREATE TABLE question_recipients (
    question_id uuid NOT NULL REFERENCES questions (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (question_id, user_id)
);
CREATE INDEX question_recipients_user_idx ON question_recipients (user_id);

-- +goose StatementBegin
CREATE FUNCTION codna_question_unchanged() RETURNS trigger AS $$
BEGIN
    IF NEW.body IS DISTINCT FROM OLD.body OR NEW.draft IS DISTINCT FROM OLD.draft
       OR NEW.answers IS DISTINCT FROM OLD.answers OR NEW.shown IS DISTINCT FROM OLD.shown
       OR NEW.put_to IS DISTINCT FROM OLD.put_to THEN
        RAISE EXCEPTION 'question %: what was asked never changes; withdraw it and ask again', OLD.id
            USING ERRCODE = 'check_violation';
    END IF;
    IF OLD.status <> 'waiting' AND (
           NEW.status IS DISTINCT FROM OLD.status OR NEW.answer IS DISTINCT FROM OLD.answer
        OR NEW.comment IS DISTINCT FROM OLD.comment OR NEW.answer_draft IS DISTINCT FROM OLD.answer_draft
        OR NEW.ended_at IS DISTINCT FROM OLD.ended_at) THEN
        RAISE EXCEPTION 'question % was %, and an ended question never changes', OLD.id, OLD.status
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER questions_unchanged
    BEFORE UPDATE ON questions
    FOR EACH ROW EXECUTE FUNCTION codna_question_unchanged();

-- +goose StatementBegin
CREATE FUNCTION codna_live_question() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('codna_live', 'inbox user:' || r.user_id::text)
       FROM question_recipients r WHERE r.question_id = NEW.id;
    IF NEW.asked_by IS NOT NULL THEN
        PERFORM pg_notify('codna_live', 'inbox user:' || NEW.asked_by::text);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER questions_live
    AFTER UPDATE OF status ON questions
    FOR EACH ROW EXECUTE FUNCTION codna_live_question();

-- +goose StatementBegin
CREATE FUNCTION codna_live_question_recipient() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM pg_notify('codna_live', 'inbox user:' || OLD.user_id::text);
    ELSE
        PERFORM pg_notify('codna_live', 'inbox user:' || NEW.user_id::text);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER question_recipients_live
    AFTER INSERT OR DELETE ON question_recipients
    FOR EACH ROW EXECUTE FUNCTION codna_live_question_recipient();

-- +goose Down
DROP TRIGGER question_recipients_live ON question_recipients;
DROP FUNCTION codna_live_question_recipient();
DROP TRIGGER questions_live ON questions;
DROP FUNCTION codna_live_question();
DROP TRIGGER questions_unchanged ON questions;
DROP FUNCTION codna_question_unchanged();
DROP TABLE question_recipients;
DROP TABLE questions;
