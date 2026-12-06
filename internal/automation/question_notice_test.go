package automation_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/question"
)

/* ------------------------- a question's notice is an automation's (0045) -- */

const tellsOfQuestions = `export default function ({ event, actions }) {
  const q = event.question
  actions.log(event.type + ' ' + q.text + ' | ' + q.who + ' | ' + q.answers.join('/') + ' | ' +
    q.waiting_on.map(p => p.email).join(',') + ' | ' + q.url + ' | due ' + (q.due ? 'set' : 'none') +
    ' | data ' + JSON.stringify(q.data))
}`

// A question put starts the automations on question.put whose owner may see
// it -- the asker's, and the people it waits on -- given the question, whom
// it waits on and where it is answered. Anyone else's hears nothing of it.
func TestAQuestionPutStartsTheAutomationsOfThoseWhoMaySeeIt(t *testing.T) {
	reset(t)
	dana, nino, eve := newActor(t, "dana"), newActor(t, "nino"), newActor(t, "eve")
	onPut := automation.Input{Triggers: []string{question.EventPut}, Script: tellsOfQuestions}
	asker, waitedOn, stranger := register(t, dana, onPut), register(t, nino, onPut), register(t, eve, onPut)

	due := time.Now().UTC().Add(72 * time.Hour)
	q, err := question.New(st).Put(ctx(), dana, question.Input{
		To: []string{"nino@codna.test"}, Text: "Send the blast?", Due: &due,
		Answers: []question.Option{{Label: "Send"}, {Label: "Hold"}}, Data: []byte(`{"blast":7}`),
	}, nil)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	answering(t)

	want := "question.put Send the blast? | dana | Send/Hold | nino@codna.test | /questions/" + q.ID.String() + " | due set"
	for name, runs := range map[string][]automation.Run{"the asker's": runsFor(t, dana, asker), "nino's": runsFor(t, nino, waitedOn)} {
		if len(runs) != 1 || runs[0].Status != automation.StatusOK || !strings.Contains(runs[0].Logs, want) {
			t.Fatalf("%s automation: %+v", name, runs)
		}
	}
	if runs := runsFor(t, dana, asker); !strings.Contains(runs[0].Logs, `data {"blast":7}`) {
		t.Errorf("the asker's side is not handed its own data: %q", runs[0].Logs)
	}
	if runs := runsFor(t, nino, waitedOn); !strings.Contains(runs[0].Logs, "data undefined") {
		t.Errorf("the asker's data reached someone it waits on: %q", runs[0].Logs)
	}
	if runs := runsFor(t, eve, stranger); len(runs) != 0 {
		t.Fatalf("an automation whose owner may not see the question heard of it: %+v", runs)
	}
}

// A question coming due starts the automations on question.reminder once,
// with the reminder its people get in the inbox; one already answered starts
// nothing.
func TestAQuestionComingDueStartsTheAutomationsOnItsReminder(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newActor(t, "nino")
	a := register(t, dana, automation.Input{Triggers: []string{question.EventReminder}, Script: tellsOfQuestions})

	// Put three days ago, due in two hours: its reminder was due yesterday.
	qs := question.New(st).WithClock(func() time.Time { return time.Now().UTC().Add(-72 * time.Hour) })
	due := time.Now().UTC().Add(2 * time.Hour)
	if _, err := qs.Put(ctx(), dana, question.Input{
		To: []string{"nino@codna.test"}, Text: "Still correct?", Due: &due,
		Answers: []question.Option{{Label: "Yes"}, {Label: "Needs change"}},
	}, nil); err != nil {
		t.Fatalf("put: %v", err)
	}
	answering(t) // question.put, which nothing here listens to
	for range 2 {
		if _, reminded, err := question.New(st).Sweep(ctx()); err != nil {
			t.Fatalf("sweep: %v", err)
		} else if reminded > 1 {
			t.Fatalf("reminded %d times", reminded)
		}
	}
	answering(t)
	runs := runsFor(t, dana, a)
	if len(runs) != 1 || !strings.HasPrefix(runs[0].Logs, "question.reminder Still correct? | dana | Yes/Needs change | nino@codna.test") {
		t.Fatalf("runs on the reminder: %+v", runs)
	}
}

// An automation on question.put that asks again stops where any cascade
// does: a script's question is as deep as the run that put it.
func TestAnAutomationThatAsksOnEveryQuestionStops(t *testing.T) {
	reset(t)
	dana, _ := newActor(t, "dana"), newActor(t, "nino")
	register(t, dana, automation.Input{Triggers: []string{question.EventPut}, Script: `export default function ({ actions }) {
  actions.putQuestion({ to: ['nino@codna.test'], text: 'Again?', answers: [{ label: 'Yes' }, { label: 'No' }] })
}`})
	if _, err := question.New(st).Put(ctx(), dana, question.Input{
		To: []string{"nino@codna.test"}, Text: "First?", Answers: []question.Option{{Label: "Yes"}, {Label: "No"}},
	}, nil); err != nil {
		t.Fatalf("put: %v", err)
	}
	for range 3 {
		answering(t)
	}
	asked, err := question.New(st).List(ctx(), dana, "asked", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) < 2 || len(asked) > 4 {
		t.Fatalf("%d questions: the cascade did not run, or did not stop", len(asked))
	}
}

// Try it runs one on a question by id, as its owner may see it.
func TestTryItRunsOnAQuestion(t *testing.T) {
	reset(t)
	dana, eve := newActor(t, "dana"), newActor(t, "eve")
	newActor(t, "nino")
	q, err := question.New(st).Put(ctx(), dana, question.Input{
		To: []string{"nino@codna.test"}, Text: "Expected?", Answers: []question.Option{{Label: "Yes"}, {Label: "No"}},
	}, nil)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	mine := register(t, dana, automation.Input{Triggers: []string{question.EventPut}, Script: tellsOfQuestions})
	res, err := runner.RunNow(ctx(), mine, automation.ManualRun{Question: q.ID.String(), DryRun: true})
	if err != nil || len(res.Outcomes) != 1 || !strings.HasPrefix(res.Outcomes[0].Logs, "question.put Expected?") {
		t.Fatalf("try it: %+v, %v", res, err)
	}
	if _, err := runner.RunNow(ctx(), mine, automation.ManualRun{DryRun: true}); err == nil {
		t.Error("tried without a question")
	}
	theirs := register(t, eve, automation.Input{Triggers: []string{question.EventPut}, Script: tellsOfQuestions})
	if _, err := runner.RunNow(ctx(), theirs, automation.ManualRun{Question: q.ID.String(), DryRun: true}); err == nil {
		t.Error("tried on a question its owner may not see")
	}
}
