-- +goose Up
--
-- What AI tools could not find (docs/adr/0058). After searching and finding
-- nothing, a person's AI tool or an agent account reports a gap: a topic in
-- general words, and the wiki folder where the answer belongs. One gap per
-- folder and topic (topic_key: lower-cased, spacing collapsed); each person
-- and tool counts once a day, in gap_reports. Only those who can read a live
-- page in the folder see its gaps (codna_sees_folder), and nobody is named.
-- Reports go after 90 days with reads; a gap nobody reported for 90 days goes
-- too.
--
-- Additive: two new tables, their indexes and one function. The previous
-- binary knows none of them.
SET LOCAL lock_timeout = '5s';

CREATE TABLE knowledge_gaps (
    id         uuid PRIMARY KEY,
    space      text        NOT NULL,
    path       text        NOT NULL,
    topic      text        NOT NULL,
    topic_key  text        NOT NULL,
    status     text        NOT NULL DEFAULT 'open',
    answer_id  uuid        REFERENCES documents (id) ON DELETE SET NULL,
    reason     text,
    closed_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    closed_at  timestamptz,
    first_at   timestamptz NOT NULL DEFAULT now(),
    last_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT knowledge_gaps_status_ck CHECK (status IN ('open', 'answered', 'dismissed')),
    CONSTRAINT knowledge_gaps_path_ck CHECK (path <> ''),
    CONSTRAINT knowledge_gaps_topic_uq UNIQUE (space, path, topic_key)
);
CREATE INDEX knowledge_gaps_folder_idx ON knowledge_gaps (space, path, status);
CREATE INDEX knowledge_gaps_last_idx ON knowledge_gaps (last_at);

CREATE TABLE gap_reports (
    gap_id  uuid        NOT NULL REFERENCES knowledge_gaps (id) ON DELETE CASCADE,
    user_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    via     text        NOT NULL,
    day     date        NOT NULL,
    at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (gap_id, user_id, via, day)
);
CREATE INDEX gap_reports_user_idx ON gap_reports (user_id, at DESC);
CREATE INDEX gap_reports_day_idx ON gap_reports (day);

-- codna_sees_folder says whether an actor can read a live page in a folder
-- or beneath it, by the rules ListVisibleDocuments uses.
-- +goose StatementBegin
CREATE FUNCTION codna_sees_folder(actor uuid, groups uuid[], fspace text, fpath text) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM documents d
        WHERE d.deleted_at IS NULL
          AND d.space::text = fspace
          AND (d.path = fpath OR d.path LIKE fpath || '/%')
          AND (
              d.created_by = actor
              OR EXISTS (
                  SELECT 1 FROM document_access a
                  WHERE a.document_id = d.id
                    AND ((a.principal_type = 'user' AND a.principal_id = actor)
                      OR (a.principal_type = 'group' AND a.principal_id = ANY(groups)))
              )
          )
          AND d.id NOT IN (SELECT codna_hidden_documents(actor, groups))
    )
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION codna_sees_folder(uuid, uuid[], text, text);
DROP TABLE gap_reports;
DROP TABLE knowledge_gaps;
