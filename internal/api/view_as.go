package api

import (
	"context"
	"net/http"

	"github.com/Co-DNA/codna/internal/domain"
)

// Viewing as an agent (docs/adr/0021). A person responsible for an agent sends
// X-Codna-View-As: <slug> and sees the knowledge base as the agent does --
// the tree, folders, pages and search -- read only. Every use is counted
// where the agent's other responsible people see it.

// ViewAsHeader names the agent being viewed as.
const ViewAsHeader = "X-Codna-View-As"

// viewableAsAgent are the routes that answer as the agent: reading pages and
// finding them. Nothing that shares, writes or tells the person something of
// their own.
var viewableAsAgent = map[string]bool{
	"GET /api/documents":                          true,
	"GET /api/documents/by-address":               true,
	"GET /api/documents/tree":                     true,
	"GET /api/folders":                            true,
	"GET /api/documents/{id}":                     true,
	"GET /api/documents/{id}/history":             true,
	"GET /api/documents/{id}/revisions/{version}": true,
	"GET /api/documents/{id}/diff":                true,
	"GET /api/documents/{id}/backlinks":           true,
	"GET /api/graph":                              true,
	"GET /api/documents/{id}/as-agent":            true,
	"GET /api/documents/{id}/ai-written":          true,
	"GET /api/documents/{id}/files":               true,
	"GET /api/files/{path...}":                    true,
	"GET /api/search":                             true,
}

// viewAs answers a viewable route as the agent named in the header, for one
// of its responsible people; without the header, as the person.
func (s *Server) viewAs(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := r.Header.Get(ViewAsHeader)
		if slug == "" {
			next(w, r)
			return
		}
		person := ActorFrom(r.Context())
		agent, err := s.people.AgentToView(r.Context(), person, slug)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.usage.ViewedAs(r.Context(), agent.ID, person.ID)
		next(w, r.WithContext(context.WithValue(r.Context(), ctxActor, agent)))
	}
}

// notWhileViewing refuses a change made while viewing as an agent: the view
// is looking, and a click meant inside it must not act as the person.
func (s *Server) notWhileViewing(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(ViewAsHeader) != "" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			s.fail(w, r, domain.Denied("change anything while viewing as an agent: the view is read only",
				domain.Decision{Reason: domain.ReasonAgent}))
			return
		}
		next(w, r)
	}
}
