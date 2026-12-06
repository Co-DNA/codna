-- +goose Up
--
-- A fetched Teams recording can be shared, to read, with the people invited
-- to the meeting who have an account (docs/adr/0066). The page stays the
-- organiser's; the share is made in their name once the recording is filed,
-- and tried again when Microsoft does not give the invitation.
--
-- share_status says where that stands for one recording: none (not asked
-- for: the setting is off, or it was filed before), due, shared, or failed
-- (given up on, until management asks again with codna teams share).
-- shared_with counts the people it reached.
--
-- A grant made this way says so: one more reason a grant may have.
--
-- Additive: new columns with defaults, and one more allowed reason.
ALTER TABLE teams_recordings
    ADD COLUMN share_status   text NOT NULL DEFAULT 'none'
        CONSTRAINT teams_recordings_share_ck CHECK (share_status IN ('none', 'due', 'shared', 'failed')),
    ADD COLUMN share_attempts int NOT NULL DEFAULT 0,
    ADD COLUMN share_error    text,
    ADD COLUMN share_next_at  timestamptz,
    ADD COLUMN shared_at      timestamptz,
    ADD COLUMN shared_with    int NOT NULL DEFAULT 0;
CREATE INDEX teams_recordings_share_idx ON teams_recordings (share_next_at) WHERE share_status = 'due';

ALTER TABLE document_access DROP CONSTRAINT document_access_reason_ck;
ALTER TABLE document_access ADD CONSTRAINT document_access_reason_ck CHECK (grant_reason IN
    ('direct','bulk_tag','link_suggestion','script','import','folder','meeting_invite'));

-- +goose Down
UPDATE document_access SET grant_reason = 'direct' WHERE grant_reason = 'meeting_invite';
ALTER TABLE document_access DROP CONSTRAINT document_access_reason_ck;
ALTER TABLE document_access ADD CONSTRAINT document_access_reason_ck CHECK (grant_reason IN
    ('direct','bulk_tag','link_suggestion','script','import','folder'));
DROP INDEX teams_recordings_share_idx;
ALTER TABLE teams_recordings
    DROP COLUMN share_status,
    DROP COLUMN share_attempts,
    DROP COLUMN share_error,
    DROP COLUMN share_next_at,
    DROP COLUMN shared_at,
    DROP COLUMN shared_with;
