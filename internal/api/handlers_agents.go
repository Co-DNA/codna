package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/people"
)

// Agents (docs/adr/0021). Management makes them, names who answers for them
// and ends them; a person asks only which agents they answer for.

type agentView struct {
	ID          uuid.UUID    `json:"id"`
	Slug        string       `json:"slug"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Active      bool         `json:"active"`
	Subject     string       `json:"subject,omitempty"`
	Responsible []personView `json:"responsible,omitempty"`
	CreatedAt   *time.Time   `json:"created_at,omitempty"`
	LastUsedAt  *time.Time   `json:"last_used_at"`
	// AskersCount is how many people may ask it (docs/adr/0051), for a
	// share's warning; only its responsible people are told.
	AskersCount *int `json:"askers_count,omitempty"`
}

func viewAgent(a people.Agent) agentView {
	v := agentView{
		ID: a.ID, Slug: a.Slug, Name: a.Name, Description: a.Description, Active: a.Active,
		Subject: a.Subject, LastUsedAt: a.LastUsedAt,
	}
	if !a.CreatedAt.IsZero() {
		v.CreatedAt = &a.CreatedAt
	}
	if a.Responsible != nil {
		v.Responsible = make([]personView, 0, len(a.Responsible))
		for _, p := range a.Responsible {
			v.Responsible = append(v.Responsible, viewPerson(p))
		}
	}
	return v
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug        string   `json:"slug"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Subject     string   `json:"subject"`
		Responsible []string `json:"responsible"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.people.CreateAgent(r.Context(), ActorFrom(r.Context()), people.AgentInput{
		Slug: req.Slug, Name: req.Name, Description: req.Description,
		Subject: req.Subject, Responsible: req.Responsible,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"agent": viewAgent(a)})
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.people.Agents(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]agentView, 0, len(agents))
	for _, a := range agents {
		out = append(out, viewAgent(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": out})
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	a, err := s.people.Agent(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": viewAgent(a)})
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Active      *bool   `json:"active"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.people.UpdateAgent(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), people.AgentChange{
		Name: req.Name, Description: req.Description, Active: req.Active,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": viewAgent(a)})
}

func (s *Server) handleSetAgentResponsible(w http.ResponseWriter, r *http.Request) {
	var req struct {
		People []string `json:"people"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.people.SetAgentResponsible(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req.People)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": viewAgent(a)})
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	if err := s.people.DeleteAgent(r.Context(), ActorFrom(r.Context()), r.PathValue("id"),
		r.URL.Query().Get("transfer_to")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMyAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.people.AgentsFor(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]agentView, 0, len(agents))
	for _, a := range agents {
		v := agentView{ID: a.ID, Slug: a.Slug, Name: a.Name, Description: a.Description, Active: a.Active}
		if s.chat != nil {
			if n, err := s.chat.AskersCount(r.Context(), a.ID); err == nil {
				v.AskersCount = &n
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": out})
}

type agentPageRefView struct {
	ID        uuid.UUID  `json:"id"`
	Address   string     `json:"address"`
	Title     string     `json:"title"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

func viewAgentPageRef(p people.AgentPageRef) agentPageRefView {
	v := agentPageRefView{ID: p.ID, Address: p.Address.String(), Title: p.Title}
	if !p.UpdatedAt.IsZero() {
		v.UpdatedAt = &p.UpdatedAt
	}
	return v
}

// handleAgentPage is an agent's page, for one of its responsible people.
func (s *Server) handleAgentPage(w http.ResponseWriter, r *http.Request) {
	page, err := s.people.AgentPageFor(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), time.Now().UTC())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type knowledge struct {
		Document   agentPageRefView `json:"document"`
		Permission string           `json:"permission"`
		Reason     string           `json:"reason"`
		GrantedAt  time.Time        `json:"granted_at"`
		GrantedBy  *personView      `json:"granted_by,omitempty"`
	}
	type read struct {
		Document agentPageRefView `json:"document"`
		Count    int64            `json:"count"`
		LastAt   time.Time        `json:"last_at"`
	}
	type toolDay struct {
		Day   string `json:"day"`
		Tool  string `json:"tool"`
		Count int64  `json:"count"`
	}
	type view struct {
		Person   personView `json:"person"`
		LastAt   time.Time  `json:"last_at"`
		Requests int64      `json:"requests"`
	}
	out := struct {
		Agent     agentView          `json:"agent"`
		Knowledge []knowledge        `json:"knowledge"`
		Pages     []agentPageRefView `json:"pages"`
		Reads     []read             `json:"reads"`
		Tools     []toolDay          `json:"tools"`
		Views     []view             `json:"views"`
	}{Agent: viewAgent(page.Agent)}
	out.Agent.Subject = "" // the identity provider's business, not the page's
	out.Knowledge = make([]knowledge, 0, len(page.Knowledge))
	for _, k := range page.Knowledge {
		item := knowledge{Document: viewAgentPageRef(k.Page), Permission: string(k.Permission), Reason: k.Reason, GrantedAt: k.GrantedAt}
		if k.GrantedBy != nil {
			p := viewPerson(*k.GrantedBy)
			item.GrantedBy = &p
		}
		out.Knowledge = append(out.Knowledge, item)
	}
	out.Pages = make([]agentPageRefView, 0, len(page.Pages))
	for _, p := range page.Pages {
		out.Pages = append(out.Pages, viewAgentPageRef(p))
	}
	out.Reads = make([]read, 0, len(page.Reads))
	for _, rd := range page.Reads {
		out.Reads = append(out.Reads, read{Document: viewAgentPageRef(rd.Page), Count: rd.Count, LastAt: rd.LastAt})
	}
	out.Tools = make([]toolDay, 0, len(page.Tools))
	for _, t := range page.Tools {
		out.Tools = append(out.Tools, toolDay{Day: t.Day.Format("2006-01-02"), Tool: t.Tool, Count: t.Count})
	}
	out.Views = make([]view, 0, len(page.Views))
	for _, v := range page.Views {
		out.Views = append(out.Views, view{Person: viewPerson(v.Person), LastAt: v.LastAt, Requests: v.Requests})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRemoveFromAgent takes one page out of an agent's knowledge.
func (s *Server) handleRemoveFromAgent(w http.ResponseWriter, r *http.Request) {
	if err := s.sharing.RevokeFromAgent(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), r.PathValue("doc")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
