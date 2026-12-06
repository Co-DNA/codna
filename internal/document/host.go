package document

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The host's reads: every document, unchecked, for `codna export --all` --
// a backup, or a move to another instance, made on the machine that already
// holds the database.
//
// Nobody else reads everything. Each method here requires management acting
// through the command line, which no API or MCP request can be: a token is
// management through a token, and a person is never management. The policy in
// internal/domain is not involved and grants nothing here.

func hostOnly(actor domain.Actor) error {
	if !actor.IsManagement() || actor.Via != domain.AuthCLI {
		return domain.Denied("read every document; only `codna export --all` on the host does",
			domain.Decision{Reason: domain.ReasonManagement})
	}
	return nil
}

// AllInSpace pages through every document in a space, live and, if asked,
// tombstoned. Keyset pagination on the id: pass the last id seen as after.
func (s *Service) AllInSpace(ctx context.Context, actor domain.Actor, space domain.Space, includeDeleted bool, after uuid.UUID, limit int32) ([]Document, error) {
	if err := hostOnly(actor); err != nil {
		return nil, err
	}
	rows, err := s.store.AllDocumentsInSpace(ctx, sqlcgen.AllDocumentsInSpaceParams{
		Space: sqlcgen.Space(space), IncludeDeleted: includeDeleted, After: after, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", space, err)
	}
	out := make([]Document, 0, len(rows))
	for _, row := range rows {
		out = append(out, toDocument(row, actor, access{}))
	}
	return out, nil
}

// AllRevisions lists every revision of a document, newest first.
func (s *Service) AllRevisions(ctx context.Context, actor domain.Actor, id uuid.UUID, limit int32) ([]RevisionSummary, error) {
	row, err := s.hostLoad(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return s.historyOf(ctx, row, limit, 0)
}

// RevisionOf returns one snapshot of any document.
func (s *Service) RevisionOf(ctx context.Context, actor domain.Actor, id uuid.UUID, version int32) (Revision, error) {
	row, err := s.hostLoad(ctx, actor, id)
	if err != nil {
		return Revision{}, err
	}
	return s.revisionOf(ctx, row, version)
}

func (s *Service) hostLoad(ctx context.Context, actor domain.Actor, id uuid.UUID) (sqlcgen.Document, error) {
	if err := hostOnly(actor); err != nil {
		return sqlcgen.Document{}, err
	}
	row, err := s.store.GetDocument(ctx, id)
	if err != nil {
		if store.IsNotFound(err) {
			return sqlcgen.Document{}, domain.ErrNotFound
		}
		return sqlcgen.Document{}, fmt.Errorf("load document: %w", err)
	}
	return row, nil
}
