package automation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// A script puts a question to people (docs/adr/0045) as its automation's
// owner, after the run, and the answer runs the same automation again: as
// 0030's call answers do, with the answer, what the script asked to be
// handed back, and which step of its chain this is.

// MaxQuestionsPerRun is how many questions one run may put. The question's
// own limits hold too: waiting from its owner in all, and on one person or
// group.
const MaxQuestionsPerRun = 10

// queuedQuestion is a question that may be put: what, and the step its
// answer runs.
type queuedQuestion struct {
	in   question.Input
	step question.Step
}

// scriptQuestion is a question as a script writes it.
type scriptQuestion struct {
	To      []string          `json:"to"`
	Text    string            `json:"text"`
	Draft   *string           `json:"draft"`
	Answers []question.Option `json:"answers"`
	Not     []string          `json:"not"`
	Due     string            `json:"due"`
	Data    json.RawMessage   `json:"data"`
}

// questionOf answers the question a script put, or why it may not be put:
// one the question itself refuses, past the run's limit, or with a then too
// big or a chain too long. Checked here, so a refusal is recorded and the
// run's other actions go ahead.
func (r *Runner) questionOf(
	ctx context.Context, owner domain.Actor, a Automation, trigger Trigger, action sandbox.Action, t *tally,
) (*queuedQuestion, string) {
	if t.questions >= MaxQuestionsPerRun {
		return nil, fmt.Sprintf("a run puts at most %d questions", MaxQuestionsPerRun)
	}
	var given scriptQuestion
	if p := bytes.TrimSpace(action.Payload); len(p) == 0 || string(p) == "null" {
		return nil, "a question needs { to, text, answers }: whom it is for, what is being decided, and the answers they may give"
	} else if err := json.Unmarshal(p, &given); err != nil {
		return nil, "a question is { to, text, answers, draft, not, due, data }: " + err.Error()
	}
	in := question.Input{To: given.To, Text: given.Text, Draft: given.Draft, Answers: given.Answers, Not: given.Not, Data: given.Data}
	if due := strings.TrimSpace(given.Due); due != "" {
		at, err := time.Parse(time.RFC3339, due)
		if err != nil {
			return nil, fmt.Sprintf("due is a time such as 2026-11-13T17:00:00+04:00, not %q", given.Due)
		}
		in.Due = &at
	}
	then := bytes.TrimSpace(action.Then)
	switch {
	case len(then) > connection.MaxThenBytes:
		return nil, fmt.Sprintf("its then is %d KB; a question hands back at most %d KB", len(then)>>10, connection.MaxThenBytes>>10)
	case trigger.Step >= connection.MaxSteps:
		return nil, fmt.Sprintf("this is step %d of its chain, and a chain runs at most %d: it can't put a question", trigger.Step, connection.MaxSteps)
	}
	if err := question.New(r.store).Check(ctx, owner, in); err != nil {
		return nil, domain.Message(err)
	}
	t.questions++
	return &queuedQuestion{in: in, step: question.Step{Automation: a.ID, Then: json.RawMessage(then), Step: trigger.Step + 1}}, ""
}

// putQuestion puts the question, as the owner, named with the automation.
func (r *Runner) putQuestion(ctx context.Context, owner domain.Actor, a Automation, q *queuedQuestion) error {
	if q == nil {
		return errors.New("the question was not checked")
	}
	ctx = domain.WithVia(ctx, domain.ViaAutomationNamed(a.Name))
	step := q.step
	_, err := question.New(r.store).Put(ctx, owner, q.in, &step)
	if errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrInvalid) {
		// Its limits were reached, or whom it was for changed, since it was
		// checked: said in the record, and the run's other actions stand.
		return alreadyDone(domain.Message(err))
	}
	return err
}

// withReply adds the answer a next step was given to what its record keeps,
// first, as event.answer (docs/adr/0045).
func withReply(inputs json.RawMessage, t Trigger) json.RawMessage {
	var list []map[string]any
	if len(inputs) > 0 {
		if err := json.Unmarshal(inputs, &list); err != nil {
			return inputs
		}
	}
	entry := map[string]any{
		"input": "event.answer", "kind": "question", "question_id": t.Reply.Question,
		"status": t.Reply.Status, "answer": t.Reply, "step": t.Step,
	}
	raw, err := json.Marshal(append([]map[string]any{entry}, list...))
	if err != nil {
		return inputs
	}
	return raw
}

// questionAnswered runs the next step of the automation whose script put a
// question that was answered or expired. A switched-off automation's step is
// dropped, and the question's record says so; a deleted one's question was
// withdrawn with it.
func (c *Consumer) questionAnswered(ctx context.Context, ev outbox.Event) error {
	if ev.SubjectID == nil {
		return nil
	}
	row, err := c.store.GetQuestionRow(ctx, *ev.SubjectID)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the question: %w", err)
	}
	if row.NextRunID != nil || row.ThenNote != nil || row.AutomationID == nil {
		return nil // handled already, or nothing is left to hear it
	}
	note := func(why string) error {
		return c.store.SetQuestionNext(ctx, sqlcgen.SetQuestionNextParams{ID: row.ID, ThenNote: &why})
	}
	arow, err := c.store.GetAutomation(ctx, *row.AutomationID)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the automation: %w", err)
	}
	a := view(arow)
	if !a.Enabled {
		return note("its answer was not handed back: the automation was switched off")
	}
	owner, err := c.auth.ActorByID(ctx, a.OwnerID)
	if err != nil { // an owner who has left is no actor
		return note("its answer was not handed back: the automation's owner has left")
	}
	q, err := question.New(c.store).Get(ctx, owner, row.ID)
	if err != nil {
		return note("its answer could not be read as the automation's owner")
	}
	reply := q.Reply()
	step := 1
	if row.ThenStep != nil {
		step = int(*row.ThenStep)
	}
	run, err := c.runner.Run(outbox.WithChainDepth(ctx, outbox.DepthOf(ev)), a, Trigger{
		EventID: &ev.ID, Type: question.EventAnswered, At: ev.CreatedAt, Depth: outbox.DepthOf(ev),
		Reply: &reply, Then: json.RawMessage(row.ThenValue), Step: step,
	})
	if err != nil {
		return err
	}
	return c.store.SetQuestionNext(ctx, sqlcgen.SetQuestionNextParams{ID: row.ID, NextRunID: &run.ID})
}

/* ------------------------------- a question was put, or is coming due -- */

// questionRaised runs the automations on question.put or question.reminder
// whose owner may see the question: its asker's side (the asker, the
// automation's owner, an asking agent's steward) or someone it waits on.
// Nobody else hears that it was asked, of whom: no automation is a way
// round who may see a question (docs/adr/0045).
func (c *Consumer) questionRaised(ctx context.Context, ev outbox.Event) error {
	if ev.SubjectID == nil {
		return nil
	}
	matches, err := c.matching(ctx, ev, nil)
	if err != nil || len(matches) == 0 {
		return err
	}
	qs := question.New(c.store)
	var waitingOn []question.Person
	for _, row := range matches {
		a := view(row)
		owner, err := c.auth.ActorByID(ctx, a.OwnerID)
		if err != nil {
			c.log.Error("automation owner not found", "automation", a.ID, "error", err)
			continue
		}
		q, err := qs.Get(ctx, owner, *ev.SubjectID)
		if err != nil {
			// Not theirs to see, or gone: nothing to hear.
			continue
		}
		if q.Status != question.Waiting {
			// Answered or withdrawn before this was heard: a notice now
			// would ask for an answer nobody can give.
			continue
		}
		if waitingOn == nil {
			if waitingOn, err = qs.WaitingOn(ctx, q.ID); err != nil {
				return err
			}
		}
		trigger := Trigger{
			EventID: &ev.ID, Type: ev.Type, At: ev.CreatedAt, Depth: outbox.DepthOf(ev),
			Question: &q, WaitingOn: waitingOn, QuestionURL: c.runner.publicURL + "/questions/" + q.ID.String(),
		}
		if _, err := c.runner.Run(ctx, a, trigger); err != nil {
			c.log.Error("automation run failed",
				"automation", a.ID, "name", a.Name, "event", ev.ID, "error", err)
		}
	}
	return nil
}

// questionForScript is a question as a notice needs it: what is asked, by
// whom, of whom, by when, and where it is answered. The asker's own data
// only reaches the asker's side, as everywhere.
func questionForScript(q question.Question, waitingOn []question.Person, url string) map[string]any {
	answers := make([]string, 0, len(q.Answers))
	for _, o := range q.Answers {
		answers = append(answers, o.Label)
	}
	people := make([]map[string]any, 0, len(waitingOn))
	for _, p := range waitingOn {
		people = append(people, map[string]any{"email": p.Email, "name": p.Name})
	}
	asker := map[string]any{"name": q.AskedBy.Name, "email": q.AskedBy.Email}
	if q.AskedBy.Agent != "" {
		asker["agent"] = q.AskedBy.Agent
	}
	out := map[string]any{
		"id": q.ID.String(), "url": url, "text": q.Text, "answers": answers,
		"asked_by": asker, "who": q.Who(), "to": q.To, "waiting_on": people,
		"status": q.Status, "asked_at": q.CreatedAt.UTC().Format(time.RFC3339),
		"due": nil, "draft": q.Draft != nil, "mine": q.Mine,
	}
	if q.Automation != "" {
		out["automation"] = q.Automation
	}
	if q.Due != nil {
		out["due"] = q.Due.UTC().Format(time.RFC3339)
	}
	if q.Mine && len(q.Data) > 0 {
		out["data"] = q.Data
	}
	return out
}
