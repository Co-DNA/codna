package document

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hexops/gotextdiff"
	"github.com/hexops/gotextdiff/myers"
	"github.com/hexops/gotextdiff/span"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// RevisionSummary is one entry in a document's history.
type RevisionSummary struct {
	Version       int32
	Title         string
	Address       domain.Address
	Tags          []string
	ChangeKind    string
	ChangeSummary string
	AuthorID      *uuid.UUID
	CreatedAt     time.Time
	// Via is how it was made (docs/adr/0033): web, api, mcp:<tool>,
	// suggestion, automation, import or cli; "" for a version from before
	// versions said.
	Via string
}

// Revision is a full snapshot.
type Revision struct {
	RevisionSummary
	Content string
	// FrontmatterExtra is the page's frontmatter as this version had it.
	FrontmatterExtra map[string]any
}

// History lists a document's revisions, newest first.
//
// Bodies are omitted: a history view shows what changed and by whom, and
// sending every full snapshot to render a list would be wasteful on a document
// with hundreds of revisions.
func (s *Service) History(ctx context.Context, actor domain.Actor, ref string, limit, offset int32) ([]RevisionSummary, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !domain.CanRead(actor, factsFrom(row, acc)) {
		return nil, domain.DeniedRead("document")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.historyOf(ctx, row, limit, offset)
}

// historyOf lists a document's revisions with no access check; the callers
// make it.
func (s *Service) historyOf(ctx context.Context, row sqlcgen.Document, limit, offset int32) ([]RevisionSummary, error) {
	rows, err := s.store.ListRevisions(ctx, sqlcgen.ListRevisionsParams{
		DocumentID: row.ID, RowLimit: limit, RowOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list revisions: %w", err)
	}

	// A version keeps the path and slug it was saved at; its space is the
	// one the page was in then, which a move to another space has changed.
	moves, err := s.store.DocumentPathSpaces(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("list moves: %w", err)
	}
	spaceAt := func(t time.Time) domain.Space {
		for _, m := range moves {
			if !t.Before(m.ValidFrom) && t.Before(m.ValidTo) {
				return domain.Space(m.Space)
			}
		}
		return domain.Space(row.Space)
	}

	out := make([]RevisionSummary, 0, len(rows))
	for _, r := range rows {
		summary := ""
		if r.ChangeSummary != nil {
			summary = *r.ChangeSummary
		}
		out = append(out, RevisionSummary{
			Version: r.Version, Title: r.Title,
			Address: domain.Address{
				Space: spaceAt(r.CreatedAt), Path: r.Path, Slug: r.Slug,
			},
			Tags: r.Tags, ChangeKind: r.ChangeKind, ChangeSummary: summary,
			AuthorID: r.AuthorID, CreatedAt: r.CreatedAt, Via: deref(r.Via),
		})
	}
	return out, nil
}

// Revision returns one full snapshot.
func (s *Service) Revision(ctx context.Context, actor domain.Actor, ref string, version int32) (Revision, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return Revision{}, err
	}
	if !domain.CanRead(actor, factsFrom(row, acc)) {
		return Revision{}, domain.DeniedRead("document")
	}
	return s.revisionOf(ctx, row, version)
}

// revisionOf returns one snapshot with no access check; the callers make it.
func (s *Service) revisionOf(ctx context.Context, row sqlcgen.Document, version int32) (Revision, error) {
	r, err := s.store.GetRevision(ctx, sqlcgen.GetRevisionParams{
		DocumentID: row.ID, Version: version,
	})
	if err != nil {
		if store.IsNotFound(err) {
			return Revision{}, domain.ErrNotFound
		}
		return Revision{}, fmt.Errorf("load revision: %w", err)
	}

	summary := ""
	if r.ChangeSummary != nil {
		summary = *r.ChangeSummary
	}
	return Revision{
		RevisionSummary: RevisionSummary{
			Version: r.Version, Title: r.Title,
			Address: domain.Address{
				Space: domain.Space(row.Space), Path: r.Path, Slug: r.Slug,
			},
			Tags: r.Tags, ChangeKind: r.ChangeKind, ChangeSummary: summary,
			AuthorID: r.AuthorID, CreatedAt: r.CreatedAt, Via: deref(r.Via),
		},
		Content:          r.Content,
		FrontmatterExtra: decodeJSONMap(r.FrontmatterExtra),
	}, nil
}

// Diff is a unified diff between two versions.
type Diff struct {
	From    int32
	To      int32
	Unified string
}

// Diff renders the change between two revisions.
//
// Computed on read rather than stored. Revisions are full snapshots (ADR
// 0005), so any pair can be diffed on demand, and a stored diff would be one
// more thing to keep consistent for no benefit.
func (s *Service) Diff(ctx context.Context, actor domain.Actor, ref string, from, to int32) (Diff, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return Diff{}, err
	}
	if !domain.CanRead(actor, factsFrom(row, acc)) {
		return Diff{}, domain.DeniedRead("document")
	}
	if from == to {
		return Diff{From: from, To: to}, nil
	}

	rows, err := s.store.GetRevisionPair(ctx, sqlcgen.GetRevisionPairParams{
		DocumentID: row.ID, Versions: []int32{from, to},
	})
	if err != nil {
		return Diff{}, fmt.Errorf("load revisions: %w", err)
	}
	byVersion := map[int32]sqlcgen.DocumentRevision{}
	for _, r := range rows {
		byVersion[r.Version] = r
	}
	before, okBefore := byVersion[from]
	after, okAfter := byVersion[to]
	if !okBefore || !okAfter {
		return Diff{}, domain.ErrNotFound
	}

	// Each side with its frontmatter at the top, as the editor shows it, so
	// a version that changed only that shows what it changed (adr/0049).
	a := markdown.HeaderBlock(decodeJSONMap(before.FrontmatterExtra)) + before.Content
	b := markdown.HeaderBlock(decodeJSONMap(after.FrontmatterExtra)) + after.Content
	edits := myers.ComputeEdits(span.URIFromPath(fmt.Sprintf("v%d", from)), a, b)
	unified := fmt.Sprint(gotextdiff.ToUnified(fmt.Sprintf("v%d", from), fmt.Sprintf("v%d", to), a, edits))

	return Diff{From: from, To: to, Unified: unified}, nil
}

// Backlink is a document that links to this one.
type Backlink struct {
	Document Target
	State    domain.LinkState
	LinkText string
}

// Target identifies a document in list responses.
type Target struct {
	ID      uuid.UUID
	Address domain.Address
	Title   string
}

// Backlinks lists documents linking here, filtered to what the actor can read.
//
// The count someone sees is the count they can open: an unfiltered total would
// reveal how many hidden documents cite this one.
func (s *Service) Backlinks(ctx context.Context, actor domain.Actor, ref string) ([]Backlink, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !domain.CanRead(actor, factsFrom(row, acc)) {
		return nil, domain.DeniedRead("document")
	}

	rows, err := s.store.BacklinksTo(ctx, sqlcgen.BacklinksToParams{
		TargetID: &row.ID, ActorID: actor.ID,
		GroupIds: actor.GroupIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("load backlinks: %w", err)
	}

	// One entry per linking document, not per edge. A page that links here
	// twice -- once to the page and once to one of its headings -- is two
	// edges with different hrefs, and listing it twice reads as two documents.
	// Where the edges disagree, the state that needs attention wins: a list
	// that showed "resolved" while one of the two links had gone stale would
	// hide the one thing worth acting on.
	out := make([]Backlink, 0, len(rows))
	seen := make(map[uuid.UUID]int, len(rows))
	for _, r := range rows {
		text := ""
		if r.LinkText != nil {
			text = *r.LinkText
		}
		state := domain.LinkState(r.State)
		if i, ok := seen[r.SourceID]; ok {
			if urgency(state) > urgency(out[i].State) {
				out[i].State = state
			}
			continue
		}
		seen[r.SourceID] = len(out)
		out = append(out, Backlink{
			Document: Target{
				ID: r.SourceID,
				Address: domain.Address{
					Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug,
				},
				Title: r.Title,
			},
			State: state, LinkText: text,
		})
	}
	return out, nil
}

// urgency orders link states by how much they need a person.
func urgency(s domain.LinkState) int {
	switch s {
	case domain.LinkBroken:
		return 3
	case domain.LinkStaleText:
		return 2
	case domain.LinkPending:
		return 1
	default:
		return 0
	}
}

// deref is the string a nullable column holds, or "".
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
