package api

import (
	"net/http"

	"github.com/Co-DNA/codna/internal/domain"
)

// Search by meaning (docs/adr/0064), for management: whether it is on, the
// model that embeds, how close a passage must be to count, how far embedding
// has got, and what it cost this month. Management sees no page and no query.

func (s *Server) handleManageSearch(w http.ResponseWriter, r *http.Request) {
	if s.meaning == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.meaning.Status(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleSetManageSearch(w http.ResponseWriter, r *http.Request) {
	if s.meaning == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		// MeaningOn switches search by meaning. On, every page's text is
		// sent to the embedding model's provider, and each query after.
		MeaningOn *bool `json:"meaning_on"`
		// MeaningModel is the embedding model, as gemini/gemini-embedding-2;
		// "" for the default.
		MeaningModel *string `json:"meaning_model"`
		// MeaningWithin is the distance within which a passage counts as
		// close to a query: above 0, at most 1.
		MeaningWithin *float64 `json:"meaning_within"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.MeaningOn == nil && req.MeaningModel == nil && req.MeaningWithin == nil {
		s.fail(w, r, domain.Invalid("nothing to change: meaning_on, meaning_model or meaning_within"))
		return
	}
	got, err := s.meaning.Set(r.Context(), ActorFrom(r.Context()), req.MeaningOn, req.MeaningModel, req.MeaningWithin)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}
