-- An edit re-extracts every link in the body. A link someone chose to keep as
-- written stays kept through that, as long as it still points at the same
-- document in the same state; anything else makes it a new question.
-- name: UpsertLink :one
INSERT INTO document_links (
    id, source_id, target_id, href_as_written, resolved_address,
    link_text, occurrence_count, state, first_seen_revision
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (source_id, href_as_written)
DO UPDATE SET
    target_id        = EXCLUDED.target_id,
    resolved_address = EXCLUDED.resolved_address,
    link_text        = EXCLUDED.link_text,
    occurrence_count = EXCLUDED.occurrence_count,
    state            = EXCLUDED.state,
    kept_at          = CASE
        WHEN document_links.state = EXCLUDED.state
         AND document_links.target_id IS NOT DISTINCT FROM EXCLUDED.target_id
        THEN document_links.kept_at
    END,
    updated_at       = now()
RETURNING *;

-- DeleteRemovedLinks drops edges whose href no longer appears in the body.
-- Extraction is a full replace, so anything not in the new set is gone.
-- name: DeleteRemovedLinks :execrows
DELETE FROM document_links
WHERE source_id = $1
  AND NOT (href_as_written = ANY(sqlc.arg(keep_hrefs)::text[]));

-- name: LinksFromDocument :many
SELECT * FROM document_links WHERE source_id = $1 ORDER BY href_as_written;

-- BacklinksTo is ACL-filtered on the linking document, so the count a member
-- sees is the count they can open. An unfiltered total would reveal how many
-- hidden documents cite this one.
-- name: BacklinksTo :many
SELECT l.*, d.title, d.space, d.path, d.slug, d.created_by
FROM document_links l
JOIN documents d ON d.id = l.source_id
WHERE l.target_id = sqlc.arg(target_id)
  AND d.deleted_at IS NULL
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
ORDER BY d.updated_at DESC;

-- ResolvePendingLinks fires when a document is created: any link written
-- against that address before it existed now points somewhere, so backlinks
-- light up without anyone doing anything.
-- name: ResolvePendingLinks :execrows
UPDATE document_links SET
    target_id = sqlc.arg(target_id), state = 'resolved', kept_at = NULL, updated_at = now()
WHERE state = 'pending' AND resolved_address = sqlc.arg(address);

-- The edges that changed are returned, not counted: each one is a fact an
-- automation may be waiting on (link.became_stale), and the resolver emits an
-- event per linking document from exactly this set.
-- name: MarkInboundLinksStale :many
UPDATE document_links SET state = 'stale_text', kept_at = NULL, updated_at = now()
WHERE target_id = $1 AND state = 'resolved'
RETURNING id, source_id, href_as_written;

-- name: MarkInboundLinksBroken :many
UPDATE document_links SET state = 'broken', kept_at = NULL, updated_at = now()
WHERE target_id = $1 AND state IN ('resolved', 'stale_text')
RETURNING id, source_id, href_as_written;

-- Restoring a tombstone returns its inbound edges to resolved. target_id was
-- retained through the broken state precisely so this is a one-step reversal.
-- name: RestoreInboundLinks :execrows
UPDATE document_links SET state = 'resolved', kept_at = NULL, updated_at = now()
WHERE target_id = $1 AND state = 'broken';

-- LinksNeedingDecision lists stale and broken links in the actor's own
-- documents, with enough about the target to make the decision.
--
-- The target is ACL-filtered, and that filter is the whole point. Writing
-- [x](../secret-acquisition.md) creates an edge whether or not the author can
-- read the target, so an unfiltered version of this query would confirm the
-- document exists, name it, and report when it moved or was deleted -- to
-- anyone willing to guess an address. That contradicts reporting denied reads
-- as not_found rather than forbidden. An unreadable target is simply not
-- surfaced: to its author the link looks like one that never resolved.
--
-- Two kinds of link are never a question. One its author kept as written
-- (kept_at, for a moved target; a deleted one is still asked about, and the
-- state test means a kept link that broke is asked about even if an older
-- binary left kept_at behind). And one in a raw document: raw is never
-- edited, so neither updating nor dropping the link could ever be done.
--
-- Note the predicate ignores the target's tombstone. A deleted document is
-- unreadable by everyone, so a plain "can read" check would suppress exactly
-- the broken-link decision this query exists to raise. Ignoring deleted_at
-- makes it mean "has a relationship to the target", which is read access for a
-- live document and access-before-deletion for a tombstone -- the same rule
-- that governs restore.
-- name: LinksNeedingDecision :many
SELECT l.*, s.title AS source_title, s.created_by AS source_author,
       t.title AS target_title, t.space AS target_space,
       t.path AS target_path, t.slug AS target_slug,
       (t.deleted_at IS NOT NULL)::bool AS target_deleted
FROM document_links l
JOIN documents s ON s.id = l.source_id
JOIN documents t ON t.id = l.target_id
WHERE l.state IN ('stale_text', 'broken')
  AND NOT (l.state = 'stale_text' AND l.kept_at IS NOT NULL)
  AND s.space <> 'raw'
  AND s.deleted_at IS NULL
  AND s.created_by = sqlc.arg(author_id)
  AND (
      t.created_by = sqlc.arg(author_id)
      OR EXISTS (
          SELECT 1 FROM document_access a
          WHERE a.document_id = t.id
            AND (
                (a.principal_type = 'user'  AND a.principal_id = sqlc.arg(author_id))
             OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[]))
            )
      )
  )
  AND t.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(author_id), sqlc.arg(group_ids)::uuid[]))
ORDER BY l.updated_at DESC;

-- SuggestShareTargets walks the link graph outward from a document about to be
-- shared and returns what else the recipient may need.
--
-- Depth-limited and cycle-safe via the visited-path array. `via` is returned
-- alongside depth so the agent can explain each suggestion rather than present
-- an unexplained list -- an opaque list gets approved in bulk, and bulk
-- approval of an unexplained list is how over-sharing happens.
--
-- stale_text edges are included: the href text being out of date says nothing
-- about whether the documents belong together.
-- name: SuggestShareTargets :many
WITH RECURSIVE reachable AS (
    SELECT l.target_id AS id, 1 AS depth, ARRAY[l.source_id, l.target_id] AS via
    FROM document_links l
    WHERE l.source_id = sqlc.arg(root_id)
      AND l.target_id IS NOT NULL
      AND l.state IN ('resolved', 'stale_text')

    UNION ALL

    SELECT l.target_id, r.depth + 1, r.via || l.target_id
    FROM document_links l
    JOIN reachable r ON l.source_id = r.id
    WHERE l.target_id IS NOT NULL
      AND l.state IN ('resolved', 'stale_text')
      AND r.depth < sqlc.arg(max_depth)::int
      AND NOT l.target_id = ANY(r.via)
),
shallowest AS (
    SELECT DISTINCT ON (id) id, depth, via
    FROM reachable
    ORDER BY id, depth
)
-- The casts are load-bearing: sqlc cannot infer types through a recursive
-- CTE, and without them `via` is generated as interface{} and `id` as a
-- nullable pointer despite the JOIN guaranteeing it is present.
SELECT s.id::uuid AS id, s.depth::int AS depth, s.via::uuid[] AS via,
       d.title, d.space, d.path, d.slug, d.created_by
FROM shallowest s
JOIN documents d ON d.id = s.id
WHERE d.deleted_at IS NULL
  AND d.status = 'active'
  -- a quarantined document is shared with nobody new
  AND d.quarantined_at IS NULL
  -- only what the sharer may actually share -- their own, and what they can
  -- edit (adr/0020) -- so a suggestion never reveals a document the sharer
  -- could not otherwise name
  AND (d.created_by = sqlc.arg(sharer_id)
       OR EXISTS (
           SELECT 1 FROM document_access w
           WHERE w.document_id = d.id AND w.permission = 'write'
             AND ((w.principal_type = 'user' AND w.principal_id = sqlc.arg(sharer_id))
               OR (w.principal_type = 'group' AND w.principal_id = ANY(sqlc.arg(sharer_group_ids)::uuid[])))))
  AND d.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(sharer_id), sqlc.arg(sharer_group_ids)::uuid[]))
  -- drop what the recipient can already see
  -- (the recipient is a user or a group; a group never created anything, so
  -- the first test only ever drops something for a user)
  AND d.created_by <> sqlc.arg(recipient_id)
  -- by a grant of its own, or one to a group it sees through: for a person,
  -- every group they are in; for a group, Everyone, which every member of
  -- any group is in
  AND NOT EXISTS (
      SELECT 1 FROM document_access a
      WHERE a.document_id = d.id
        AND (
            (a.principal_type = sqlc.arg(recipient_type)::principal_type
             AND a.principal_id = sqlc.arg(recipient_id))
         OR (a.principal_type = 'group'
             AND a.principal_id = ANY(sqlc.arg(recipient_group_ids)::uuid[]))
        )
  )
  -- a declined suggestion stays declined
  AND NOT EXISTS (
      SELECT 1 FROM share_suggestion_decisions sd
      WHERE sd.document_id = d.id
        AND sd.principal_type = sqlc.arg(recipient_type)::principal_type
        AND sd.principal_id = sqlc.arg(recipient_id)
        AND sd.status = 'rejected'
  )
ORDER BY s.depth, d.title
LIMIT sqlc.arg(row_limit);

-- CoCitedDocuments finds documents frequently linked alongside this one. Two
-- documents cited together by several others are usually related even with no
-- vocabulary in common -- the signal that survives when an organization's
-- jargon does not match its writing.
-- name: CoCitedDocuments :many
SELECT b.target_id AS id, count(*) AS together
FROM document_links a
JOIN document_links b
  ON a.source_id = b.source_id AND b.target_id <> a.target_id
WHERE a.target_id = sqlc.arg(document_id)
  AND b.target_id IS NOT NULL
GROUP BY b.target_id
ORDER BY together DESC
LIMIT sqlc.arg(row_limit);

-- name: CreateLinkSuggestion :one
INSERT INTO link_suggestions (
    id, source_id, target_id, reason, score, rationale, suggested_by
) VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (source_id, target_id) DO NOTHING
RETURNING *;

-- name: DecideLinkSuggestion :one
UPDATE link_suggestions
SET status = $2, decided_by = $3, decided_at = now()
WHERE id = $1
RETURNING *;

-- name: GetLink :one
SELECT * FROM document_links WHERE id = $1;

-- KeepLink records that a moved link stays as written. Only a stale link can
-- be kept: a broken one has nothing left to reach.
-- name: KeepLink :execrows
UPDATE document_links SET kept_at = now()
WHERE id = $1 AND state = 'stale_text';

-- InboundLinkAuthorsWhoCanSeeTarget lists the people to tell when a document
-- moves or is deleted: the authors of documents linking to it.
--
-- ACL-filtered on the *target*, and that filter is the point. Anyone can write
-- [x](../secret.md) and create an edge; telling its author that the target
-- moved would confirm the document exists and name it. So only authors with a
-- relationship to the target hear anything -- to everyone else the link simply
-- never resolved.
--
-- The predicate deliberately ignores the target's tombstone: a deleted
-- document is unreadable by everyone, so a plain read check would suppress
-- exactly the broken-link notification this exists to send. Links written in
-- raw documents tell nobody: raw is never edited, so there is nothing anyone
-- could do about them.
-- name: InboundLinkAuthorsWhoCanSeeTarget :many
SELECT DISTINCT s.created_by AS author_id
FROM document_links l
JOIN documents s ON s.id = l.source_id
JOIN documents t ON t.id = l.target_id
WHERE l.target_id = sqlc.arg(target_id)
  AND s.space <> 'raw'
  AND s.deleted_at IS NULL
  AND s.created_by <> sqlc.arg(actor_id)   -- nobody needs telling about their own move
  AND (
      t.created_by = s.created_by
      OR EXISTS (
          SELECT 1 FROM document_access a
          WHERE a.document_id = t.id
            AND (
                (a.principal_type = 'user' AND a.principal_id = s.created_by)
             OR (a.principal_type = 'group' AND a.principal_id IN (
                    SELECT gm.group_id FROM group_members gm WHERE gm.user_id = s.created_by
                    -- Everyone has no member rows: every person is in it, and
                    -- only people write documents.
                    UNION
                    SELECT g.id FROM groups g WHERE g.kind = 'everyone'))
            )
      )
  )
  AND t.id NOT IN (SELECT codna_hidden_documents(s.created_by, ARRAY(
      SELECT gm.group_id FROM group_members gm WHERE gm.user_id = s.created_by
      UNION
      SELECT g.id FROM groups g WHERE g.kind = 'everyone')));

-- LinksFromDocumentToTarget finds the specific edges to rewrite or drop when
-- somebody acts on a decision.
-- name: LinksFromDocumentToTarget :many
SELECT * FROM document_links
WHERE source_id = $1 AND target_id = sqlc.arg(target_id);


-- The graph of links, as one person may see it (adr/0046).
--
-- GraphNodes is every page the actor can read, the most linked first, with
-- how many there are in all so a capped answer can say it is part of them.
-- Readable is the page lists' rule (ListVisibleDocuments). A page's links are
-- counted only where the other end is readable too: a count that included
-- hidden pages would say how many of them cite this one, which BacklinksTo
-- is careful not to.
-- name: GraphNodes :many
WITH visible AS (
    SELECT d.id, d.title, d.space, d.path, d.slug
    FROM documents d
    WHERE d.deleted_at IS NULL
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
      -- one space alone, for a picture of the wiki without its sources
      AND (sqlc.narg(space)::space IS NULL OR d.space = sqlc.narg(space))
),
pairs AS (
    SELECT DISTINCT l.source_id, l.target_id
    FROM document_links l
    JOIN visible s ON s.id = l.source_id
    JOIN visible t ON t.id = l.target_id
    WHERE l.source_id <> l.target_id
),
linked AS (
    SELECT e.id, count(*) AS links
    FROM (SELECT source_id AS id FROM pairs UNION ALL SELECT target_id FROM pairs) e
    GROUP BY e.id
)
SELECT v.id::uuid AS id, v.title::text AS title, v.space::space AS space,
       v.path::text AS path, v.slug::text AS slug,
       COALESCE(k.links, 0)::int AS links,
       (count(*) OVER ())::int AS total
FROM visible v
LEFT JOIN linked k ON k.id = v.id
ORDER BY COALESCE(k.links, 0) DESC, lower(v.title), v.id
LIMIT sqlc.arg(row_limit);

-- GraphAround is the pages within max_depth links of one page, either way
-- along a link, with how far each is. The walk goes only through pages the
-- actor can read, so two pages joined only by a hidden one are not
-- neighbours, and nothing about the hidden one is told. The root is the
-- service's to check; a root the actor cannot read comes back as nothing.
--
-- UNION, not UNION ALL: a page reached again at the same depth is one row,
-- which is what ends the walk on a cycle before max_depth does.
-- name: GraphAround :many
WITH RECURSIVE visible AS (
    SELECT d.id, d.title, d.space, d.path, d.slug
    FROM documents d
    WHERE d.deleted_at IS NULL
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
pairs AS (
    SELECT l.source_id AS a, l.target_id AS b
    FROM document_links l
    JOIN visible s ON s.id = l.source_id
    JOIN visible t ON t.id = l.target_id
    WHERE l.source_id <> l.target_id
    UNION
    SELECT l.target_id, l.source_id
    FROM document_links l
    JOIN visible s ON s.id = l.source_id
    JOIN visible t ON t.id = l.target_id
    WHERE l.source_id <> l.target_id
),
reach AS (
    SELECT sqlc.arg(root_id)::uuid AS id, 0 AS depth
    WHERE sqlc.arg(root_id)::uuid IN (SELECT id FROM visible)
    UNION
    SELECT p.b, r.depth + 1
    FROM reach r
    JOIN pairs p ON p.a = r.id
    WHERE r.depth < sqlc.arg(max_depth)::int
),
nearest AS (
    SELECT r.id, min(r.depth) AS depth FROM reach r GROUP BY r.id
)
SELECT v.id::uuid AS id, v.title::text AS title, v.space::space AS space,
       v.path::text AS path, v.slug::text AS slug,
       n.depth::int AS depth,
       (count(*) OVER ())::int AS total
FROM nearest n
JOIN visible v ON v.id = n.id
ORDER BY n.depth, lower(v.title), v.id
LIMIT sqlc.arg(row_limit);

-- GraphEdges is the links among a set of pages. The set is one of the two
-- above, already only what the actor can read, so this asks nothing more.
-- name: GraphEdges :many
SELECT l.source_id, l.target_id::uuid AS target_id, l.state
FROM document_links l
WHERE l.source_id = ANY(sqlc.arg(ids)::uuid[])
  AND l.target_id = ANY(sqlc.arg(ids)::uuid[])
  AND l.source_id <> l.target_id
ORDER BY l.source_id, l.target_id;

-- GraphReads is how often AI tools and agent accounts opened each of a set of
-- pages since a day: a number a page, and nobody's name. It is what the page's
-- own Reads tab shows anyone who can read it (adr/0033), summed; the set is
-- one the graph queries above already cut to what the actor can read.
-- name: GraphReads :many
SELECT r.document_id, sum(r.reads)::bigint AS reads
FROM (
    SELECT dr.document_id, dr.count AS reads
    FROM document_reads dr
    WHERE dr.document_id = ANY(sqlc.arg(ids)::uuid[]) AND dr.day >= sqlc.arg(since)::date
    UNION ALL
    SELECT ar.document_id, ar.count
    FROM agent_reads ar
    WHERE ar.document_id = ANY(sqlc.arg(ids)::uuid[]) AND ar.day >= sqlc.arg(since)::date
) r
GROUP BY r.document_id;
