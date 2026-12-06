-- Voices a person named, and the voiceprints that came with a recording's
-- transcript (docs/adr/0067).

-- name: SetRecordingVoiceprints :exec
UPDATE recordings SET voiceprints = sqlc.narg(voiceprints), updated_at = now() WHERE id = sqlc.arg(id);

-- KnownVoiceprints is every voice a person named, of one model: what a new
-- recording's speakers are compared with.
-- name: KnownVoiceprints :many
SELECT name, print FROM voiceprints
WHERE user_id = $1 AND model = $2
ORDER BY created_at, id;

-- RememberVoiceprint keeps one speaker's voiceprint under a name. Naming the
-- same speaker of the same recording again replaces what was kept.
-- name: RememberVoiceprint :exec
INSERT INTO voiceprints (user_id, name, model, print, seconds, recording_id, label)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, recording_id, label) WHERE recording_id IS NOT NULL DO UPDATE
SET name = EXCLUDED.name, model = EXCLUDED.model, print = EXCLUDED.print,
    seconds = EXCLUDED.seconds, created_at = now();

-- ForgetVoiceprintOf drops what was kept of one speaker of one recording.
-- name: ForgetVoiceprintOf :execrows
DELETE FROM voiceprints WHERE user_id = $1 AND recording_id = $2 AND label = $3;

-- VoicesOf is the people a person's CoDNA knows by voice: each name once,
-- with how many recordings it was named in.
-- name: VoicesOf :many
SELECT name, count(*)::int AS samples, coalesce(sum(seconds), 0)::float8 AS seconds,
       max(created_at)::timestamptz AS named_at
FROM voiceprints
WHERE user_id = $1
GROUP BY name
ORDER BY lower(name), name;

-- name: ForgetVoice :execrows
DELETE FROM voiceprints WHERE user_id = $1 AND name = $2;

-- A person's voices go when their account does (docs/adr/0067): the ones
-- they named, and what their recordings kept of each speaker, which only
-- they could have given a name.
-- name: ForgetVoicesOf :execrows
DELETE FROM voiceprints WHERE user_id = $1;

-- name: ForgetRecordingVoiceprintsOf :execrows
UPDATE recordings SET voiceprints = NULL, updated_at = now()
WHERE user_id = $1 AND voiceprints IS NOT NULL;
