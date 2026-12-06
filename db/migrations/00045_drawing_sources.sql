-- +goose Up
--
-- The data pages a drawing draws are the ones its publisher named
-- (docs/adr/0042, reviewed 2026-11-11). A dashboard's page names its data
-- pages with links anyone who edits the page can change, and the drawing is
-- somebody else's code: whoever edited the links chose what that code was
-- run on. So what the publisher named is kept here, with the drawing, and a
-- link in the page is honoured only where it agrees with it.
--
-- A row is a name and the page it meant when the drawing's publisher named
-- it. The page is kept by id, so a data page that moves is still the one
-- named. Rows go with the drawing, and with the data page.
--
-- Additive: a table the previous binary does not read. A dashboard published
-- before this has no rows, so it draws no data page until its drawing is
-- published again.
SET LOCAL lock_timeout = '5s';

CREATE TABLE drawing_sources (
    attachment_id uuid NOT NULL REFERENCES attachments (id) ON DELETE CASCADE,
    name          text NOT NULL,
    document_id   uuid NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    PRIMARY KEY (attachment_id, name)
);

-- +goose Down
DROP TABLE drawing_sources;
