package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/suggest"
)

// handleLinkCandidates proposes documents worth linking from this one. It
// changes nothing; an agent or a person reads it and then proposes.
func (s *Server) handleLinkCandidates(w http.ResponseWriter, r *http.Request) {
	candidates, err := s.suggest.Candidates(r.Context(), ActorFrom(r.Context()),
		r.PathValue("id"), intParam(r, "limit", 10))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]candidateView, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, candidateView{
			Document:   viewRef(c.Ref),
			Tags:       emptyStrings(c.Tags),
			SharedTags: c.SharedTags, CoCitations: c.CoCitations, Score: c.Score,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": out})
}

func (s *Server) handleProposeLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target    string `json:"target"`
		Rationale string `json:"rationale"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	sg, err := s.suggest.Propose(r.Context(), ActorFrom(r.Context()),
		r.PathValue("id"), req.Target, req.Rationale)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"suggestion": viewSuggestion(sg)})
}

// handleSuggestionsAwaiting is the inbox list: links proposed into documents
// this person can edit.
func (s *Server) handleSuggestionsAwaiting(w http.ResponseWriter, r *http.Request) {
	list, err := s.suggest.Pending(r.Context(), ActorFrom(r.Context()), intParam(r, "limit", 50))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]suggestionDecisionView, 0, len(list))
	for _, sg := range list {
		out = append(out, viewSuggestion(sg))
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": out})
}

func (s *Server) handleAcceptSuggestion(w http.ResponseWriter, r *http.Request) {
	s.decideSuggestion(w, r, s.suggest.Accept)
}

func (s *Server) handleRejectSuggestion(w http.ResponseWriter, r *http.Request) {
	s.decideSuggestion(w, r, s.suggest.Reject)
}

func (s *Server) decideSuggestion(w http.ResponseWriter, r *http.Request,
	decide func(context.Context, domain.Actor, uuid.UUID) (suggest.Suggestion, error),
) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("suggestion"))
		return
	}
	sg, err := decide(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestion": viewSuggestion(sg)})
}
