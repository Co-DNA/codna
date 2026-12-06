package document

import (
	"context"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
)

// A person's own export holds what they can read and, when they ask for the
// trash as well, what they could restore: exactly what their trash shows them,
// and nothing they could not bring back and read anyway. Reading a trashed
// document is otherwise refused to everyone, so export is its one reader, and
// it asks the policy rather than trusting a listing's SQL to agree with it.

// Exportable reports whether a document, as listed for someone, belongs in
// that person's own export.
func Exportable(d Document) bool {
	if d.DeletedAt != nil {
		return d.Access.CanRestore
	}
	return d.Access.CanRead
}

func exportable(actor domain.Actor, facts domain.DocumentFacts) bool {
	if facts.Deleted {
		return domain.CanRestore(actor, facts)
	}
	return domain.CanRead(actor, facts)
}

// HistoryForExport lists every revision of a document for the actor's own
// export, newest first, by Exportable's rule: a document in the trash keeps
// its history in an export of the trash.
func (s *Service) HistoryForExport(ctx context.Context, actor domain.Actor, id uuid.UUID, limit int32) ([]RevisionSummary, error) {
	row, acc, err := s.load(ctx, id.String())
	if err != nil {
		return nil, err
	}
	if !exportable(actor, factsFrom(row, acc)) {
		return nil, domain.DeniedRead("document")
	}
	return s.historyOf(ctx, row, limit, 0)
}

// RevisionForExport returns one snapshot for the actor's own export, by the
// same rule.
func (s *Service) RevisionForExport(ctx context.Context, actor domain.Actor, id uuid.UUID, version int32) (Revision, error) {
	row, acc, err := s.load(ctx, id.String())
	if err != nil {
		return Revision{}, err
	}
	if !exportable(actor, factsFrom(row, acc)) {
		return Revision{}, domain.DeniedRead("document")
	}
	return s.revisionOf(ctx, row, version)
}
