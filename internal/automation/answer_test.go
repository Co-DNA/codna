package automation_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/outbox"
)

/* ------------------------------------ a call's answer runs the next step (0030) -- */

// carry drains the outbox through the deliverer and the automations, so a
// call's answer runs its next step, whose calls are made in turn.
func (s callSetup) carry(t *testing.T, rounds int) {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := outbox.New(st, []outbox.Consumer{
		connection.NewDeliverer(st, s.conns),
		automation.NewConsumer(st, docs, s.runner, authSvc, quiet),
	}, outbox.WithLogger(quiet), outbox.WithRetryDelay(time.Millisecond, time.Millisecond))
	for range rounds {
		if _, err := w.DrainOnce(ctx()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const twoSteps = `export default function ({ event, actions }) {
  if (event.type === 'call.answered') {
    actions.log('step ' + event.step + ': ' + event.answer.status + ' ' + (event.answer.error || '') + ' then ' + JSON.stringify(event.then))
    if (event.answer.status === 200 && event.then.step === 'add') {
      actions.call('crm', { method: 'POST', path: '/lists/' + event.then.list + '/members', body: { id: event.answer.data.n } })
    }
    return
  }
  actions.call('crm', { method: 'POST', path: '/contacts', body: { email: 'nino@acme.ge' } }, { then: { step: 'add', list: 7 } })
}`

// A call's answer runs the same automation's next step, given the answer and
// what the call asked to be handed back; its second call uses the first's id.
// The call's record links to that run, and the run keeps the answer.
func TestACallsAnswerRunsTheNextStep(t *testing.T) {
	reset(t)
	s := calling(t, "POST")
	first := s.run(t, twoSteps)
	if first.Failed() {
		t.Fatalf("first step: %+v", first)
	}
	s.carry(t, 4)
	want := []string{"POST /api/contacts?tenant=acme", "POST /api/lists/7/members?tenant=acme"}
	if strings.Join(s.api.got, "|") != strings.Join(want, "|") {
		t.Fatalf("called %v, want %v", s.api.got, want)
	}
	if s.api.bodies[1] != `{"id": 1}` && s.api.bodies[1] != `{"id":1}` {
		t.Fatalf("the second call sent %q, want the first call's answer's n", s.api.bodies[1])
	}
	runs, err := svc.Runs(ctx(), s.owner, first.AutomationID, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs = %d, %v", len(runs), err)
	}
	next := runs[0]
	if !strings.Contains(next.Logs, `step 1: 200  then {`) || !strings.Contains(next.Logs, `"list":7`) || !strings.Contains(next.Logs, `"step":"add"`) {
		t.Fatalf("the next step was told %q", next.Logs)
	}
	var given []map[string]any
	if err := json.Unmarshal(next.Inputs, &given); err != nil || given[0]["input"] != "event.answer" || given[0]["run_id"] != first.ID.String() {
		t.Fatalf("the next step's record keeps %s", next.Inputs)
	}
	firstCall := runs[1].Actions[0].Delivery
	if firstCall == nil || firstCall.NextRun == nil || *firstCall.NextRun != next.ID {
		t.Fatalf("the first call's record: %+v", firstCall)
	}
}

// A call that fails hands back its error; a switched-off automation's next
// step is dropped, and the call's record says why.
func TestAFailedCallsAnswerIsHandedBackTooUnlessTheAutomationIsOff(t *testing.T) {
	reset(t)
	s := calling(t, "POST")
	s.api.answer = func(string, string, int) int { return http.StatusUnprocessableEntity }
	first := s.run(t, twoSteps)
	s.carry(t, 3)
	runs, _ := svc.Runs(ctx(), s.owner, first.AutomationID, 10)
	if len(runs) != 2 || !strings.Contains(runs[0].Logs, "step 1: 422 it refused the call: 422") {
		t.Fatalf("after a 422: %d runs, %q", len(runs), runs[0].Logs)
	}

	s.api.answer = nil
	second := s.run(t, twoSteps)
	if _, err := svc.SetEnabled(ctx(), s.owner, second.AutomationID, false); err != nil {
		t.Fatal(err)
	}
	s.carry(t, 3)
	runs, _ = svc.Runs(ctx(), s.owner, second.AutomationID, 10)
	if len(runs) != 1 {
		t.Fatalf("switched off, its next step ran: %d runs", len(runs))
	}
	if d := runs[0].Actions[0].Delivery; d == nil || !strings.Contains(d.NextNote, "switched off") {
		t.Fatalf("the call's record: %+v", d)
	}
}

// A chain that keeps asking stops at its tenth step: that step's call can't
// ask for its answer.
func TestAChainOfAnswersStopsAtTenSteps(t *testing.T) {
	reset(t)
	s := calling(t, "POST")
	first := s.run(t, `export default function ({ event, actions }) {
  actions.call('crm', { method: 'POST', path: '/again', body: {} }, { then: { n: (event.step || 0) + 1 } })
}`)
	s.carry(t, 30)
	runs, _ := svc.Runs(ctx(), s.owner, first.AutomationID, 50)
	if len(runs) != 11 {
		t.Fatalf("%d runs, want the first and ten steps", len(runs))
	}
	last := runs[0]
	if last.Actions[0].Applied || !strings.Contains(last.Actions[0].Reason, "step 10 of its chain") {
		t.Fatalf("the tenth step's call: %+v", last.Actions[0])
	}
	if len(s.api.got) != 10 {
		t.Fatalf("called %d times, want 10", len(s.api.got))
	}
}

// A step is tried by hand on an answer given, and calls nothing.
func TestAStepIsTriedOnAnAnswer(t *testing.T) {
	reset(t)
	s := calling(t, "POST")
	a := register(t, s.owner, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: twoSteps})
	res, err := s.runner.RunNow(ctx(), a, automation.ManualRun{
		DryRun: true, Answer: json.RawMessage(`{"status": 200, "data": {"n": 812}}`), Then: json.RawMessage(`{"step": "add", "list": 3}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	o := res.Outcomes[0]
	if res.Event != connection.EventAnswered || len(o.Actions) != 1 || !o.Actions[0].WouldApply {
		t.Fatalf("tried as %s: %+v %q", res.Event, o.Actions, o.Error)
	}
	var shown connection.Call
	_ = json.Unmarshal(o.Actions[0].Payload, &shown)
	if shown.Path != "/lists/3/members" || !strings.Contains(string(shown.Body), "812") {
		t.Fatalf("it would call %+v", shown)
	}
	s.carry(t, 2)
	if len(s.api.got) != 0 {
		t.Fatalf("trying it called %v", s.api.got)
	}
}
