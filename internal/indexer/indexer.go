// Package indexer keeps Typesense in step with Postgres.
//
// It is an outbox consumer, never called from the write path: a failed index
// write must not fail a user's save, and a save that succeeded must not leave
// a document invisible with nothing recording that it should not be.
package indexer

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

type Indexer struct {
	store  *store.Store
	search *search.Client
}

func New(st *store.Store, sc *search.Client) *Indexer {
	return &Indexer{store: st, search: sc}
}

func (i *Indexer) Name() string { return "indexer" }

// Handles covers content changes and visibility changes alike.
//
// The access events matter as much as the document ones: a revoked grant that
// does not reindex stays searchable, which is a disclosure rather than a
// staleness bug.
func (i *Indexer) Handles(eventType string) bool {
	switch eventType {
	case "document.created", "document.updated", "document.moved",
		"document.deleted", "document.restored",
		// The owner's key is on the document: a new owner is a new reader.
		"document.transferred",
		// Where a wiki page's check stands is filtered on (docs/adr/0056).
		"document.checked",
		"access.granted", "access.revoked", "access.changed":
		return true
	}
	return false
}

func (i *Indexer) Handle(ctx context.Context, ev outbox.Event) error {
	// A comment is not part of its page's text or its audience
	// (docs/adr/0048): nothing in the index changes.
	if ev.DocumentID == nil || ev.Type == "comment.created" {
		return nil
	}
	return i.Reindex(ctx, *ev.DocumentID)
}

// Reindex brings one document's index entry back in step with Postgres.
//
// Exported for changes that alter who can see a document without touching the
// document itself -- deleting a group being the case that exists. Those have
// no document event to ride on, and until the entry is rewritten a former
// member still finds it in search.
func (i *Indexer) Reindex(ctx context.Context, id uuid.UUID) error {
	row, err := i.store.GetDocument(ctx, id)
	if err != nil {
		if store.IsNotFound(err) {
			// Hard-deleted between the event and now. Removing is idempotent.
			return i.remove(ctx, id)
		}
		return fmt.Errorf("load document: %w", err)
	}

	// Tombstones leave the index entirely. A deleted_at filter somebody
	// forgets to apply is a disclosure; an absent document cannot leak.
	if row.DeletedAt != nil {
		return i.remove(ctx, id)
	}

	doc, err := i.build(ctx, row)
	if err != nil {
		return err
	}
	if err := i.search.Index(ctx, doc); err != nil {
		return err
	}
	// Its passages, where search by meaning made any (docs/adr/0064), carry
	// who can read it too: a share revoked reaches them with the page.
	return i.search.SyncPassages(ctx, doc)
}

// remove takes a page out of the index, and its passages with it.
func (i *Indexer) remove(ctx context.Context, id uuid.UUID) error {
	if err := i.search.Remove(ctx, id.String()); err != nil {
		return err
	}
	return i.search.RemovePassages(ctx, id.String())
}

// Build renders a document row as an index entry. Exported so `codna reindex`
// uses exactly the same construction as the live path -- a rebuild that
// computed ACLs differently would be worse than no rebuild at all.
func (i *Indexer) Build(ctx context.Context, row sqlcgen.Document) (search.IndexedDocument, error) {
	return i.build(ctx, row)
}

func (i *Indexer) build(ctx context.Context, row sqlcgen.Document) (search.IndexedDocument, error) {
	grants, err := i.store.GrantsForDocument(ctx, row.ID)
	if err != nil {
		return search.IndexedDocument{}, fmt.Errorf("load grants: %w", err)
	}

	// The creator's key is added explicitly. Postgres treats creator access as
	// implicit via created_by, but the index has no such concept -- it only
	// knows acl_read. Omitting this would hide every document from the person
	// who wrote it.
	readKeys := []string{domain.NewAclKey(domain.PrincipalUser, row.CreatedBy).String()}
	writeKeys := []string{domain.NewAclKey(domain.PrincipalUser, row.CreatedBy).String()}

	for _, g := range grants {
		key := domain.NewAclKey(domain.PrincipalType(g.PrincipalType), g.PrincipalID).String()
		readKeys = append(readKeys, key)
		if domain.Permission(g.Permission) == domain.PermissionWrite {
			writeKeys = append(writeKeys, key)
		}
	}

	addr := domain.Address{Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug}

	// A page's images and files are found by their captions and names, never
	// by their bytes (docs/adr/0015).
	content := markdown.PlainText(row.Content)
	words := []string{content, markdown.Captions(row.Content)}
	files, err := i.store.AttachmentsForDocument(ctx, row.ID)
	if err != nil {
		return search.IndexedDocument{}, fmt.Errorf("load files: %w", err)
	}
	for _, f := range files {
		words = append(words, markdown.FileWords(f.Name))
	}
	content = strings.TrimSpace(strings.Join(words, " "))

	// Where a wiki page's check stands, to filter on (docs/adr/0056).
	var checkState string
	if addr.Space == domain.SpaceWiki {
		if checkState, err = i.store.DocumentCheckState(ctx, sqlcgen.DocumentCheckStateParams{
			DocumentID: row.ID, At: time.Now(),
		}); err != nil {
			return search.IndexedDocument{}, fmt.Errorf("load check: %w", err)
		}
	}

	return search.IndexedDocument{
		ID:      row.ID.String(),
		Title:   row.Title,
		Content: content,
		Excerpt: markdown.Excerpt(row.Content, 240),
		Space:   string(row.Space),
		Path:    row.Path,
		Slug:    row.Slug,
		Address: addr.String(),
		Tags:    row.Tags,
		Status:  string(row.Status),

		CreatedBy:  row.CreatedBy.String(),
		CheckState: checkState,
		AclRead:    readKeys,
		AclWrite:   writeKeys,

		Version:   row.Version,
		CreatedAt: row.CreatedAt.Unix(),
		UpdatedAt: row.UpdatedAt.Unix(),
	}, nil
}
