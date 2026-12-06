package api

import (
	"context"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
)

// The views that carry a person's name. Names are looked up in one batch per
// response and left out when the lookup fails: a document is worth returning
// without saying who wrote it, but not the other way round.

func (s *Server) fullDocument(ctx context.Context, d document.Document) documentView {
	v := viewDocument(d, true)
	if p, ok := s.person(ctx, d.CreatedBy); ok {
		v.Creator = &p
	}
	// The caller can read the document, so they may know why it is held.
	if d.QuarantinedAt != nil && s.breakglass != nil {
		reason, err := s.breakglass.ActiveReason(ctx, d.ID)
		if err != nil {
			s.log.Warn("could not load a quarantine reason", "document", d.ID, "error", err)
		}
		v.Quarantine = &quarantineNoteView{At: *d.QuarantinedAt, Reason: reason}
	}
	if d.Address.Space == domain.SpaceWiki {
		v = s.withChecks(ctx, []documentView{v})[0]
	}
	if d.Address.Space == domain.SpaceRaw && s.recordings != nil {
		if rec, ok := s.recordings.ForDocument(ctx, ActorFrom(ctx), d.ID); ok {
			rv := viewRecording(rec)
			v.Recording = &rv
		}
	}
	return v
}

func (s *Server) withAuthors(ctx context.Context, revisions []document.RevisionSummary) []revisionView {
	ids := make([]uuid.UUID, 0, len(revisions))
	for _, r := range revisions {
		if r.AuthorID != nil {
			ids = append(ids, *r.AuthorID)
		}
	}
	names := s.lookup(ctx, ids)
	out := make([]revisionView, 0, len(revisions))
	for _, r := range revisions {
		v := viewRevision(r)
		if r.AuthorID != nil {
			if p, ok := names[*r.AuthorID]; ok {
				pv := viewPerson(p)
				v.Author = &pv
			}
		}
		out = append(out, v)
	}
	return out
}

func (s *Server) person(ctx context.Context, id uuid.UUID) (personView, bool) {
	p, ok := s.lookup(ctx, []uuid.UUID{id})[id]
	if !ok {
		return personView{}, false
	}
	return viewPerson(p), true
}

func (s *Server) lookup(ctx context.Context, ids []uuid.UUID) map[uuid.UUID]people.Person {
	if s.people == nil || len(ids) == 0 {
		return nil
	}
	names, err := s.people.Lookup(ctx, ids)
	if err != nil {
		s.log.Warn("could not name people", "request_id", RequestIDFrom(ctx), "error", err)
		return nil
	}
	return names
}

func viewPerson(p people.Person) personView {
	return personView{ID: p.ID, Name: p.Name, Email: p.Email, Agent: p.Agent}
}
