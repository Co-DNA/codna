-- Search by meaning (docs/adr/0064): which pages are embedded, and what
-- embedding cost. See internal/meaning.

-- Pages whose text is not embedded as it is now by this model, the most
-- lately changed first. One that failed waits an hour before it is tried
-- again.
-- name: DocumentsToEmbed :many
SELECT d.id FROM documents d
LEFT JOIN document_embeddings e ON e.document_id = d.id
WHERE d.deleted_at IS NULL AND d.status = 'active'
  AND (e.document_id IS NULL
    OR (e.error IS NULL AND (e.content_hash <> d.content_hash OR e.title <> d.title OR e.model <> sqlc.arg(model)))
    OR (e.error IS NOT NULL AND e.embedded_at < now() - interval '1 hour'))
ORDER BY d.updated_at DESC
LIMIT sqlc.arg(row_limit);

-- name: SetDocumentEmbedding :exec
INSERT INTO document_embeddings (document_id, content_hash, title, model, passages, error, embedded_at)
VALUES (sqlc.arg(document_id), sqlc.arg(content_hash), sqlc.arg(title), sqlc.arg(model), sqlc.arg(passages), sqlc.narg(error), now())
ON CONFLICT (document_id) DO UPDATE SET
    content_hash = EXCLUDED.content_hash, title = EXCLUDED.title, model = EXCLUDED.model, passages = EXCLUDED.passages,
    error = EXCLUDED.error, embedded_at = now();

-- How far embedding has got: the pages there are, those embedded as they
-- are now, those that failed, and the last failure's reason.
-- name: EmbeddingProgress :one
SELECT
    count(*)::int AS pages,
    count(*) FILTER (WHERE e.error IS NULL AND e.content_hash = d.content_hash AND e.title = d.title AND e.model = sqlc.arg(model))::int AS embedded,
    count(*) FILTER (WHERE e.error IS NOT NULL)::int AS failed,
    coalesce((SELECT x.error FROM document_embeddings x WHERE x.error IS NOT NULL ORDER BY x.embedded_at DESC LIMIT 1), '')::text AS last_error
FROM documents d
LEFT JOIN document_embeddings e ON e.document_id = d.id
WHERE d.deleted_at IS NULL AND d.status = 'active';

-- name: AddEmbeddingUse :exec
INSERT INTO embedding_uses (day, purpose, model, calls, tokens, cost_micros)
VALUES (sqlc.arg(day), sqlc.arg(purpose), sqlc.arg(model), 1, sqlc.arg(tokens), sqlc.arg(cost_micros))
ON CONFLICT (day, purpose, model) DO UPDATE SET
    calls = embedding_uses.calls + 1,
    tokens = embedding_uses.tokens + EXCLUDED.tokens,
    cost_micros = embedding_uses.cost_micros + EXCLUDED.cost_micros;

-- What embedding cost since a day, by what it was for.
-- name: EmbeddingUseSince :many
SELECT purpose, sum(calls)::int AS calls, sum(tokens)::bigint AS tokens, sum(cost_micros)::bigint AS cost_micros
FROM embedding_uses
WHERE day >= sqlc.arg(since)
GROUP BY purpose
ORDER BY purpose;
