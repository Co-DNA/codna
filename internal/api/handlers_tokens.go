package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
)

// Service tokens are management's credentials: how a console, a provisioner
// or a monitor runs CoDNA without a person at a browser. Every token acts as
// management, never as a person, and all three handlers are management's.

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
		// ExpiresInDays of zero means the token lives until revoked. Tokens for
		// unattended tooling usually should; a rotation schedule is the
		// operator's to set.
		ExpiresInDays int `json:"expires_in_days"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.ExpiresInDays < 0 {
		s.fail(w, r, domain.Invalid("expires_in_days cannot be negative"))
		return
	}
	token, secret, err := s.auth.IssueToken(r.Context(), ActorFrom(r.Context()),
		req.Name, req.Scope, time.Duration(req.ExpiresInDays)*24*time.Hour)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The secret appears in this response and nowhere else, ever.
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":  viewToken(token),
		"secret": secret,
	})
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.auth.ListTokens(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]tokenView, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, viewToken(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("token"))
		return
	}
	if err := s.auth.RevokeToken(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
