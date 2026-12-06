package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/question"
)

// Where an agent account's answers go (docs/adr/0045, step 3): its
// responsible people, and management, set the connection; its responsible
// people also see the questions it asked and how each answer's post went.

type answerConnectionView struct {
	ID    uuid.UUID `json:"id"`
	Ref   string    `json:"ref"`
	Label string    `json:"label"`
	Kind  string    `json:"kind"`
}

type answerDeliveryView struct {
	Status     string     `json:"status"`
	Connection string     `json:"connection"`
	Attempts   int        `json:"attempts"`
	Error      string     `json:"error,omitempty"`
	At         *time.Time `json:"at"`
}

type agentQuestionView struct {
	ID       uuid.UUID           `json:"id"`
	Text     string              `json:"text"`
	To       []string            `json:"to"`
	Status   string              `json:"status"`
	Answer   *string             `json:"answer"`
	EndedBy  string              `json:"ended_by,omitempty"`
	AskedAt  time.Time           `json:"asked_at"`
	EndedAt  *time.Time          `json:"ended_at"`
	Delivery *answerDeliveryView `json:"delivery"`
}

type agentAnswersView struct {
	Slug         string                 `json:"slug"`
	Name         string                 `json:"name"`
	Connection   *answerConnectionView  `json:"connection"`
	SetBy        string                 `json:"set_by,omitempty"`
	ByManagement bool                   `json:"by_management"`
	SetAt        *time.Time             `json:"set_at"`
	Stopped      string                 `json:"stopped,omitempty"`
	Choices      []answerConnectionView `json:"choices"`
	Questions    []agentQuestionView    `json:"questions,omitempty"`
}

func viewAnswerConnection(c connection.Connection) answerConnectionView {
	return answerConnectionView{ID: c.ID, Ref: c.Ref, Label: c.Label(), Kind: c.Kind}
}

func viewAgentAnswers(a question.AgentAnswers) agentAnswersView {
	v := agentAnswersView{
		Slug: a.Slug, Name: a.Name, ByManagement: a.ByManagement, SetAt: a.SetAt, Stopped: a.Stopped,
		Choices: make([]answerConnectionView, 0, len(a.Choices)),
	}
	if a.Connection != nil {
		c := viewAnswerConnection(*a.Connection)
		v.Connection = &c
		if !a.ByManagement {
			v.SetBy = a.SetBy.String()
		}
	}
	for _, c := range a.Choices {
		v.Choices = append(v.Choices, viewAnswerConnection(c))
	}
	if a.Questions != nil {
		v.Questions = make([]agentQuestionView, 0, len(a.Questions))
		for _, q := range a.Questions {
			qv := agentQuestionView{
				ID: q.ID, Text: q.Text, To: q.To, Status: q.Status, Answer: q.Answer,
				AskedAt: q.AskedAt, EndedAt: q.EndedAt,
			}
			if qv.To == nil {
				qv.To = []string{}
			}
			if q.Status == question.Answered || q.Status == question.Withdrawn {
				qv.EndedBy = q.EndedBy.String()
			}
			if d := q.Delivery; d != nil {
				qv.Delivery = &answerDeliveryView{Status: d.Status, Connection: d.Connection, Attempts: d.Attempts, Error: d.Error, At: d.At}
			}
			v.Questions = append(v.Questions, qv)
		}
	}
	return v
}

func (s *Server) handleAgentAnswers(w http.ResponseWriter, r *http.Request) {
	if s.questions == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.questions.AgentAnswers(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewAgentAnswers(got))
}

// handleSetAgentAnswers sets the connection; a null or empty one stops
// posting, and the agent reads its answers over MCP.
func (s *Server) handleSetAgentAnswers(w http.ResponseWriter, r *http.Request) {
	if s.questions == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Connection *string `json:"connection"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	conn := ""
	if req.Connection != nil {
		conn = *req.Connection
	}
	got, err := s.questions.SetAgentAnswers(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), conn)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewAgentAnswers(got))
}
