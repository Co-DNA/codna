package automation_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/question"
)

/* ------------------------------------ a question's answer runs the next step (0045) -- */

const asksNino = `export default function ({ event, actions }) {
  if (event.type === 'question.answered') {
    actions.log('step ' + event.step + ': ' + event.answer.status + ' ' + (event.answer.answer || '') +
      ' by ' + (event.answer.by ? event.answer.by.email : 'nobody') + ' draft ' + event.answer.draft +
      ' data ' + JSON.stringify(event.answer.data) + ' then ' + JSON.stringify(event.then))
    return
  }
  actions.putQuestion({
    to: ['nino@codna.test'], text: 'Send this reply?', draft: 'Dear customer',
    answers: [{ label: 'Send it', changes: true }, { label: "Don't send", comment: true }],
    data: { ticket: 4471 }
  }, { then: { ticket: 4471 } })
}`

// answering carries the outbox through the automations, so a question's
// answer runs its next step.
func answering(t *testing.T) {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := outbox.New(st, []outbox.Consumer{
		automation.NewConsumer(st, docs, runner, authSvc, quiet),
	}, outbox.WithLogger(quiet), outbox.WithRetryDelay(time.Millisecond, time.Millisecond))
	for range 3 {
		if _, err := w.DrainOnce(ctx()); err != nil {
			t.Fatal(err)
		}
	}
}

func signedIn(a domain.Actor) domain.Actor {
	a.Via = domain.AuthSession
	return a
}

// A script puts a question as its owner, named with its automation; the
// person's answer runs the same automation again, given the answer and what
// the script asked to be handed back. The question's record links to that
// run, and the run keeps the answer.
func TestAScriptsQuestionIsAnsweredAndRunsTheNextStep(t *testing.T) {
	reset(t)
	dana, nino := newActor(t, "dana"), newActor(t, "nino")
	doc := newDoc(t, dana, "Complaint")
	a := register(t, dana, automation.Input{Name: "refunds", Script: asksNino})

	first := fire(t, a, &doc, dana)
	if first.Status != automation.StatusOK || len(first.Actions) != 1 || !first.Actions[0].Applied {
		t.Fatalf("first step: %+v", first)
	}
	qs := question.New(st)
	waiting, err := qs.List(ctx(), nino, "for_me", question.Waiting, 10)
	if err != nil || len(waiting) != 1 {
		t.Fatalf("nino's questions: %+v, %v", waiting, err)
	}
	q := waiting[0]
	if q.Who() != "dana (automation refunds)" || q.Via != "automation:refunds" || q.Data != nil {
		t.Errorf("asked as %q via %q, shown data %s", q.Who(), q.Via, q.Data)
	}
	if mine, _ := qs.List(ctx(), dana, "asked", "", 10); len(mine) != 1 || !mine[0].Mine {
		t.Errorf("dana's asked: %+v", mine)
	}

	softer := "Dear customer, we are sorry."
	if _, err := qs.Answer(ctx(), signedIn(nino), q.ID, question.AnswerInput{Answer: "Send it", Draft: &softer}); err != nil {
		t.Fatal(err)
	}
	answering(t)

	runs, err := svc.Runs(ctx(), dana, a.ID, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs = %d, %v", len(runs), err)
	}
	next := runs[0]
	for _, want := range []string{"step 1: answered Send it by nino@codna.test", "draft " + softer, `data {"ticket":4471}`, `then {"ticket":4471}`} {
		if !strings.Contains(next.Logs, want) {
			t.Fatalf("the next step was told %q, missing %q", next.Logs, want)
		}
	}
	var given []map[string]any
	if err := json.Unmarshal(next.Inputs, &given); err != nil || given[0]["input"] != "event.answer" || given[0]["kind"] != "question" {
		t.Fatalf("the next step's record keeps %s", next.Inputs)
	}
	row, err := st.GetQuestionRow(ctx(), q.ID)
	if err != nil || row.NextRunID == nil || *row.NextRunID != next.ID {
		t.Fatalf("the question's record: %+v, %v", row, err)
	}

	// Handled once: carrying the outbox again runs nothing more.
	answering(t)
	if runs, _ := svc.Runs(ctx(), dana, a.ID, 10); len(runs) != 2 {
		t.Errorf("the answer ran its step twice: %d runs", len(runs))
	}
}

// A switched-off automation's step is dropped, and the question's record
// says why; deleting an automation withdraws what it still waits for.
func TestAQuestionsStepIsDroppedWhenItsAutomationIsOffAndWithdrawnWhenDeleted(t *testing.T) {
	reset(t)
	dana, nino := newActor(t, "dana"), newActor(t, "nino")
	doc := newDoc(t, dana, "Complaint")
	a := register(t, dana, automation.Input{Name: "refunds", Script: asksNino})
	fire(t, a, &doc, dana)
	qs := question.New(st)
	waiting, _ := qs.List(ctx(), nino, "for_me", question.Waiting, 10)
	if len(waiting) != 1 {
		t.Fatalf("waiting: %+v", waiting)
	}
	if _, err := svc.SetEnabled(ctx(), dana, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := qs.Answer(ctx(), signedIn(nino), waiting[0].ID, question.AnswerInput{Answer: "Don't send", Comment: "Wrong customer"}); err != nil {
		t.Fatal(err)
	}
	answering(t)
	if runs, _ := svc.Runs(ctx(), dana, a.ID, 10); len(runs) != 1 {
		t.Fatalf("switched off, its step ran: %d runs", len(runs))
	}
	if row, _ := st.GetQuestionRow(ctx(), waiting[0].ID); row.ThenNote == nil || !strings.Contains(*row.ThenNote, "switched off") {
		t.Errorf("the question's record: %+v", row)
	}

	if _, err := svc.SetEnabled(ctx(), dana, a.ID, true); err != nil {
		t.Fatal(err)
	}
	fire(t, a, &doc, dana)
	again, _ := qs.List(ctx(), nino, "for_me", question.Waiting, 10)
	if len(again) != 1 {
		t.Fatalf("waiting again: %+v", again)
	}
	if err := svc.Delete(ctx(), dana, a.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := qs.Get(ctx(), nino, again[0].ID); got.Status != question.Withdrawn {
		t.Errorf("after the automation was deleted: %s", got.Status)
	}
}

// A question that cannot be put is refused before anything is applied, with
// the reason, and the run's other actions go ahead; a run puts at most ten.
func TestAScriptsQuestionIsRefusedWithItsReasonAndTheRestApplies(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newActor(t, "nino")
	doc := newDoc(t, dana, "Complaint")
	a := register(t, dana, automation.Input{Script: `export default function ({ actions }) {
		actions.putQuestion({ to: ['nobody@nowhere.test'], text: 'x', answers: [{ label: 'Yes' }] })
		actions.putQuestion({ to: ['nino@codna.test'], text: 'x' })
		actions.putQuestion()
		for (var i = 0; i < 11; i++) {
			actions.putQuestion({ to: ['nino@codna.test'], text: 'Number ' + i, answers: [{ label: 'Yes' }] })
		}
		actions.addTag('asked')
	}`})
	run := fire(t, a, &doc, dana)
	if len(run.Actions) != 15 {
		t.Fatalf("actions: %d", len(run.Actions))
	}
	for i, want := range []string{"is not someone here who could answer", "give the answers", "a question needs"} {
		if run.Actions[i].Applied || !strings.Contains(run.Actions[i].Reason, want) {
			t.Errorf("action %d: %+v, want refused with %q", i, run.Actions[i], want)
		}
	}
	applied := 0
	for _, act := range run.Actions[3:13] {
		if act.Applied {
			applied++
		}
	}
	if applied != 10 || run.Actions[13].Applied || !strings.Contains(run.Actions[13].Reason, "at most 10 questions") {
		t.Errorf("%d applied; the eleventh: %+v", applied, run.Actions[13])
	}
	if !run.Actions[14].Applied {
		t.Errorf("the tag was not added: %+v", run.Actions[14])
	}
}
