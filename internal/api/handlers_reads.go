package api

import (
	"net/http"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/reads"
)

// handleDocumentReads is what read a page (docs/adr/0033): this week and
// the last 30 days by AI tool, with no one named; agent accounts by name;
// the caller's own reads; and, when the instance names people, who each
// tool read it for. Whoever can read the page may ask.
func (s *Server) handleDocumentReads(w http.ResponseWriter, r *http.Request) {
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if s.reads == nil {
		writeJSON(w, http.StatusOK, map[string]any{"reads": reads.Page{
			Week: []reads.ByTool{}, Month: []reads.ByTool{}, Agents: []reads.Agent{}, Mine: []reads.Mine{},
			Feedback: reads.PageFeedback{ByTool: []reads.FeedbackByTool{}, Agents: []reads.AgentFeedback{}, Notes: []reads.FeedbackNote{}, Mine: []reads.MyFeedback{}},
		}})
		return
	}
	page, err := s.reads.ForPage(r.Context(), actor, doc.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reads": page})
}

// handleAIWeek is what the caller's own AI tools read and edited in the last
// seven days, on pages they can read now: the Inbox's "Your AI tools this
// week".
func (s *Server) handleAIWeek(w http.ResponseWriter, r *http.Request) {
	if s.reads == nil {
		writeJSON(w, http.StatusOK, map[string]any{"tools": []reads.Tool{}})
		return
	}
	tools, err := s.reads.Week(r.Context(), ActorFrom(r.Context()), s.documents)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": tools})
}

// handleReadsPolicy says whether a page's reads name who each tool read it
// for.
func (s *Server) handleReadsPolicy(w http.ResponseWriter, r *http.Request) {
	if s.reads == nil {
		writeJSON(w, http.StatusOK, map[string]any{"policy": reads.Policy{}})
		return
	}
	p, err := s.reads.Policy(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": p})
}

// handleSetReadsPolicy turns naming colleagues in a page's reads on or off.
// Off unless an instance chooses it (Tornike, 2026-11-05).
func (s *Server) handleSetReadsPolicy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Names *bool `json:"names"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.Names == nil {
		s.fail(w, r, domain.Invalid("say whether reads name people: {\"names\": true} or false"))
		return
	}
	if s.reads == nil {
		s.fail(w, r, domain.Invalid("reads are not recorded here"))
		return
	}
	p, err := s.reads.SetPolicy(r.Context(), ActorFrom(r.Context()), *req.Names)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": p})
}
