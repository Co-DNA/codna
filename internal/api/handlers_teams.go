package api

import (
	"net/http"

	"github.com/Co-DNA/codna/internal/teams"
)

// handleTeamsProgress tells the signed-in person how fetching Teams
// recordings goes (docs/adr/0041): when CoDNA last asked Microsoft, their
// own recordings on their way, and whether Microsoft has stopped answering
// about their meetings. Where none are fetched it says only that.
func (s *Server) handleTeamsProgress(w http.ResponseWriter, r *http.Request) {
	if s.teams == nil {
		writeJSON(w, http.StatusOK, map[string]any{"fetched": false})
		return
	}
	p, err := s.teams.For(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Fetched bool `json:"fetched"`
		teams.Progress
	}{true, p})
}
