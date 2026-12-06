package document

import (
	"context"
	"fmt"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The reads a page's files need (docs/adr/0015). A file belongs to one page
// and has that page's permission: whoever can read the page can open it, and
// whoever can edit the page can add to it.

// GetAt returns the document a link to addr reaches, if the actor may read
// it: the one living at addr, else the one that most recently moved away from
// there -- the rule the link graph resolves by, so a link to a moved page's
// file still reaches it. Anything else is not found.
func (s *Service) GetAt(ctx context.Context, actor domain.Actor, addr domain.Address) (Document, error) {
	params := sqlcgen.GetDocumentByAddressParams{
		Space: sqlcgen.Space(addr.Space), Path: addr.Path, Slug: addr.Slug,
	}
	row, err := s.store.GetDocumentByAddress(ctx, params)
	if store.IsNotFound(err) {
		row, err = s.store.GetDocumentByHistoricAddress(ctx, sqlcgen.GetDocumentByHistoricAddressParams(params))
	}
	if err != nil {
		if store.IsNotFound(err) {
			return Document{}, domain.ErrNotFound
		}
		return Document{}, fmt.Errorf("load document: %w", err)
	}
	return s.Get(ctx, actor, row.ID.String())
}

// ForFiles returns a document the actor may add files to: one they may edit.
//
// restoring widens that by one case, for `codna import` putting back what an
// export held: a raw document's owner may restore its files. Raw is evidence
// and nobody edits it, but its files arrived with it, and an import that
// restores the page and leaves its files behind has restored half of it.
func (s *Service) ForFiles(ctx context.Context, actor domain.Actor, ref string, restoring bool) (Document, error) {
	row, acc, err := s.load(ctx, ref)
	if err != nil {
		return Document{}, err
	}
	facts := factsFrom(row, acc)
	if !domain.CanRead(actor, facts) {
		return Document{}, domain.DeniedRead("document")
	}
	if restoring && facts.Space.Immutable() && facts.IsCreator(actor) && !facts.Deleted {
		return toDocument(row, actor, acc), nil
	}
	if d := domain.ExplainWrite(actor, facts); !d.Allowed {
		return Document{}, domain.Denied("add files to this document", d)
	}
	return toDocument(row, actor, acc), nil
}
