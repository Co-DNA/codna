package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
)

// What AI tools could not find (docs/adr/0058), for the folder pages: the
// gaps a person may see, and closing one.

type gapView struct {
	ID       uuid.UUID   `json:"id"`
	Folder   string      `json:"folder"`
	Topic    string      `json:"topic"`
	Status   string      `json:"status"`
	Reports  int64       `json:"reports"`
	People   int64       `json:"people"`
	Tools    []string    `json:"tools"`
	FirstAt  time.Time   `json:"first_at"`
	LastAt   time.Time   `json:"last_at"`
	Answer   *targetView `json:"answer,omitempty"`
	Reason   string      `json:"reason,omitempty"`
	ClosedBy string      `json:"closed_by,omitempty"`
	ClosedAt *time.Time  `json:"closed_at,omitempty"`
}

func viewGap(g gap.Gap) gapView {
	v := gapView{
		ID: g.ID, Folder: g.FolderString(), Topic: g.Topic, Status: g.Status, Reports: g.Reports,
		People: g.People, Tools: g.Tools, FirstAt: g.FirstAt, LastAt: g.LastAt, Reason: g.Reason,
		ClosedBy: g.ClosedBy, ClosedAt: g.ClosedAt,
	}
	if g.Answer != nil {
		v.Answer = &targetView{ID: g.Answer.ID, Address: g.Answer.Address.String(), Title: g.Answer.Title}
	}
	return v
}

func (s *Server) gapsOn(w http.ResponseWriter, r *http.Request) bool {
	if s.gaps == nil {
		s.fail(w, r, domain.Invalid("gaps are not kept on this server"))
		return false
	}
	return true
}

// handleGaps lists the gaps the caller may see: in a folder and beneath it
// (?folder=wiki:ops), open by default, ?status=all for every state.
func (s *Server) handleGaps(w http.ResponseWriter, r *http.Request) {
	if !s.gapsOn(w, r) {
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	switch status {
	case "":
		status = gap.Open
	case "all":
		status = ""
	}
	list, err := s.gaps.List(r.Context(), ActorFrom(r.Context()), gap.ListFilter{
		Folder: r.URL.Query().Get("folder"), Status: status, Limit: int32(intParam(r, "limit", 100)),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]gapView, 0, len(list))
	for _, g := range list {
		out = append(out, viewGap(g))
	}
	writeJSON(w, http.StatusOK, map[string]any{"gaps": out})
}

// handleCloseGap marks a gap answered by a wiki page, or dismissed with a
// reason.
func (s *Server) handleCloseGap(w http.ResponseWriter, r *http.Request) {
	if !s.gapsOn(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.Invalid("not a gap id"))
		return
	}
	var req struct {
		Answer  string `json:"answer"`
		Dismiss string `json:"dismiss"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	g, err := s.gaps.Close(r.Context(), ActorFrom(r.Context()), id, gap.CloseInput{Answer: req.Answer, Dismiss: req.Dismiss})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"gap": viewGap(g)})
}
