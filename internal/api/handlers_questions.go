package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/question"
)

// Questions put to people (adr/0045). Whoever a question reached answers it
// here, from the web pages: the answer route takes a signed-in person's
// session, never a token, so no tool answers for anyone.

func (s *Server) handlePutQuestion(w http.ResponseWriter, r *http.Request) {
	var req struct {
		To      []string          `json:"to"`
		Text    string            `json:"text"`
		Draft   *string           `json:"draft"`
		Answers []question.Option `json:"answers"`
		Not     []string          `json:"not"`
		Due     *time.Time        `json:"due"`
		Data    json.RawMessage   `json:"data"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	q, err := s.questions.Put(r.Context(), ActorFrom(r.Context()), question.Input{
		To: req.To, Text: req.Text, Draft: req.Draft, Answers: req.Answers, Not: req.Not, Due: req.Due, Data: req.Data,
	}, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"question": viewQuestion(q)})
}

// handleMyQuestions lists the questions put to this person (which=for_me,
// the default) or the ones they asked (which=asked), waiting ones first.
func (s *Server) handleMyQuestions(w http.ResponseWriter, r *http.Request) {
	list, err := s.questions.List(r.Context(), ActorFrom(r.Context()),
		r.URL.Query().Get("which"), r.URL.Query().Get("status"), intParam(r, "limit", 50))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, q := range list {
		out = append(out, viewQuestion(q))
	}
	writeJSON(w, http.StatusOK, map[string]any{"questions": out})
}

func (s *Server) handleGetQuestion(w http.ResponseWriter, r *http.Request) {
	id, ok := s.questionID(w, r)
	if !ok {
		return
	}
	q, err := s.questions.Get(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"question": viewQuestion(q)})
}

// handleAnswerQuestion records the answer of the person signed in. A token
// is refused by the service: an answer is the person's own click.
func (s *Server) handleAnswerQuestion(w http.ResponseWriter, r *http.Request) {
	id, ok := s.questionID(w, r)
	if !ok {
		return
	}
	var req struct {
		Answer  string  `json:"answer"`
		Comment string  `json:"comment"`
		Draft   *string `json:"draft"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	q, err := s.questions.Answer(r.Context(), ActorFrom(r.Context()), id, question.AnswerInput{
		Answer: req.Answer, Comment: req.Comment, Draft: req.Draft,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"question": viewQuestion(q)})
}

func (s *Server) handleWithdrawQuestion(w http.ResponseWriter, r *http.Request) {
	id, ok := s.questionID(w, r)
	if !ok {
		return
	}
	q, err := s.questions.Withdraw(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"question": viewQuestion(q)})
}

func (s *Server) questionID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("question"))
		return uuid.Nil, false
	}
	return id, true
}

// viewQuestion is a question as the web app shows it. The asker's data and
// what went back are in reply, for the asker's side only.
func viewQuestion(q question.Question) map[string]any {
	options := make([]map[string]any, 0, len(q.Answers))
	for _, o := range q.Answers {
		options = append(options, map[string]any{"label": o.Label, "comment": o.Comment, "changes": o.Changes})
	}
	out := map[string]any{
		"id": q.ID, "status": q.Status, "who": q.Who(), "automation": q.Automation,
		"asked_by": map[string]any{"name": q.AskedBy.Name, "email": q.AskedBy.Email, "agent": q.AskedBy.Agent},
		"to":       q.To, "text": q.Text, "draft": q.Draft, "answers": options, "shown": q.Shown,
		"due": q.Due, "created_at": q.CreatedAt, "ended_at": q.EndedAt,
		"may_answer": q.MayAnswer, "mine": q.Mine, "via": q.Via,
	}
	if a := q.Answer; a != nil {
		out["answer"] = map[string]any{
			"label": a.Label, "by": map[string]any{"name": a.By.Name, "email": a.By.Email},
			"at": a.At, "comment": a.Comment, "draft": a.Draft, "changed": a.Changed,
		}
	} else if q.Status == question.Withdrawn && q.EndedBy.ID != nil {
		out["withdrawn_by"] = q.EndedBy.String()
	}
	if q.Mine {
		out["reply"] = q.Reply()
	}
	return out
}
