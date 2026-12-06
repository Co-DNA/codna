package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
)

// handleNotifications returns the actor's inbox.
func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	items, err := s.notify.Notifications(r.Context(), ActorFrom(r.Context()), intParam(r, "limit", 50))
	if err != nil {
		s.fail(w, r, err)
		return
	}

	out := make([]map[string]any, 0, len(items))
	for _, n := range items {
		out = append(out, map[string]any{
			"id": n.ID, "type": n.Type, "status": n.Status,
			"requires_decision": n.RequiresDecision,
			"payload":           n.Payload, "created_at": n.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": out})
}

// handleInboxCounts is what the inbox badge needs, in one request: decisions
// about links in this person's documents, links proposed into documents they
// can edit, changes suggested to those, questions put to them, and news they
// have not read. Asked
// on every return to the tab, so one round trip rather than four lists.
func (s *Server) handleInboxCounts(w http.ResponseWriter, r *http.Request) {
	actor := ActorFrom(r.Context())
	decisions, err := s.notify.Pending(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	suggestions, changes := 0, 0
	if s.suggest != nil {
		list, err := s.suggest.Pending(r.Context(), actor, 200)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		suggestions = len(list)
		edits, err := s.suggest.PendingEdits(r.Context(), actor, 200)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		changes = len(edits)
	}
	// Questions put to this person that wait for their answer (adr/0045).
	questions := 0
	if s.questions != nil {
		if questions, err = s.questions.WaitingFor(r.Context(), actor); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	unread, err := s.notify.UnreadCount(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"decisions": len(decisions), "suggestions": suggestions, "changes": changes, "questions": questions, "unread": unread,
	})
}

// handleReadAllNotifications marks all of this person's news as read. Decisions
// stay: reading about a question does not answer it.
func (s *Server) handleReadAllNotifications(w http.ResponseWriter, r *http.Request) {
	if _, err := s.notify.MarkAllRead(r.Context(), ActorFrom(r.Context())); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDecisions lists link decisions waiting on the actor: documents they
// wrote whose links now point at something that moved or was deleted.
func (s *Server) handleDecisions(w http.ResponseWriter, r *http.Request) {
	decisions, err := s.notify.Pending(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}

	out := make([]map[string]any, 0, len(decisions))
	for _, d := range decisions {
		out = append(out, map[string]any{
			"link_id": d.LinkID,
			"source":  targetView{ID: d.Source.ID, Address: d.Source.Address.String(), Title: d.Source.Title},
			"target":  targetView{ID: d.Target.ID, Address: d.Target.Address.String(), Title: d.Target.Title},
			"state":   string(d.State),
			// Both hrefs are returned so the change is reviewable rather than
			// an unexplained "fix it" button.
			"href":           d.Href,
			"suggested_href": d.SuggestedHref,
			"target_deleted": d.TargetDeleted,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"decisions": out})
}

func (s *Server) handleUpdateLink(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.Invalid("not a link id"))
		return
	}
	result, err := s.notify.UpdateLink(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated": true, "from": result.Href, "to": result.SuggestedHref,
	})
}

func (s *Server) handleDropLink(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.Invalid("not a link id"))
		return
	}
	if err := s.notify.DropLink(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleKeepLink leaves a moved link as written: it still reaches its target,
// and the person has said its out-of-date text is fine.
func (s *Server) handleKeepLink(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.Invalid("not a link id"))
		return
	}
	if err := s.notify.KeepLink(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReadNotification(w http.ResponseWriter, r *http.Request) {
	s.notificationAction(w, r, s.notify.MarkRead)
}

func (s *Server) handleDismissNotification(w http.ResponseWriter, r *http.Request) {
	s.notificationAction(w, r, s.notify.Dismiss)
}

func (s *Server) notificationAction(
	w http.ResponseWriter, r *http.Request,
	action func(ctx context.Context, actor domain.Actor, id uuid.UUID) error,
) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.Invalid("not a notification id"))
		return
	}
	if err := action(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
