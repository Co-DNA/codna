package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/suggest"
)

// Suggested changes to a page (adr/0024). Anyone who can read a page may
// suggest one, with a reason; someone who can edit it accepts or rejects it in
// one step, from the inbox or from the page itself.

func (s *Server) handleSuggestEdit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Edits  []markdown.Edit `json:"edits"`
		Title  *string         `json:"title"`
		Tags   *[]string       `json:"tags"`
		Reason string          `json:"reason"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	sg, err := s.suggest.SuggestEdit(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), suggest.SuggestEditInput{
		Edits: req.Edits, Title: req.Title, Tags: req.Tags, Reason: req.Reason,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"suggestion": viewEditSuggestion(sg)})
}

// handleEditSuggestionsAwaiting is the inbox's list: changes suggested to
// pages this person can edit, each saying whether it still applies.
func (s *Server) handleEditSuggestionsAwaiting(w http.ResponseWriter, r *http.Request) {
	list, err := s.suggest.PendingEdits(r.Context(), ActorFrom(r.Context()), intParam(r, "limit", 50))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": viewEditSuggestions(list)})
}

// handleDocumentEditSuggestions is one page's: every suggestion for someone
// who can edit it, waiting ones first, and only their own for anyone else.
func (s *Server) handleDocumentEditSuggestions(w http.ResponseWriter, r *http.Request) {
	list, err := s.suggest.EditsFor(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), intParam(r, "limit", 50))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": viewEditSuggestions(list)})
}

// handleAcceptEditSuggestion applies the change to the page as it is now, as
// one revision by whoever accepted, and answers with the version it made.
func (s *Server) handleAcceptEditSuggestion(w http.ResponseWriter, r *http.Request) {
	id, ok := s.editSuggestionID(w, r)
	if !ok {
		return
	}
	sg, doc, err := s.suggest.AcceptEdit(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestion": viewEditSuggestion(sg), "version": doc.Version})
}

// handleRejectEditSuggestion takes an optional reason, which the suggester
// reads. The same change cannot be suggested again.
func (s *Server) handleRejectEditSuggestion(w http.ResponseWriter, r *http.Request) {
	id, ok := s.editSuggestionID(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.decidedEdit(w, r, func(ctx context.Context, actor domain.Actor) (suggest.EditSuggestion, error) {
		return s.suggest.RejectEdit(ctx, actor, id, req.Reason)
	})
}

func (s *Server) handleWithdrawEditSuggestion(w http.ResponseWriter, r *http.Request) {
	id, ok := s.editSuggestionID(w, r)
	if !ok {
		return
	}
	s.decidedEdit(w, r, func(ctx context.Context, actor domain.Actor) (suggest.EditSuggestion, error) {
		return s.suggest.WithdrawEdit(ctx, actor, id)
	})
}

func (s *Server) editSuggestionID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("suggestion"))
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) decidedEdit(w http.ResponseWriter, r *http.Request,
	decide func(context.Context, domain.Actor) (suggest.EditSuggestion, error),
) {
	sg, err := decide(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestion": viewEditSuggestion(sg)})
}
