package api

import (
	"net/http"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
)

// Skill writers (docs/adr/0022): the people whose skills reach other
// people's AI tools. Management names them; a skill anyone else saved last
// is listed for that person alone.

// handleSkillWriters says who they are.
func (s *Server) handleSkillWriters(w http.ResponseWriter, r *http.Request) {
	writers, err := s.people.SkillWriters(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"writers": skillWritersView(writers)})
}

// handleSetSkillWriters names them: the whole list, each by email or id.
// An empty list leaves every skill with whoever saved it.
func (s *Server) handleSetSkillWriters(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Writers *[]string `json:"writers"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.Writers == nil {
		s.fail(w, r, domain.Invalid("name the skill writers: {\"writers\": [\"dana@acme.test\"]}, or [] for none"))
		return
	}
	writers, err := s.people.SetSkillWriters(r.Context(), ActorFrom(r.Context()), *req.Writers)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"writers": skillWritersView(writers)})
}

func skillWritersView(writers []people.Person) []personView {
	out := make([]personView, 0, len(writers))
	for _, p := range writers {
		out = append(out, personView{ID: p.ID, Name: p.Name, Email: p.Email})
	}
	return out
}
