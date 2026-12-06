package store

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
)

// Readable says which of ids the actor may read now, by the policy's
// CanRead: its grants as they stand, and the connection-data rule. An id that
// no longer exists is absent. A list kept for a past reason -- a share made
// as an editor, a proposal, a suggestion -- passes its pages through this
// before it names one, so it shows nothing its reader has since lost.
func (s *Store) Readable(ctx context.Context, actor domain.Actor, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := make(map[uuid.UUID]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DocumentFactsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load documents: %w", err)
	}
	grantRows, err := s.GrantsForDocuments(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load grants: %w", err)
	}
	grants := map[uuid.UUID][]domain.Grant{}
	for _, r := range grantRows {
		grants[r.DocumentID] = append(grants[r.DocumentID], domain.Grant{
			PrincipalType: domain.PrincipalType(r.PrincipalType),
			PrincipalID:   r.PrincipalID,
			Permission:    domain.Permission(r.Permission),
		})
	}
	sources, err := s.Sources(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if domain.CanRead(actor, domain.DocumentFacts{
			ID:          row.ID,
			Space:       domain.Space(row.Space),
			Status:      domain.DocumentStatus(row.Status),
			CreatedBy:   row.CreatedBy,
			Deleted:     row.DeletedAt != nil,
			Quarantined: row.QuarantinedAt != nil,
			Grants:      grants[row.ID],
			Sources:     sources[row.ID],
		}) {
			out[row.ID] = true
		}
	}
	return out, nil
}
