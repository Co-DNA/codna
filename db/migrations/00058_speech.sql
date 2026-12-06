-- +goose Up
--
-- Pages and chat answers can be read aloud, by the voice the speech service
-- offers (docs/adr/0054, docs/speech.md).
--
-- speech_audio: the audio the service answered for one piece of text, kept
-- so a page is read out once per version and voice however many people
-- listen. key is the SHA-256 of the engine, voice, language and words, so a
-- new voice is never mixed with an old one and the same words on two pages
-- are kept once. The bytes are in storage, in the speech area, under
-- storage_key. played_at is when someone last listened, at most an hour
-- out; audio nobody played for 30 days is deleted with its bytes.
--
-- Additive: one new table. The previous binary knows nothing of it.
SET LOCAL lock_timeout = '5s';

CREATE TABLE speech_audio (
    key          text        PRIMARY KEY,
    storage_key  text        NOT NULL,
    content_type text        NOT NULL,
    bytes        bigint      NOT NULL,
    characters   integer     NOT NULL,
    engine       text        NOT NULL DEFAULT '',
    voice        text        NOT NULL DEFAULT '',
    language     text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    played_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX speech_audio_played_idx ON speech_audio (played_at);

-- +goose Down
DROP TABLE speech_audio;
