package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
)

// Improve (docs/adr/0053): someone who can edit an agent's instructions, or
// a page an automation's asks are given, tries a change on past work. The
// setup says what it would do and cost; starting it answers 202 at once,
// and the improvement is followed by its id until it is done.

func (s *Server) handleImproveAgentSetup(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.ImproveAgentSetup(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleImproveAgent(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req chat.ImproveInput
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.ImproveAgent(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, got)
}

// handleImproveAutomationSetup takes ?page= to pick which of the pages its
// asks were given would be changed.
func (s *Server) handleImproveAutomationSetup(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.ImproveAutomationSetup(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), r.URL.Query().Get("page"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleImproveAutomation(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req chat.ImproveInput
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.ImproveAutomation(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, got)
}

func (s *Server) handleImprovement(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.GetImprovement(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}
