# Search

> Status: built. Search by meaning is built and off until management switches it on
> ([below](#search-by-meaning)). Relatedness by tag overlap and co-citation is built
> (`internal/suggest`); by vector similarity it is not.

Typesense holds a **derived** index. It is never written to directly and never read as truth — it
can be dropped and rebuilt from Postgres at any time. What it must never do is show someone a
document they cannot open.

## Collection: `codna_documents`

One flat collection holds every document from every space.

```json
{
  "name": "codna_documents",
  "default_sorting_field": "updated_at",
  "token_separators": ["-", "_", "/", "."],
  "fields": [
    { "name": "id",         "type": "string"   },
    { "name": "title",      "type": "string",   "sort": true },
    { "name": "content",    "type": "string"   },
    { "name": "excerpt",    "type": "string",   "index": false, "optional": true },
    { "name": "space",      "type": "string",   "facet": true },
    { "name": "path",       "type": "string",   "facet": true, "optional": true },
    { "name": "slug",       "type": "string"   },
    { "name": "address",    "type": "string",   "index": false, "optional": true },
    { "name": "tags",       "type": "string[]", "facet": true, "optional": true },
    { "name": "status",     "type": "string",   "facet": true },
    { "name": "created_by", "type": "string",   "facet": true },
    { "name": "check_state", "type": "string",  "facet": true, "optional": true },
    { "name": "acl_read",   "type": "string[]" },
    { "name": "acl_write",  "type": "string[]", "optional": true },
    { "name": "version",    "type": "int32",    "optional": true },
    { "name": "created_at", "type": "int64",    "sort": true },
    { "name": "updated_at", "type": "int64",    "sort": true }
  ]
}
```

`token_separators` splits on `-`, `_`, `/`, and `.` so a search for `deploy` finds
`ops/deploy-runbook.md` — paths and slugs are how people actually refer to documents.

`check_state` is where a wiki page's check stood when it was indexed ([checks.md](checks.md)), and
empty outside the wiki. A check's running out is written when the hourly run tells of it, so it can
lag by up to an hour. A field the schema gains is added to the live collection when the server
starts, with no rebuild; pages indexed before it carry no value until they are next indexed, which
is why a search filters on checked, expired and outdated, and `list_documents` on unchecked.

Tombstoned documents are **removed** from the index, not flagged. A `deleted_at` filter that someone
forgets to apply is a leak; an absent document cannot leak.

## ACL filtering

The index carries the same grants as `document_access`, as opaque principal keys:

```
acl_read: ["user:018f3c2a-…", "user:018f9d11-…", "group:018f4b71-…"]
```

A person's query filters on their own key plus one per group they belong to, Everyone included:

```
filter_by: acl_read:=[user:018f3c2a-…,group:018f4b71-…] && status:=active
```

Every query carries exactly one ACL clause. Nobody queries without one: there are no administrators
([adr/0013](adr/0013-no-administrators.md)).

Two properties make this correct rather than merely convenient:

**Filtering happens inside the engine.** Post-filtering results after they return corrupts `found`
counts, pagination, and facet counts — a person would see gaps and totals that reveal how many
documents they cannot open, and a facet count of `security: 47` on a space they have no access to is
itself a disclosure. Filtering in Typesense means a hidden document is not merely unopenable; it is
unobservable.

**Group keys stay opaque.** Membership is expanded at *query* time, never at index time. Flattening
groups into per-user keys would mean reindexing every document a group can see each time someone
joins it. Keeping `group:` keys intact makes membership changes free.

**Every hit is confirmed against Postgres.** The filter is only as current as the index, and the
index can lag: an event waiting for its retry after Typesense restarted, an event given up on as a
dead letter, a rebuild in progress. In that window the index still lists a reader whose share was
revoked, and a hit would hand them the title, address, tags and a snippet. So the API and the MCP
server never search the index directly: `search.Searcher` runs the filtered query, then asks the
document service -- the same policy as opening a document -- which hits the person may read now,
and withholds the rest. One query for a page of at most fifty ids. While the index is behind, a
page can come back shorter than asked and the counts still include stale documents beyond the
page; a withheld hit is logged, since it means the index needs attention.

### The empty-set trap

A viewer with **no keys** must match **nothing**. Management is such a viewer by design — it has no
principal keys, and its routes keep it away from search anyway — and the filter must not depend on
the routes to be safe:

```go
switch {
case len(v.AclKeys) == 0:
    clauses = append(clauses, "acl_read:=__no_principals__")   // matches nothing, deliberately
default:
    clauses = append(clauses, "acl_read:=["+strings.Join(keys, ",")+"]")
}
```

Building the filter by string concatenation and letting an empty slice produce `acl_read:=[]` is the
obvious route to a total-disclosure bug, because Typesense ignores that clause, the failure mode is
"everything is visible", and nothing in a normal test catches it. Every developer touching this
path is one `len()` check away from it, so the branch is written explicitly and tested with a viewer
who has no keys.

There used to be a third branch, for an admin, that added no ACL clause at all. It went with the
admin role; there is no longer any viewer for whom the clause is skipped.

## Query construction

```
q:                 the user's text, or '*' to list everything
query_by:          title,tags,content
query_by_weights:  5,3,1
filter_by:         <acl> && status:=active [&& space:=[…]] [&& tags:=[…]] [&& path:=[…]]
facet_by:          space,tags
exclude_fields:    acl_read,acl_write
sort_by:           updated_at:desc     (only when q = '*')
```

Title matches beat tag matches beat body matches. When the query is `*` there is no relevance signal
to rank by, so results fall back to recency.

`acl_read` and `acl_write` are excluded from responses. They are needed for filtering and are nobody
else's business — returning them would hand any reader the full sharing graph of every document they
can read.

A path filter is a folder and what is beneath it: `engineering` returns `engineering/onboarding` and
never `engineering-old`. The index cannot say that itself. A non-exact filter on a string field
matches its words, and `-` and `/` separate words here, so the prefix match this used to be caught
`engineering-old` too. Instead the searcher asks Postgres for the folders at or under the one asked
for, and filters on those exactly. The names are only a filter: every hit is still confirmed against
Postgres, and a folder holding nothing returns nothing without a query.

Values interpolated into `filter_by` are escaped — backtick is Typesense's string delimiter inside
filter expressions, and a tag containing one would otherwise break out of its clause.

## Consistency

The index is updated by an outbox consumer, never inline with the request:

```
write → Postgres (change + event, one transaction) → worker → Typesense
```

A crash between the two leaves an unprocessed event, which is retried. The index converges; it does
not silently diverge. Writing to Typesense inside the request would mean a failed index write either
fails the user's save or leaves the document invisible — both worse.

Consequence: search is **eventually** consistent, typically within milliseconds. A document may be
absent from search for a moment after creation. Reads by id and by address go to Postgres and are
immediately consistent, which is what matters for an agent that just wrote a document and wants to
read it back.

Events that change visibility without changing content — a share, a revoke, a group grant, a new
owner — reindex the document too. Missing that is how a revoked grant stays searchable. A
quarantine needs nothing of its own here: it moves the document's grants aside, and the revocation
reindexes it with only its owner's key.

`codna reindex` rebuilds the collection from Postgres into a new collection and swaps the alias, so
a rebuild never leaves a window with an empty index. The worker keeps indexing through the alias
while the rebuild runs -- into the collection about to be replaced -- so once the new one is live,
every document an event touched since the rebuild began is rewritten from Postgres. Without that, a
share revoked or a document deleted mid-rebuild would come back with the swap.

## Relatedness

Candidate generation for link suggestions ([linking.md](linking.md#suggested-links)), in order of
signal strength:

**1 · Vector similarity** — not built. The passages' vectors are there where search by meaning is
on; link suggestions do not ask them yet.

```
vector_query: embedding:([], id: <document id>, k: 20)
filter_by:    <acl> && status:=active
```

Finds documents that discuss the same thing in different words, which nothing else here can.

**2 · Tag overlap** — Postgres, against the GIN index:

```sql
SELECT id, cardinality(ARRAY(SELECT unnest(tags) INTERSECT SELECT unnest($2::text[]))) AS overlap
FROM documents
WHERE tags && $2 AND id <> $1 AND deleted_at IS NULL
ORDER BY overlap DESC LIMIT 20
```

**3 · Co-citation** — documents frequently linked alongside this one:

```sql
SELECT b.target_id, count(*) AS together
FROM document_links a
JOIN document_links b ON a.source_id = b.source_id AND b.target_id <> a.target_id
WHERE a.target_id = $1 AND b.target_id IS NOT NULL
GROUP BY b.target_id ORDER BY together DESC LIMIT 20
```

Two documents cited together by several others are usually related even with no vocabulary in
common — this is the signal that survives when an organization's jargon does not match its writing.

Results are merged, deduplicated, and ACL-filtered before any suggestion is stored. Suggesting a
link to a document the user cannot see would leak its existence and its title.

## Search by meaning

> Status: built ([adr/0064](adr/0064-search-also-finds-pages-by-meaning.md)). Off until management
> switches it on.

Words find a page that uses them. Where management switches it on, search also finds pages by
what they mean: a question finds the page that says the same in other words, or in another
language. Switching it on sends every page's text, once, and each query after, to the embedding
model's provider. That is why it is a switch, and off on a new instance.

### Passages and vectors

A page is cut into **passages** at its headings, about 1,600 characters each, and each passage
carries the headings above it. One vector over a 5,000-word runbook averages every topic it covers
into something that matches nothing well; a passage is about one thing.

Each passage is embedded by Gemini (`gemini-embedding-2` unless management names another Gemini
embedding model) on the instance's key, into 768 numbers, with the page's title. Passages live in
a collection of their own beside the pages:

```json
{
  "name": "codna_documents_passages",
  "fields": [
    { "name": "document_id", "type": "string",   "facet": true },
    { "name": "passage",     "type": "int32"    },
    { "name": "content",     "type": "string",   "index": false, "optional": true },
    { "name": "space",       "type": "string",   "facet": true },
    { "name": "status",      "type": "string",   "facet": true },
    { "name": "acl_read",    "type": "string[]" },
    { "name": "embedding",   "type": "float[]",  "num_dim": 768 }
  ]
}
```

Passages carry their own `acl_read`, copied from the page. A vector query that skipped the ACL
filter because "it only returns fragments" would be leaking the most quotable part of a hidden
document. Every reindex of a page brings its passages' `acl_read`, space and status in step, so
they cannot outlive a revoked grant, and a deleted page's passages go with it.

### The worker

A worker embeds, in the background, every active page whose text or title is not embedded as it
reads now, ten at a time, the most lately changed first. Switched on for the first time, that is
every page there is. `document_embeddings` in Postgres says which text of each page was embedded,
by which model; the vectors themselves are derived, and can be dropped and made again.

A page the model refuses keeps the reason and is tried again in an hour. With no Gemini key, or
with the month's model budget spent, nothing is embedded and nothing fails: pages wait.

### A search

A search with text asks twice: the words, as above, and the query's vector against the passages
the person can read, one passage a page, nearest first. Passages farther than a set distance are
left out (0.45 unless management sets another): the nearest passage to any query is not always
about it.

The best fifty of each list are merged by a score that adds two things:

- **How close the page's nearest passage is:** 1 for a passage the same as the query, falling to 0
  at the distance past which passages are left out.
- **Whether the page has every word of the query:** 0.25 for the first of the word results, less
  down their list (the eleventh counts half). A page with only some of the words gets nothing for
  them. Where no page has every word, the word search drops words until some page matches, and
  what it finds then has one common word of a question's five, or three scattered through an
  hour's transcript: the best a search by words can do, and no sign the page is about the query.

So a page found both ways comes first; a page that only has the words comes after one plainly
about the query and before one barely close enough; and a page with some of the words is placed by
its meaning alone, or last when it is not close at all.

Raw material counts as 0.03 farther than it measures. A question in a person's own words lies a
little closer to talk in the same words than to the page written from it, and a long transcript
has many passages to be close with. Between two pages about as close, the one somebody wrote comes
first; a transcript that is plainly the closest still leads.

- A page found by meaning, with none or only some of the query's words, has `by_meaning` set, and
  its snippet is the passage that matched, as plain text.
- The query's other filters (folder, tags, check) hold for what meaning finds too.
- Every hit is confirmed against Postgres before it is shown, as ever.
- When the query cannot be embedded, or no passage is close, the search is by words alone. It
  never fails for want of a vector.
- A query's vector is remembered for ten minutes, so paging and asking again cost nothing more.
- `words=true` on `GET /api/search` keeps a search to words. The search box that looks as someone
  types uses it: half a word has no meaning to embed.

### Management's switch

`GET /api/manage/search` answers the settings, how many pages there are and how many are embedded,
how many failed and why the last did, why nothing can be embedded now if so, and what embedding
cost this month, for pages and for queries. `PATCH` it with `meaning_on`, `meaning_model` and
`meaning_within`. Switching it on is refused, with the reason, where there is no Gemini key or no
budget left.

Embedding is counted against the instance's monthly model budget
([automations.md](automations.md#asking-a-model)) at the model's list price.

## Operations

| Command | Does |
|---|---|
| `codna reindex` | Rebuild into a new collection, swap the alias, catch up on what changed meanwhile |

A per-space rebuild and a `codna search --as <user>` for checking what someone sees are not built.
