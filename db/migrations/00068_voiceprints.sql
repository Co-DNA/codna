-- +goose Up
--
-- A voice a person named is remembered, and named again in their later
-- recordings (docs/adr/0067).
--
-- A transcription service may hand back, with a transcript, a voiceprint of
-- each speaker: a list of numbers that lies close to the list any other
-- stretch of the same person's speech gives. recordings.voiceprints keeps
-- what came with a recording's transcript, by the engine's label, with the
-- model's name and how its voiceprints are to be compared. It goes when the
-- recording does.
--
-- voiceprints is the voices a person gave names: when whoever added a
-- recording says who one of its speakers is, that speaker's voiceprint is
-- kept here under the name, for that person alone. A speaker of one of their
-- later recordings whose voiceprint lies close enough to these is given the
-- name. A person may be here many times, once for each recording they were
-- named in; (recording_id, label) says which speaker of which recording a
-- voiceprint came from, so that naming that speaker again replaces it. It
-- outlives the recording: forgetting a voice is its own act.
--
-- A voiceprint identifies a person. It is kept for the one who named it, is
-- never read for anyone else, and goes with their account.
--
-- Additive: a new nullable column and a new table.
ALTER TABLE recordings ADD COLUMN voiceprints jsonb;

CREATE TABLE voiceprints (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         text NOT NULL CONSTRAINT voiceprints_name_ck CHECK (name <> ''),
    model        text NOT NULL,
    -- float32, little-endian, of length one.
    print        bytea NOT NULL,
    seconds      double precision NOT NULL DEFAULT 0,
    recording_id uuid REFERENCES recordings(id) ON DELETE SET NULL,
    label        text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX voiceprints_source_idx ON voiceprints (user_id, recording_id, label) WHERE recording_id IS NOT NULL;
CREATE INDEX voiceprints_user_idx ON voiceprints (user_id, model);

-- +goose Down
DROP TABLE voiceprints;
ALTER TABLE recordings DROP COLUMN voiceprints;
