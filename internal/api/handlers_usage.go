package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/usage"
)

// handleUsage is how the instance is used: the last `weeks` calendar weeks
// (8 unless asked, at most 52), the last seven days, and each person. Counts
// only -- people are named, as on GET /api/users, but no document is.
func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	report, err := s.usage.Report(r.Context(), ActorFrom(r.Context()), int(intParam(r, "weeks", 8)))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewUsage(report))
}

type usageView struct {
	Weeks        []periodView      `json:"weeks"`
	Last7Days    periodView        `json:"last_7_days"`
	People       []usagePersonView `json:"people"`
	CountedSince *time.Time        `json:"counted_since"`
	// Questions are who put and answered the most questions in these weeks
	// (docs/adr/0045); each period has its own counts.
	Questions questionPeopleView `json:"questions"`
}

type questionPeopleView struct {
	Askers    []questionPersonView `json:"askers"`
	Answerers []questionPersonView `json:"answerers"`
}

type questionPersonView struct {
	ID            uuid.UUID `json:"id"`
	Email         string    `json:"email"`
	Name          string    `json:"name"`
	Agent         string    `json:"agent,omitempty"`
	Count         int64     `json:"count"`
	ByAutomations int64     `json:"by_automations,omitempty"`
	MedianSeconds *float64  `json:"median_seconds,omitempty"`
}

type questionCountsView struct {
	Put                 int64    `json:"put"`
	Answered            int64    `json:"answered"`
	Expired             int64    `json:"expired"`
	Withdrawn           int64    `json:"withdrawn"`
	MedianAnswerSeconds *float64 `json:"median_answer_seconds"`
}

type periodView struct {
	// Start is the first day, UTC. A week is seven days from it.
	Start   string               `json:"start"`
	People  peopleCountsView     `json:"people"`
	SignIns int64                `json:"sign_ins"`
	Pages   map[string]pagesView `json:"pages"`
	Tools   []toolCallsView      `json:"tools"`
	// Questions are the questions put to people in it, and how they ended.
	Questions questionCountsView `json:"questions"`
}

type peopleCountsView struct {
	Active     int64 `json:"active"`
	Writing    int64 `json:"writing"`
	OnWeb      int64 `json:"on_web"`
	WithAgents int64 `json:"with_agents"`
}

type pagesView struct {
	Created int64 `json:"created"`
	Edited  int64 `json:"edited"`
	Edits   int64 `json:"edits"`
	Written int64 `json:"written"`
}

type toolCallsView struct {
	Tool    string `json:"tool"`
	OK      int64  `json:"ok"`
	Refused int64  `json:"refused"`
	Error   int64  `json:"error"`
}

type usagePersonView struct {
	ID           uuid.UUID       `json:"id"`
	Email        string          `json:"email"`
	Name         string          `json:"name"`
	Active       bool            `json:"active"`
	LastActiveAt *time.Time      `json:"last_active_at"`
	SignIns      int64           `json:"sign_ins"`
	WebDays      int64           `json:"web_days"`
	PagesCreated int64           `json:"pages_created"`
	PagesEdited  int64           `json:"pages_edited"`
	Edits        int64           `json:"edits"`
	PagesWritten int64           `json:"pages_written"`
	Tools        []toolCallsView `json:"tools"`
}

func viewUsage(r usage.Report) usageView {
	v := usageView{
		Weeks:        make([]periodView, 0, len(r.Weeks)),
		Last7Days:    viewPeriod(r.Recent),
		People:       make([]usagePersonView, 0, len(r.People)),
		CountedSince: r.CountedSince,
		Questions: questionPeopleView{
			Askers: viewQuestionPeople(r.Askers), Answerers: viewQuestionPeople(r.Answerers),
		},
	}
	for _, p := range r.Weeks {
		v.Weeks = append(v.Weeks, viewPeriod(p))
	}
	for _, p := range r.People {
		v.People = append(v.People, usagePersonView{
			ID: p.ID, Email: p.Email, Name: p.Name, Active: p.Active, LastActiveAt: p.LastActiveAt,
			SignIns: p.SignIns, WebDays: p.WebDays,
			PagesCreated: p.PagesCreated, PagesEdited: p.PagesEdited, Edits: p.Edits, PagesWritten: p.PagesWritten,
			Tools: viewTools(p.Tools),
		})
	}
	return v
}

func viewPeriod(p usage.Period) periodView {
	v := periodView{
		Start: p.Start.Format(time.DateOnly),
		People: peopleCountsView{
			Active: p.People.Active, Writing: p.People.Writing,
			OnWeb: p.People.OnWeb, WithAgents: p.People.WithAgents,
		},
		SignIns: p.SignIns,
		Pages:   map[string]pagesView{},
		Tools:   viewTools(p.Tools),
		Questions: questionCountsView{
			Put: p.Questions.Put, Answered: p.Questions.Answered, Expired: p.Questions.Expired,
			Withdrawn: p.Questions.Withdrawn, MedianAnswerSeconds: p.Questions.MedianAnswerSeconds,
		},
	}
	for space, n := range p.Pages {
		v.Pages[string(space)] = pagesView{Created: n.Created, Edited: n.Edited, Edits: n.Edits, Written: n.Written}
	}
	return v
}

func viewTools(list []usage.ToolCalls) []toolCallsView {
	out := make([]toolCallsView, 0, len(list))
	for _, t := range list {
		out = append(out, toolCallsView{Tool: t.Tool, OK: t.OK, Refused: t.Refused, Error: t.Error})
	}
	return out
}

func viewQuestionPeople(list []usage.QuestionPerson) []questionPersonView {
	out := make([]questionPersonView, 0, len(list))
	for _, p := range list {
		out = append(out, questionPersonView{
			ID: p.ID, Email: p.Email, Name: p.Name, Agent: p.Agent,
			Count: p.Count, ByAutomations: p.ByAutomations, MedianSeconds: p.MedianSeconds,
		})
	}
	return out
}
