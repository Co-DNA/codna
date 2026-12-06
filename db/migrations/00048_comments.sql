-- +goose Up
--
-- Comments on a page (docs/adr/0048). A thread is about a quoted passage of
-- a page, or about the whole page when quote is NULL; its comments are the
-- first, which opened it, and the replies. Anyone who can read the page reads
-- and writes them; nothing about them is in the page's text.
--
-- quote, prefix and suffix are what the commenter saw: the passage, and a
-- little of the text before and after it to tell repeats apart. They never
-- change. anchor_version and anchor_at are where the quote was last found:
-- a byte offset into that version's text, or NULL once the quote is gone
-- (detached). They are brought up to date when a newer version is read.
--
-- comment_mentions is who a comment @mentioned, for their inbox and for
-- list_comments.
--
-- Live updates: a change to a page's comments tells the streams watching
-- that page ("comments doc:<id>"), as a new version of it does (00018).
--
-- Additive: three new tables, their trigger functions and triggers. The
-- previous binary knows none of them, and ignores the new live signal.
SET LOCAL lock_timeout = '5s';

CREATE TABLE comment_threads (
    id             uuid PRIMARY KEY,
    document_id    uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    quote          text,
    prefix         text NOT NULL DEFAULT '',
    suffix         text NOT NULL DEFAULT '',
    base_version   integer NOT NULL,
    anchor_version integer NOT NULL,
    anchor_at      integer,
    opened_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    status         text NOT NULL DEFAULT 'open',
    resolved_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    resolved_at    timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT comment_threads_status_ck CHECK (status IN ('open', 'resolved')),
    CONSTRAINT comment_threads_quote_ck CHECK (quote IS NULL OR quote <> '')
);
CREATE INDEX comment_threads_document_idx ON comment_threads (document_id, status);
CREATE INDEX comment_threads_opener_idx ON comment_threads (opened_by, updated_at DESC);

CREATE TABLE comments (
    id         uuid PRIMARY KEY,
    thread_id  uuid NOT NULL REFERENCES comment_threads (id) ON DELETE CASCADE,
    author_id  uuid REFERENCES users (id) ON DELETE SET NULL,
    body       text NOT NULL,
    via        text,
    created_at timestamptz NOT NULL DEFAULT now(),
    edited_at  timestamptz,
    deleted_at timestamptz
);
CREATE INDEX comments_thread_idx ON comments (thread_id, created_at);
CREATE INDEX comments_author_idx ON comments (author_id, created_at DESC);

CREATE TABLE comment_mentions (
    comment_id uuid NOT NULL REFERENCES comments (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (comment_id, user_id)
);
CREATE INDEX comment_mentions_user_idx ON comment_mentions (user_id);

-- +goose StatementBegin
CREATE FUNCTION codna_live_comment_thread() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM pg_notify('codna_live', 'comments doc:' || OLD.document_id::text);
    ELSE
        PERFORM pg_notify('codna_live', 'comments doc:' || NEW.document_id::text);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER comment_threads_live
    AFTER INSERT OR DELETE OR UPDATE OF status, quote ON comment_threads
    FOR EACH ROW EXECUTE FUNCTION codna_live_comment_thread();

-- +goose StatementBegin
CREATE FUNCTION codna_live_comment() RETURNS trigger AS $$
DECLARE
    thread uuid;
BEGIN
    IF TG_OP = 'DELETE' THEN
        thread := OLD.thread_id;
    ELSE
        thread := NEW.thread_id;
    END IF;
    PERFORM pg_notify('codna_live', 'comments doc:' || t.document_id::text)
       FROM comment_threads t WHERE t.id = thread;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER comments_live
    AFTER INSERT OR DELETE OR UPDATE OF body, deleted_at ON comments
    FOR EACH ROW EXECUTE FUNCTION codna_live_comment();

-- +goose Down
DROP TRIGGER comments_live ON comments;
DROP FUNCTION codna_live_comment();
DROP TRIGGER comment_threads_live ON comment_threads;
DROP FUNCTION codna_live_comment_thread();
DROP TABLE comment_mentions;
DROP TABLE comments;
DROP TABLE comment_threads;
