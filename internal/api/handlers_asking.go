package api

import (
	"net/http"

	"github.com/Co-DNA/codna/internal/domain"
)

// Asking an agent account (docs/adr/0051): its responsible people set it up
// and share asking it; management sees its month and caps it.

func (s *Server) handleAgentAsking(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.AgentAsking(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// handleSetAgentAsking sets an agent's instructions page and model; both
// are sent, a null one taking it away.
func (s *Server) handleSetAgentAsking(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Instructions *string `json:"instructions"`
		Model        *string `json:"model"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.SetAgentAsking(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req.Instructions, req.Model)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleShareAsking(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		With string `json:"with"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.ShareAsking(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req.With)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleUnshareAsking(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.UnshareAsking(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), r.PathValue("with"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleAgentQuestions(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.AgentQuestions(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"questions": got})
}

// handleSetAgentCap sets management's monthly cap on asking an agent; a
// null cap_cents takes it away.
func (s *Server) handleSetAgentCap(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		CapCents *int64 `json:"cap_cents"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.SetAgentCap(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req.CapCents)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}
