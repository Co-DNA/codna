-- +goose Up
--
-- Usage counts (internal/usage): who signs in, who uses the web app, which
-- tools agents call and how each call ends, as a total per person, day and
-- kind. Whoever runs an instance asks "is anyone using this, and how?", and
-- until now the only answer to the last part was a log line that a restart
-- threw away.
--
-- Counts only: a row says that someone called search eleven times on a day,
-- never what they searched for or which document anything touched. Writing is
-- not counted here at all; document_revisions already says who saved what
-- when, so the report reads it, as far back as it goes.
--
-- activity is 'sign_in' (a session made by a password or the identity
-- provider), 'web' (the web app or the REST API, as a person; count is the
-- hours of the day in which they were seen) or 'mcp' (a tool call, with its
-- tool and outcome). tool and outcome are '' where they do not apply, so
-- they can be in the key.
--
-- Additive: a new table, a setting and two indexes. The previous binary
-- never names any of them.
SET LOCAL lock_timeout = '5s';

CREATE TABLE usage_daily (
    day      date        NOT NULL,
    user_id  uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    activity text        NOT NULL,
    tool     text        NOT NULL DEFAULT '',
    outcome  text        NOT NULL DEFAULT '',
    count    bigint      NOT NULL DEFAULT 0,
    -- When it last happened, so "last active" is the time and not the day.
    last_at  timestamptz NOT NULL,
    PRIMARY KEY (day, user_id, activity, tool, outcome),
    CONSTRAINT usage_daily_activity_ck CHECK (activity IN ('sign_in', 'web', 'mcp')),
    CONSTRAINT usage_daily_outcome_ck CHECK (outcome IN ('', 'ok', 'refused', 'error'))
);
CREATE INDEX usage_daily_user_idx ON usage_daily (user_id, day);

-- Writing by week, and each person's latest: both read the revisions by time.
CREATE INDEX document_revisions_created_idx ON document_revisions (created_at);
CREATE INDEX document_revisions_author_idx ON document_revisions (author_id, created_at);

-- The sign-ins the sessions table still remembers: a session lasts two weeks
-- and goes when its person signs out, so this reaches back no further.
INSERT INTO usage_daily (day, user_id, activity, count, last_at)
SELECT (s.created_at AT TIME ZONE 'UTC')::date, s.user_id, 'sign_in', count(*), max(s.created_at)
FROM sessions s
JOIN users u ON u.id = s.user_id AND u.kind = 'person'
GROUP BY 1, 2;

-- When counting began, so a report can say that an empty week before it
-- means "not counted" rather than "nobody".
INSERT INTO settings (key, value)
VALUES ('usage_counted_since', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'));

-- +goose Down
DELETE FROM settings WHERE key = 'usage_counted_since';
DROP INDEX document_revisions_author_idx;
DROP INDEX document_revisions_created_idx;
DROP TABLE usage_daily;
