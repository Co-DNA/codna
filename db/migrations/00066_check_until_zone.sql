-- +goose Up
--
-- A check's time zone (docs/adr/0056): the IANA zone of the person who made
-- it, such as Asia/Tbilisi, which the web sends with every check. A check
-- until a date runs to the end of that day there, and the day it runs to is
-- said in that zone, on the page and to AI tools alike, so it is the day the
-- person gave wherever they and their readers are. Null for UTC: a check made
-- through the API or MCP without one, and every check from before this, whose
-- dates ran to the end of the day in UTC.
--
-- Additive: a column the previous binary does not read.
SET LOCAL lock_timeout = '5s';
ALTER TABLE document_checks ADD COLUMN until_zone text;
ALTER TABLE document_checks ADD CONSTRAINT document_checks_until_zone_ck
    CHECK (until_zone IS NULL OR until IS NOT NULL);

-- +goose Down
SET LOCAL lock_timeout = '5s';
ALTER TABLE document_checks DROP CONSTRAINT document_checks_until_zone_ck;
ALTER TABLE document_checks DROP COLUMN until_zone;
