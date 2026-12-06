package store

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Sources answers the connections whose data each page holds, with who may
// see each one's data (docs/adr/0038): the policy's DocumentFacts.Sources. A
// page that holds none is absent.
func (s *Store) Sources(ctx context.Context, docIDs []uuid.UUID) (map[uuid.UUID][]domain.Source, error) {
	return SourcesOf(ctx, s.Queries, docIDs)
}

// SourcesOf is Sources inside a transaction.
func SourcesOf(ctx context.Context, q *sqlcgen.Queries, docIDs []uuid.UUID) (map[uuid.UUID][]domain.Source, error) {
	out := map[uuid.UUID][]domain.Source{}
	if len(docIDs) == 0 {
		return out, nil
	}
	rows, err := q.SourcesForDocuments(ctx, docIDs)
	if err != nil {
		return nil, fmt.Errorf("load sources: %w", err)
	}
	if len(rows) == 0 {
		return out, nil
	}
	var live []uuid.UUID
	for _, r := range rows {
		if r.LiveID != nil {
			live = append(live, *r.LiveID)
		}
	}
	grants := map[uuid.UUID][]domain.Grant{}
	if len(live) > 0 {
		gs, err := q.SourceGrants(ctx, live)
		if err != nil {
			return nil, fmt.Errorf("load who sees sources: %w", err)
		}
		for _, g := range gs {
			// Either share lets them see its data; what it allows besides is
			// for scripts, not the page.
			grants[g.ConnectionID] = append(grants[g.ConnectionID], domain.Grant{
				PrincipalType: domain.PrincipalType(g.PrincipalType),
				PrincipalID:   g.PrincipalID,
			})
		}
	}
	for _, r := range rows {
		src := domain.Source{Owner: r.MarkedOwner}
		if r.LiveID != nil {
			src.Connection, src.Owner, src.Grants = *r.LiveID, r.LiveOwner, grants[*r.LiveID]
			if r.ConnectionName != nil {
				src.Name = *r.ConnectionName
			}
		}
		if r.OwnerEmail != nil {
			src.OwnerEmail = *r.OwnerEmail
		}
		out[r.DocumentID] = append(out[r.DocumentID], src)
	}
	return out, nil
}
