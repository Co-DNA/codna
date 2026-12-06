-- Link suggestions: the agent proposes, the person decides, and accepting
-- edits the source document so the edge follows from its text. See
-- docs/linking.md#suggested-links.

-- RelatedCandidates finds documents worth linking from a source, by the two
-- signals that need nothing configured: shared tags, and co-citation -- being
-- linked from the same documents as the source is.
--
-- Filtered three ways, each of which is a leak or a nuisance if missed:
--   * to documents the actor can read, or the candidate list discloses titles;
--   * excluding documents the source already links to, which are not news;
--   * excluding pairs already proposed, so a rejection is never re-proposed --
--     the unique pair on link_suggestions makes that durable, and this is
--     where it is honoured.
-- name: RelatedCandidates :many
WITH source AS (
    SELECT id, tags FROM documents WHERE id = sqlc.arg(source_id)
),
visible AS (
    SELECT d.* FROM documents d
    WHERE d.deleted_at IS NULL
      AND d.id <> sqlc.arg(source_id)
      AND (
          d.created_by = sqlc.arg(actor_id)
          OR EXISTS (
              SELECT 1 FROM document_access a
              WHERE a.document_id = d.id
                AND (
                    (a.principal_type = 'user'  AND a.principal_id = sqlc.arg(actor_id))
                 OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[]))
                )
          )
      )
      AND d.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(actor_id), sqlc.arg(group_ids)::uuid[]))
),
tag_overlap AS (
    SELECT v.id, cardinality(ARRAY(
               SELECT unnest(v.tags) INTERSECT SELECT unnest(s.tags)
           ))::int AS shared
    FROM visible v, source s
    WHERE v.tags && s.tags
),
co_cited AS (
    -- Documents that link to the source, and what else they link to. Only
    -- citing documents the actor can read count: a count made of pages they
    -- cannot see would say those pages exist and what they link to.
    SELECT other.target_id AS id, count(DISTINCT other.source_id)::int AS citations
    FROM document_links mine
    JOIN document_links other
      ON other.source_id = mine.source_id
     AND other.target_id IS NOT NULL
     AND other.target_id <> sqlc.arg(source_id)
    WHERE mine.target_id = sqlc.arg(source_id)
      AND mine.source_id IN (SELECT id FROM visible)
      AND mine.state IN ('resolved', 'stale_text')
      AND other.state IN ('resolved', 'stale_text')
    GROUP BY other.target_id
)
SELECT v.id, v.space, v.path, v.slug, v.title, v.tags,
       coalesce(t.shared, 0)::int    AS shared_tags,
       coalesce(c.citations, 0)::int AS co_citations,
       -- Co-citation outweighs a single shared tag: two documents cited
       -- together by several others are related even with no vocabulary in
       -- common, while one shared tag like "engineering" says very little.
       (coalesce(t.shared, 0) + 2 * coalesce(c.citations, 0))::real AS score
FROM visible v
LEFT JOIN tag_overlap t ON t.id = v.id
LEFT JOIN co_cited c ON c.id = v.id
WHERE (t.id IS NOT NULL OR c.id IS NOT NULL)
  AND NOT EXISTS (
      SELECT 1 FROM document_links l
      WHERE l.source_id = sqlc.arg(source_id) AND l.target_id = v.id
  )
  AND NOT EXISTS (
      SELECT 1 FROM link_suggestions ls
      WHERE ls.source_id = sqlc.arg(source_id) AND ls.target_id = v.id
  )
ORDER BY score DESC, v.updated_at DESC
LIMIT sqlc.arg(row_limit);

-- name: GetLinkSuggestion :one
SELECT * FROM link_suggestions WHERE id = $1;

-- SuggestionsAwaitingDecision is the inbox view: pending suggestions on
-- documents this person can edit, which is who gets to decide. ACL-filtered on
-- the target as well, for the same reason PendingLinkSuggestions is.
-- name: SuggestionsAwaitingDecision :many
SELECT s.*,
       src.title AS source_title, src.space AS source_space,
       src.path AS source_path, src.slug AS source_slug,
       tgt.title AS target_title, tgt.space AS target_space,
       tgt.path AS target_path, tgt.slug AS target_slug
FROM link_suggestions s
JOIN documents src ON src.id = s.source_id AND src.deleted_at IS NULL
JOIN documents tgt ON tgt.id = s.target_id AND tgt.deleted_at IS NULL
WHERE s.status = 'pending'
  -- Raw is immutable, so a suggestion on a raw document can never be
  -- accepted; listing it would be a decision nobody can make.
  AND src.space <> 'raw'
  AND (
      src.created_by = sqlc.arg(actor_id)
      OR EXISTS (
          SELECT 1 FROM document_access a
          WHERE a.document_id = src.id AND a.permission = 'write'
            AND (
                (a.principal_type = 'user'  AND a.principal_id = sqlc.arg(actor_id))
             OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[]))
            )
      )
  )
  AND (
      tgt.created_by = sqlc.arg(actor_id)
      OR EXISTS (
          SELECT 1 FROM document_access a
          WHERE a.document_id = tgt.id
            AND (
                (a.principal_type = 'user'  AND a.principal_id = sqlc.arg(actor_id))
             OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[]))
            )
      )
  )
  AND src.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(actor_id), sqlc.arg(group_ids)::uuid[]))
  AND tgt.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(actor_id), sqlc.arg(group_ids)::uuid[]))
ORDER BY s.created_at DESC
LIMIT sqlc.arg(row_limit);

-- name: LinkSuggestionForPair :one
SELECT * FROM link_suggestions WHERE source_id = $1 AND target_id = $2;
