package api

import (
	"github.com/Co-DNA/codna/internal/people"
	"net/http"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
)

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.people.ListGroups(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": viewGroups(groups)})
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Slug        string `json:"slug"`
		Description string `json:"description"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	g, err := s.people.CreateGroup(r.Context(), ActorFrom(r.Context()), req.Name, req.Slug, req.Description)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"group": viewGroup(g)})
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	g, err := s.people.UpdateGroup(r.Context(), ActorFrom(r.Context()), id, req.Name, req.Description)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"group": viewGroup(g)})
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(w, r)
	if !ok {
		return
	}
	if err := s.people.DeleteGroup(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGroupMembers(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(w, r)
	if !ok {
		return
	}
	members, err := s.people.Members(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": viewMembers(members)})
}

func (s *Server) handleAddGroupMember(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(w, r)
	if !ok {
		return
	}
	var req struct {
		User string `json:"user"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	m, err := s.people.AddMember(r.Context(), ActorFrom(r.Context()), id, req.User)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"member": viewMember(m)})
}

func (s *Server) handleRemoveGroupMember(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(w, r)
	if !ok {
		return
	}
	user := r.URL.Query().Get("user")
	if user == "" {
		s.fail(w, r, domain.Invalid("which user? pass ?user=<email or id>"))
		return
	}
	if err := s.people.RemoveMember(r.Context(), ActorFrom(r.Context()), id, user); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.people.ListUsers(r.Context(), ActorFrom(r.Context()),
		intParam(r, "limit", 100), intParam(r, "offset", 0))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": viewUsers(users)})
}

// handleMyGroups answers "why can I see this?" for the person asking.
func (s *Server) handleMyGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.people.MyGroups(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": viewGroups(groups)})
}

// handleMyPeople is who the person asking can name when sharing: only people
// they could already learn about (people.Known says how).
func (s *Server) handleMyPeople(w http.ResponseWriter, r *http.Request) {
	known, err := s.people.Known(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]personView, 0, len(known))
	for _, p := range known {
		out = append(out, viewPerson(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"people": out})
}

func (s *Server) handleSetUserActive(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("user"))
		return
	}
	var req struct {
		Active bool `json:"active"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	u, err := s.people.SetActive(r.Context(), ActorFrom(r.Context()), id, req.Active)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": viewUser(u)})
}

// handleSetUserRole answers a console from before there was management.
// There are no roles to set: people are people, and running the instance is
// management's. Kept for one release so the answer is clear rather than a 404.
func (s *Server) handleSetUserRole(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]any{"error": map[string]string{
		"code": "gone",
		"message": "there are no roles any more: people are people, and running the " +
			"instance is management's, through a manage token (docs/adr/0013)",
	}})
}

func (s *Server) groupID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("group"))
		return uuid.Nil, false
	}
	return id, true
}

// handleGetUser is someone and what they own: what a deactivation dialog
// needs to say what a transfer would move.
func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("person"))
		return
	}
	u, owns, err := s.people.Person(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": viewUser(u), "owns": viewOwns(owns)})
}

// handleTransfer hands what a deactivated person owns to someone who stays.
func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("person"))
		return
	}
	var req struct {
		To string `json:"to"`
		// Both default to true: a transfer moves everything unless told not to.
		Documents   *bool `json:"documents"`
		Automations *bool `json:"automations"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	opts := people.TransferOptions{Documents: true, Automations: true}
	if req.Documents != nil {
		opts.Documents = *req.Documents
	}
	if req.Automations != nil {
		opts.Automations = *req.Automations
	}
	t, err := s.people.Transfer(r.Context(), ActorFrom(r.Context()), id, req.To, opts)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transfer": viewTransfer(t)})
}
