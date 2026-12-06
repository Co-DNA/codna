package document

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Event types written to the outbox.
const (
	EventCreated  = "document.created"
	EventUpdated  = "document.updated"
	EventMoved    = "document.moved"
	EventDeleted  = "document.deleted"
	EventRestored = "document.restored"
)

type Service struct {
	store *store.Store
	// purgeAfter is how long a tombstone survives before it is eligible for
	// hard deletion.
	purgeAfter time.Duration
	now        func() time.Time
}

type Option func(*Service)

func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }
func WithPurgeAfter(d time.Duration) Option { return func(s *Service) { s.purgeAfter = d } }

func New(st *store.Store, opts ...Option) *Service {
	s := &Service{store: st, purgeAfter: 720 * time.Hour, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

/* ----------------------------------------------------------------- reads -- */

// Get resolves a document by id or by address ("wiki:engineering/onboarding").
//
// A document the actor cannot read is reported as not found, never forbidden:
// confirming existence would leak the document and usually its title.
func (s *Service) Get(ctx context.Context, actor domain.Actor, ref string) (Document, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return Document{}, err
	}
	if !domain.CanRead(actor, factsFrom(row, acc)) {
		return Document{}, domain.DeniedRead("document")
	}
	return toDocument(row, actor, acc), nil
}

// ListFilter narrows a listing. Visibility is applied in SQL, not afterwards.
type ListFilter struct {
	Space *domain.Space
	// PathPrefix names a folder: that folder and everything beneath it. It
	// is a folder, not a string prefix -- "engineering" never matches
	// "engineering-old". With PathExact, the folder itself and nothing beneath.
	PathPrefix string
	PathExact  bool
	Tags       []string
	Status     *domain.DocumentStatus
	// Check is where a wiki page's check stands (docs/adr/0056): checked,
	// expired, outdated or unchecked. Empty lists pages whatever it is.
	Check string
	// Sort is "" or "updated" for newest first, or "title".
	Sort   string
	Limit  int32
	Offset int32
	// SavedBy keeps the pages one of these last saved: whoever wrote the
	// version that stands, or made the page when no one has saved it since.
	// Nil is anyone. The skills a caller is told to follow are asked for by
	// it (docs/adr/0022).
	SavedBy []uuid.UUID
	// IncludeDeleted surfaces tombstones alongside live documents. Only
	// export asks for this: anywhere else it would undo what deleting a
	// document meant.
	IncludeDeleted bool
	// OnlyDeleted lists tombstones alone: the documents the actor could
	// restore. Visibility is the same rule as for live documents, which is
	// exactly the set restore allows, so it leaks nothing.
	OnlyDeleted bool
}

// Sort orders a listing accepts.
const (
	SortUpdated = "updated"
	SortTitle   = "title"
)

// MaxListLimit is the most documents one listing returns. Asking for more
// gets this many, and the listing says there are more: a request for 300 that
// quietly came back as 50 read as "this folder holds 50".
const MaxListLimit = 200

func (s *Service) List(ctx context.Context, actor domain.Actor, f ListFilter) ([]Document, error) {
	docs, _, err := s.ListPage(ctx, actor, f)
	return docs, err
}

// ListPage is List, also saying whether the listing goes on past this page:
// the next page starts at f.Offset + len(docs).
func (s *Service) ListPage(ctx context.Context, actor domain.Actor, f ListFilter) ([]Document, bool, error) {
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = 50
	case limit > MaxListLimit:
		limit = MaxListLimit
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	switch f.Sort {
	case "", SortUpdated, SortTitle:
	default:
		return nil, false, domain.Invalid("unknown sort %q (updated or title)", f.Sort)
	}
	params := sqlcgen.ListVisibleDocumentsParams{
		ActorID:        actor.ID,
		GroupIds:       actor.GroupIDs,
		Tags:           orEmpty(f.Tags),
		IncludeDeleted: f.IncludeDeleted || f.OnlyDeleted,
		OnlyDeleted:    f.OnlyDeleted,
		PathExact:      f.PathExact,
		SavedBy:        f.SavedBy,
		SortBy:         f.Sort,
		// One past the page, to learn whether there is another.
		RowLimit:  limit + 1,
		RowOffset: f.Offset,
	}
	if f.Space != nil {
		space := sqlcgen.Space(*f.Space)
		params.Space = &space
	}
	if f.Check != "" {
		switch f.Check {
		case "checked", "expired", "outdated", "unchecked":
		default:
			return nil, false, domain.Invalid("unknown check %q (checked, expired, outdated or unchecked)", f.Check)
		}
		params.CheckState = &f.Check
	}
	if f.Status != nil {
		status := sqlcgen.DocumentStatus(*f.Status)
		params.Status = &status
	}
	if f.PathExact || f.PathPrefix != "" {
		prefix := domain.NormalizePath(f.PathPrefix)
		params.PathPrefix = &prefix
	}

	rows, err := s.store.ListVisibleDocuments(ctx, params)
	if err != nil {
		return nil, false, fmt.Errorf("list documents: %w", err)
	}
	more := len(rows) > int(limit)
	if more {
		rows = rows[:limit]
	}

	// One batched grant lookup rather than one per document.
	accessByDoc, err := s.accessFor(ctx, ids(rows))
	if err != nil {
		return nil, false, err
	}

	out := make([]Document, 0, len(rows))
	for _, row := range rows {
		out = append(out, toDocument(row, actor, accessByDoc[row.ID]))
	}
	return out, more, nil
}

// Readable says which of ids the actor may read now, by the same policy as
// Get. Search confirms each page of hits with it: the index converges on
// Postgres but can lag behind it, and a hit for a document whose share was
// just revoked would still hand over its title and a snippet. An id that no
// longer exists is simply absent.
func (s *Service) Readable(ctx context.Context, actor domain.Actor, docIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := make(map[uuid.UUID]bool, len(docIDs))
	if len(docIDs) == 0 {
		return out, nil
	}
	rows, err := s.store.DocumentFactsByIDs(ctx, docIDs)
	if err != nil {
		return nil, fmt.Errorf("load documents: %w", err)
	}
	accessByDoc, err := s.accessFor(ctx, docIDs)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		acc := accessByDoc[row.ID]
		facts := domain.DocumentFacts{
			ID:          row.ID,
			Space:       domain.Space(row.Space),
			Status:      domain.DocumentStatus(row.Status),
			CreatedBy:   row.CreatedBy,
			Deleted:     row.DeletedAt != nil,
			Quarantined: row.QuarantinedAt != nil,
			Grants:      acc.grants,
			Sources:     acc.sources,
		}
		if domain.CanRead(actor, facts) {
			out[row.ID] = true
		}
	}
	return out, nil
}

// FoldersUnder lists the folder and every folder beneath it that holds a
// live document, in any space. Search filters on these exactly. It says
// nothing about who may read what is in them: the folder names are only a
// filter, and every hit is still confirmed by Readable.
func (s *Service) FoldersUnder(ctx context.Context, folder string) ([]string, error) {
	folder = domain.NormalizePath(folder)
	if folder == "" {
		return nil, domain.Invalid("no folder given")
	}
	paths, err := s.store.FoldersUnder(ctx, folder)
	if err != nil {
		return nil, fmt.Errorf("folders under %s: %w", folder, err)
	}
	return paths, nil
}

/* ---------------------------------------------------------------- writes -- */

// Create writes a new document, its first revision, and a document.created
// event, in one transaction.
func (s *Service) Create(ctx context.Context, actor domain.Actor, in CreateInput) (Document, error) {
	if !in.Space.Valid() {
		return Document{}, domain.Invalid("unknown space %q", in.Space)
	}
	if d := domain.ExplainCreate(actor, in.Space); !d.Allowed {
		return Document{}, domain.Denied("create in "+string(in.Space), d)
	}

	// A --- block at the top of the text is the page's frontmatter: taken
	// off, with the title, tags and status it names unless they were given.
	if err := markdown.PlainValues(in.FrontmatterExtra); err != nil {
		return Document{}, domain.Invalid("nothing was saved: the frontmatter %s", err)
	}
	if err := noNUL(in.Title, in.Content); err != nil {
		return Document{}, err
	}
	content, extra, tags, status := in.Content, in.FrontmatterExtra, in.Tags, in.Status
	title := in.Title
	header, err := takeHeader(in.Space, in.Content, in.HeaderIsFrontmatter)
	if err != nil {
		return Document{}, err
	}
	if header != nil {
		content = header.body
		extra = withHeader(in.FrontmatterExtra, header.front.Extra)
		if title == "" {
			title = header.front.Title
		}
		if len(tags) == 0 {
			tags = header.front.Tags
		}
		if status == "" {
			status = domain.DocumentStatus(header.front.Status)
		}
	}

	if title == "" {
		title = markdown.InferTitle(content, "Untitled")
	}
	slug := in.Slug
	if slug == "" {
		slug = domain.Slugify(title)
	} else {
		slug = domain.Slugify(slug)
	}
	if slug == "" {
		return Document{}, domain.Invalid("title %q produces an empty slug", title)
	}

	if status == "" {
		status = domain.StatusActive
	}
	if !status.Valid() {
		return Document{}, domain.Invalid("unknown status %q", status)
	}

	row := sqlcgen.CreateDocumentParams{
		ID:               domain.NewID(),
		Space:            sqlcgen.Space(in.Space),
		Path:             domain.NormalizePath(in.Path),
		Slug:             slug,
		Title:            title,
		Content:          content,
		FrontmatterExtra: encodeJSONMap(extra),
		Tags:             normalizeTags(tags),
		Status:           sqlcgen.DocumentStatus(status),
		ContentHash:      contentHash(title, content, tags),
		CreatedBy:        actor.ID,
	}

	var created sqlcgen.Document
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		created, err = q.CreateDocument(ctx, row)
		if err != nil {
			return err
		}
		rev, err := s.writeRevision(ctx, q, created, actor, "create", in.ChangeSummary)
		if err != nil {
			return err
		}
		return s.appendEvent(ctx, q, EventCreated, created, actor, &rev.ID, nil)
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			addr := domain.Address{Space: in.Space, Path: row.Path, Slug: slug}
			return Document{}, domain.Conflict("a document already exists at %s", addr)
		}
		return Document{}, fmt.Errorf("create document: %w", err)
	}
	return toDocument(created, actor, access{}), nil
}

// Update edits a document in place, writing a revision and an event.
//
// A write that changes nothing is a no-op: agents re-submitting identical
// content should not inflate the history this design exists to keep readable.
func (s *Service) Update(ctx context.Context, actor domain.Actor, ref string, in UpdateInput) (Document, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return Document{}, err
	}
	facts := factsFrom(row, acc)
	if !domain.CanRead(actor, facts) {
		return Document{}, domain.DeniedRead("document")
	}
	if d := domain.ExplainWrite(actor, facts); !d.Allowed {
		return Document{}, domain.Denied("edit this document", d)
	}
	if err := s.memoryGuard(ctx, actor, row.ID, "edit this document"); err != nil {
		return Document{}, err
	}

	if in.FrontmatterExtra != nil {
		if err := markdown.PlainValues(*in.FrontmatterExtra); err != nil {
			return Document{}, domain.Invalid("nothing was saved: the frontmatter %s", err)
		}
	}
	for _, text := range []*string{in.Title, in.Content} {
		if text != nil {
			if err := noNUL(*text); err != nil {
				return Document{}, err
			}
		}
	}

	// A --- block at the top of new text is the page's frontmatter, as on
	// create; what it names stands in for a title, tags or status not given.
	var header *fromHeader
	if in.Content != nil {
		if header, err = takeHeader(domain.Space(row.Space), *in.Content, in.HeaderIsFrontmatter); err != nil {
			return Document{}, err
		}
	}
	if header != nil {
		if in.Title == nil && header.front.Title != "" {
			in.Title = &header.front.Title
		}
		if in.Tags == nil && header.front.Tags != nil {
			in.Tags = &header.front.Tags
		}
		if in.Status == nil && header.front.Status != "" {
			s := domain.DocumentStatus(header.front.Status)
			in.Status = &s
		}
		given := map[string]any{}
		if in.FrontmatterExtra != nil {
			given = *in.FrontmatterExtra
		}
		extra := withHeader(given, header.front.Extra)
		in.Content, in.FrontmatterExtra = &header.body, &extra
	}

	next := row
	if in.Title != nil {
		next.Title = *in.Title
	}
	if in.Content != nil {
		next.Content = *in.Content
	}
	if in.Tags != nil {
		next.Tags = normalizeTags(*in.Tags)
	}
	if in.Status != nil {
		if !in.Status.Valid() {
			return Document{}, domain.Invalid("unknown status %q", *in.Status)
		}
		next.Status = sqlcgen.DocumentStatus(*in.Status)
	}
	if in.FrontmatterExtra != nil {
		next.FrontmatterExtra = encodeJSONMap(*in.FrontmatterExtra)
	}
	next.ContentHash = contentHash(next.Title, next.Content, next.Tags)

	if unchanged(row, next) {
		return toDocument(row, actor, acc), nil
	}

	var updated sqlcgen.Document
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		updated, err = q.UpdateDocumentContent(ctx, sqlcgen.UpdateDocumentContentParams{
			ID:               row.ID,
			Title:            next.Title,
			Content:          next.Content,
			FrontmatterExtra: next.FrontmatterExtra,
			Tags:             next.Tags,
			Status:           next.Status,
			ContentHash:      next.ContentHash,
			UpdatedBy:        &actor.ID,
			ExpectedVersion:  in.ExpectedVersion,
		})
		if err != nil {
			return err
		}
		rev, err := s.writeRevision(ctx, q, updated, actor, changeKind(row, next), in.ChangeSummary)
		if err != nil {
			return err
		}
		return s.appendEvent(ctx, q, EventUpdated, updated, actor, &rev.ID, nil)
	})
	if err != nil {
		if store.IsNotFound(err) {
			// The row exists -- it was read above -- so no rows updated means
			// the version check failed.
			if in.ExpectedVersion != nil {
				return Document{}, fmt.Errorf(
					"document changed since version %d was read: %w",
					*in.ExpectedVersion, domain.ErrVersionConflict)
			}
			return Document{}, domain.ErrNotFound
		}
		return Document{}, fmt.Errorf("update document: %w", err)
	}
	return toDocument(updated, actor, acc), nil
}

// Move changes a document's address, recording the vacated one so links
// written against it can still be explained.
func (s *Service) Move(ctx context.Context, actor domain.Actor, ref string, target domain.Address) (Document, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return Document{}, err
	}
	facts := factsFrom(row, acc)
	if !domain.CanRead(actor, facts) {
		return Document{}, domain.DeniedRead("document")
	}
	if d := domain.ExplainMove(actor, facts); !d.Allowed {
		return Document{}, domain.Denied("move this document", d)
	}
	if err := s.memoryGuard(ctx, actor, row.ID, "move this document"); err != nil {
		return Document{}, err
	}
	if !target.Space.Valid() {
		return Document{}, domain.Invalid("unknown space %q", target.Space)
	}
	// Moving is not a way out of output: an agent's pages stay there, as
	// everything it creates does (adr/0021).
	if actor.WritesAsAgent() && target.Space != domain.SpaceOutput {
		reason := domain.ReasonAgentOutputOnly
		if actor.Unattended {
			reason = domain.ReasonUnattended
		}
		return Document{}, domain.Denied("move a page out of output", domain.Decision{Reason: reason})
	}

	target.Path = domain.NormalizePath(target.Path)
	target.Slug = domain.Slugify(target.Slug)
	if target.Slug == "" {
		return Document{}, domain.Invalid("target slug is empty")
	}

	previous := domain.Address{Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug}
	if previous == target {
		return toDocument(row, actor, acc), nil
	}

	var moved sqlcgen.Document
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		// Its own relative links are resolved from its folder, so they are
		// rewritten to reach the same documents from the new one -- in the
		// move's own revision, so no version of the document has them wrong.
		// Raw is the exception: its content is evidence and is never rewritten.
		// So are the links in its frontmatter (adr/0049).
		content, extra, rebased := row.Content, row.FrontmatterExtra, 0
		if !domain.Space(row.Space).Immutable() {
			locate := locator(ctx, q, row.ID, target, func(doc sqlcgen.Document) (bool, error) {
				acc, err := s.accessFor(ctx, []uuid.UUID{doc.ID})
				if err != nil {
					return false, err
				}
				return domain.CanRead(actor, factsFrom(doc, acc[doc.ID])), nil
			})
			var err error
			content, rebased, err = markdown.RebaseLinks(row.Content, previous, target, locate)
			if err != nil {
				return fmt.Errorf("rebase links: %w", err)
			}
			front, changed, err := markdown.MapFrontmatterStrings(decodeJSONMap(row.FrontmatterExtra), func(s string) (string, error) {
				out, n, err := markdown.RebaseLinks(s, previous, target, locate)
				rebased += n
				return out, err
			})
			if err != nil {
				return fmt.Errorf("rebase frontmatter links: %w", err)
			}
			if changed {
				extra = encodeJSONMap(front)
			}
		}

		var err error
		moved, err = q.MoveDocument(ctx, sqlcgen.MoveDocumentParams{
			ID: row.ID, Space: sqlcgen.Space(target.Space),
			Path: target.Path, Slug: target.Slug, UpdatedBy: &actor.ID,
			Content: content, ContentHash: contentHash(row.Title, content, row.Tags),
			Version: row.Version, FrontmatterExtra: extra,
		})
		if err != nil {
			return err
		}
		summary := ""
		if rebased > 0 {
			summary = fmt.Sprintf("Rebased %s after the move from %s to %s",
				plural(rebased, "relative link"), previous, target)
		}
		rev, err := s.writeRevision(ctx, q, moved, actor, "move", summary)
		if err != nil {
			return err
		}
		// The vacated address, so a stale link can be reported as "points at
		// X, which moved to Y" rather than merely "stale".
		if err := q.RecordPathHistory(ctx, sqlcgen.RecordPathHistoryParams{
			ID: domain.NewID(), DocumentID: row.ID,
			Space: row.Space, Path: row.Path, Slug: row.Slug,
			ValidFrom: row.UpdatedAt, RevisionID: &rev.ID,
		}); err != nil {
			return err
		}
		return s.appendEvent(ctx, q, EventMoved, moved, actor, &rev.ID, map[string]any{
			"from": previous.String(), "to": target.String(),
		})
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			return Document{}, domain.Conflict("a document already exists at %s", target)
		}
		if store.IsNotFound(err) {
			// The row was read above, so no row moved means it changed in
			// between, and the links were rebased from a body that is gone.
			return Document{}, fmt.Errorf("document changed while it was being moved: %w",
				domain.ErrVersionConflict)
		}
		return Document{}, fmt.Errorf("move document: %w", err)
	}
	return toDocument(moved, actor, acc), nil
}

// locator says where the document an address names lives now, for rebasing
// the links of a document that is moving to movingTo. It reads addresses the
// way the link graph does (linkgraph.Resolver.resolve): the document living
// there, else the one that most recently moved away from there, else nothing,
// in which case the address stands as written.
func locator(ctx context.Context, q *sqlcgen.Queries, moving uuid.UUID, movingTo domain.Address, readable func(sqlcgen.Document) (bool, error)) func(domain.Address) (domain.Address, error) {
	return func(addr domain.Address) (domain.Address, error) {
		params := sqlcgen.GetDocumentByAddressParams{
			Space: sqlcgen.Space(addr.Space), Path: addr.Path, Slug: addr.Slug,
		}
		doc, err := q.GetDocumentByAddress(ctx, params)
		if err == nil {
			if doc.ID == moving {
				return movingTo, nil
			}
			return addr, nil
		}
		if !store.IsNotFound(err) {
			return domain.Address{}, err
		}

		doc, err = q.GetDocumentByHistoricAddress(ctx, sqlcgen.GetDocumentByHistoricAddressParams(params))
		if err == nil {
			if doc.ID == moving {
				return movingTo, nil
			}
			// Where a page went is told only to someone who may read it: the
			// link is the mover's, but the page it once reached may not be,
			// and its new folder and name can say what it is about. Left as
			// written, the link still opens it for whoever may.
			ok, err := readable(doc)
			if err != nil {
				return domain.Address{}, err
			}
			if !ok {
				return addr, nil
			}
			return domain.Address{Space: domain.Space(doc.Space), Path: doc.Path, Slug: doc.Slug}, nil
		}
		if !store.IsNotFound(err) {
			return domain.Address{}, err
		}
		return addr, nil
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// Delete tombstones a document. The row and its full history survive; inbound
// links become broken and their authors are asked what to do.
func (s *Service) Delete(ctx context.Context, actor domain.Actor, ref string) error {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return err
	}
	facts := factsFrom(row, acc)
	if !domain.CanRead(actor, facts) {
		return domain.DeniedRead("document")
	}
	if d := domain.ExplainDelete(actor, facts); !d.Allowed {
		return domain.Denied("delete this document", d)
	}
	if err := s.memoryGuard(ctx, actor, row.ID, "delete this document"); err != nil {
		return err
	}

	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		deleted, err := q.SoftDeleteDocument(ctx, sqlcgen.SoftDeleteDocumentParams{
			ID: row.ID, UpdatedBy: &actor.ID,
			Retention: pgtype.Interval{Microseconds: s.purgeAfter.Microseconds(), Valid: true},
		})
		if err != nil {
			return err
		}
		rev, err := s.writeRevision(ctx, q, deleted, actor, "delete", "")
		if err != nil {
			return err
		}
		return s.appendEvent(ctx, q, EventDeleted, deleted, actor, &rev.ID, nil)
	})
}

// Restore clears a tombstone. Available to anyone who could read the document
// before it was deleted -- see docs/permissions.md.
func (s *Service) Restore(ctx context.Context, actor domain.Actor, ref string) (Document, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return Document{}, err
	}
	facts := factsFrom(row, acc)
	// Whether there is a page here is answered first, as reading answers it:
	// to someone who could not read it were it live, there is none. Asked in
	// the other order, "it is not deleted" and "agents restore nothing" told
	// a stranger that a private page lives at the address.
	if live := facts; !actor.IsManagement() {
		live.Deleted = false
		if !domain.CanRead(actor, live) {
			return Document{}, domain.DeniedRead("document")
		}
	}
	if d := domain.ExplainRestore(actor, facts); !d.Allowed {
		// A denied restore on a document the actor cannot see must not confirm
		// it exists.
		if d.Reason == domain.ReasonNoGrant || d.Reason == domain.ReasonConnectionData {
			return Document{}, domain.DeniedRead("document")
		}
		return Document{}, domain.Denied("restore this document", d)
	}
	if err := s.memoryGuard(ctx, actor, row.ID, "restore this document"); err != nil {
		return Document{}, err
	}

	var restored sqlcgen.Document
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		restored, err = q.RestoreDocument(ctx, sqlcgen.RestoreDocumentParams{
			ID: row.ID, UpdatedBy: &actor.ID,
		})
		if err != nil {
			return err
		}
		rev, err := s.writeRevision(ctx, q, restored, actor, "restore", "")
		if err != nil {
			return err
		}
		return s.appendEvent(ctx, q, EventRestored, restored, actor, &rev.ID, nil)
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			// Something else took the address while this was tombstoned.
			addr := domain.Address{Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug}
			return Document{}, domain.Conflict(
				"cannot restore: %s is now occupied by another document", addr)
		}
		return Document{}, fmt.Errorf("restore document: %w", err)
	}
	return toDocument(restored, actor, acc), nil
}

/* --------------------------------------------------------------- helpers -- */

// load resolves a reference and fetches the grants and sources needed for a
// policy check. Tombstoned documents are returned; the policy decides what may
// be done with them, because restore has to work.
func (s *Service) load(ctx context.Context, ref string) (sqlcgen.Document, access, error) {
	var (
		row sqlcgen.Document
		err error
	)

	if id, parseErr := uuid.Parse(ref); parseErr == nil {
		row, err = s.store.GetDocument(ctx, id)
	} else {
		addr, addrErr := domain.ParseAddress(ref)
		if addrErr != nil {
			return sqlcgen.Document{}, access{}, domain.Invalid("%q is not a document id or address", ref)
		}
		row, err = s.store.GetDocumentByAddress(ctx, sqlcgen.GetDocumentByAddressParams{
			Space: sqlcgen.Space(addr.Space), Path: addr.Path, Slug: addr.Slug,
		})
	}
	if err != nil {
		if store.IsNotFound(err) {
			return sqlcgen.Document{}, access{}, domain.ErrNotFound
		}
		return sqlcgen.Document{}, access{}, fmt.Errorf("load document: %w", err)
	}

	acc, err := s.accessFor(ctx, []uuid.UUID{row.ID})
	if err != nil {
		return sqlcgen.Document{}, access{}, err
	}
	return row, acc[row.ID], nil
}

// accessFor answers each page's grants and sources, in two lookups however
// many pages there are.
func (s *Service) accessFor(ctx context.Context, docIDs []uuid.UUID) (map[uuid.UUID]access, error) {
	out := map[uuid.UUID]access{}
	if len(docIDs) == 0 {
		return out, nil
	}
	rows, err := s.store.GrantsForDocuments(ctx, docIDs)
	if err != nil {
		return nil, fmt.Errorf("load grants: %w", err)
	}
	for _, r := range rows {
		a := out[r.DocumentID]
		a.grants = append(a.grants, domain.Grant{
			PrincipalType: domain.PrincipalType(r.PrincipalType),
			PrincipalID:   r.PrincipalID,
			Permission:    domain.Permission(r.Permission),
		})
		out[r.DocumentID] = a
	}
	sources, err := s.store.Sources(ctx, docIDs)
	if err != nil {
		return nil, err
	}
	for id, src := range sources {
		a := out[id]
		a.sources = src
		out[id] = a
	}
	return out, nil
}

func (s *Service) writeRevision(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Document, actor domain.Actor, kind, summary string) (sqlcgen.DocumentRevision, error) {
	var summaryPtr *string
	if summary != "" {
		summaryPtr = &summary
	}
	rev, err := q.CreateRevision(ctx, sqlcgen.CreateRevisionParams{
		ID: domain.NewID(), DocumentID: row.ID, Version: row.Version,
		Title: row.Title, Path: row.Path, Slug: row.Slug, Content: row.Content,
		Tags: row.Tags, FrontmatterExtra: row.FrontmatterExtra,
		ChangeKind: kind, ChangeSummary: summaryPtr, AuthorID: &actor.ID,
		Via: domain.ViaPtr(ctx, actor), AutomationID: domain.AutomationFrom(ctx),
	})
	if err != nil {
		return rev, err
	}
	// What an automation writes may hold data it got through a connection: the
	// page is marked with each, and read from now on only by those who may
	// see their data (docs/adr/0038). Tags, a status or a move carry none.
	if m, ok := domain.MarksFrom(ctx); ok && (kind == "create" || kind == "content" || kind == "rename") {
		if err := q.MarkSources(ctx, sqlcgen.MarkSourcesParams{
			DocumentID: row.ID, ConnectionIds: orNone(m.Connections), AutomationID: m.Automation, PageIds: orNone(m.Pages),
		}); err != nil {
			return rev, fmt.Errorf("mark where its data came from: %w", err)
		}
	}
	return rev, nil
}

// orNone is ids, or an empty list for a query's array rather than NULL.
func orNone(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}

func (s *Service) appendEvent(ctx context.Context, q *sqlcgen.Queries, eventType string, row sqlcgen.Document, actor domain.Actor, revisionID *uuid.UUID, payload map[string]any) error {
	// A write made by an automation carries how deep the cascade already is,
	// so a script that edits the document that triggered it cannot loop
	// forever. See outbox.MaxChainDepth.
	payload = outbox.StampChainDepth(ctx, payload)

	encoded := json.RawMessage(`{}`)
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		encoded = raw
	}
	_, err := q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: eventType, SubjectType: "document",
		SubjectID: &row.ID, DocumentID: &row.ID, ActorID: &actor.ID,
		RevisionID: revisionID, Payload: encoded,
	})
	return err
}

// contentHash detects no-op writes. Tags are included because retagging is a
// real change that should produce a revision.
func contentHash(title, content string, tags []string) []byte {
	h := sha256.New()
	h.Write([]byte(title))
	h.Write([]byte{0})
	h.Write([]byte(content))
	for _, t := range tags {
		h.Write([]byte{0})
		h.Write([]byte(t))
	}
	return h.Sum(nil)
}

func unchanged(before, after sqlcgen.Document) bool {
	return string(before.ContentHash) == string(after.ContentHash) &&
		before.Status == after.Status &&
		sameJSON(before.FrontmatterExtra, after.FrontmatterExtra)
}

// changeKind labels a revision so history reads as what happened rather than a
// series of undifferentiated edits.
func changeKind(before, after sqlcgen.Document) string {
	switch {
	case before.Content != after.Content:
		return "content"
	case before.Title != after.Title:
		return "rename"
	case !sameStrings(before.Tags, after.Tags):
		return "tags"
	case before.Status != after.Status:
		return "status"
	default:
		return "content"
	}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, t := range tags {
		t = domain.Slugify(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func ids(rows []sqlcgen.Document) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

// Instructions is the page an agent account's responsible people gave it as
// its instructions (docs/adr/0051), read without the agent's grants: CoDNA
// gives the agent the page whether or not it is shared with it. Only the
// asking of that agent reads it this way.
func (s *Service) Instructions(ctx context.Context, id uuid.UUID) (Document, error) {
	row, acc, err := s.load(ctx, id.String())
	if err != nil {
		return Document{}, err
	}
	return toDocument(row, domain.Actor{}, acc), nil
}

// noNUL refuses text holding a NUL byte, which Postgres cannot store as text:
// said here as the caller's mistake, where the database would say it as ours.
func noNUL(texts ...string) error {
	for _, text := range texts {
		if strings.IndexByte(text, 0) >= 0 {
			return domain.Invalid("nothing was saved: the text holds a NUL byte, which a page cannot")
		}
	}
	return nil
}
