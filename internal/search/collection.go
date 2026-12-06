// Package search maintains the Typesense index.
//
// The index is derived, never authoritative: it can be dropped and rebuilt
// from Postgres at any time. Its one hard requirement is that it must never
// show somebody a document they cannot open.
package search

import (
	"github.com/typesense/typesense-go/v3/typesense/api"
	"github.com/typesense/typesense-go/v3/typesense/api/pointer"
)

// DocumentsCollection is the logical name callers use. Reindexing builds a new
// physical collection and repoints this alias, so a rebuild never leaves a
// window where the index is empty.
const DocumentsCollection = "codna_documents"

// IndexedDocument is exactly what is written to Typesense.
type IndexedDocument struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	Excerpt   string   `json:"excerpt"`
	Space     string   `json:"space"`
	Path      string   `json:"path"`
	Slug      string   `json:"slug"`
	Address   string   `json:"address"`
	Tags      []string `json:"tags"`
	Status    string   `json:"status"`
	CreatedBy string   `json:"created_by"`
	// CheckState is where a wiki page's check stands when it was indexed
	// (docs/adr/0056): checked, expired, outdated or unchecked; empty
	// outside the wiki. A check running out is written by the hourly run
	// that tells of it, so it can lag by up to an hour.
	CheckState string `json:"check_state,omitempty"`

	// AclRead carries the same grants as document_access, as opaque principal
	// keys ("user:<uuid>", "group:<uuid>"). Filtering on these inside Typesense
	// -- rather than discarding results afterwards -- is what keeps `found`
	// counts, pagination, and facet counts honest. A member must not be able to
	// infer that a document exists from a gap in the numbers.
	//
	// Group keys are stored unexpanded: expanding membership at index time
	// would mean reindexing every document a group can see whenever somebody
	// joins it.
	AclRead  []string `json:"acl_read"`
	AclWrite []string `json:"acl_write"`

	Version   int32 `json:"version"`
	CreatedAt int64 `json:"created_at"`
	UpdatedAt int64 `json:"updated_at"`
}

// CollectionSchema describes the documents collection.
func CollectionSchema(name string) *api.CollectionSchema {
	field := func(n, t string, opts ...func(*api.Field)) api.Field {
		f := api.Field{Name: n, Type: t}
		for _, o := range opts {
			o(&f)
		}
		return f
	}
	facet := func(f *api.Field) { f.Facet = pointer.True() }
	sortable := func(f *api.Field) { f.Sort = pointer.True() }
	optional := func(f *api.Field) { f.Optional = pointer.True() }
	unindexed := func(f *api.Field) { f.Index = pointer.False() }

	return &api.CollectionSchema{
		Name: name,
		// Recency is the only sensible ranking when there is no query to rank by.
		DefaultSortingField: pointer.String("updated_at"),
		// Splitting on these means a search for "deploy" finds
		// ops/deploy-runbook -- paths and slugs are how people refer to
		// documents out loud.
		TokenSeparators: &[]string{"-", "_", "/", "."},
		Fields: []api.Field{
			field("id", "string"),
			field("title", "string", sortable),
			field("content", "string"),
			field("excerpt", "string", unindexed, optional),
			field("space", "string", facet),
			field("path", "string", facet, optional),
			field("slug", "string"),
			field("address", "string", unindexed, optional),
			field("tags", "string[]", facet, optional),
			field("status", "string", facet),
			field("created_by", "string", facet),
			field("check_state", "string", facet, optional),
			field("acl_read", "string[]"),
			field("acl_write", "string[]", optional),
			field("version", "int32", optional),
			field("created_at", "int64", sortable),
			field("updated_at", "int64", sortable),
		},
	}
}
