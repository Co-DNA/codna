package automation_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
)

/* ------------------------------------------------ a step can run later (0031) -- */

func laterScheduler() *automation.Scheduler {
	return automation.NewScheduler(st, runner, automation.WithSchedulerLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
}

// due makes every waiting step of an automation due now, as time passing would.
func due(t *testing.T, a automation.Automation) {
	t.Helper()
	if _, err := st.Pool().Exec(ctx(), `UPDATE automation_laters SET due_at = now() - interval '1 second' WHERE automation_id = $1 AND status = 'waiting'`, a.ID); err != nil {
		t.Fatal(err)
	}
}

const checkIn = `export default function ({ event, actions }) {
  if (event.type === 'later') {
    actions.log('step ' + event.step + ' due ' + event.due + ' then ' + JSON.stringify(event.then))
    return
  }
  actions.later('3d', { step: 'check-in', email: 'nino@acme.ge' })
}`

// A run asks to run again in three days; when that comes, the same automation
// runs, told it is a later step and handed back what it asked for.
func TestAStepRunsLater(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: checkIn})
	first := tick(t, a)
	if first.Failed() || !first.Actions[0].Applied {
		t.Fatalf("asking for later: %+v", first.Actions)
	}
	laters, err := svc.Laters(ctx(), dana, a.ID, 10)
	if err != nil || len(laters) != 1 || laters[0].Status != "waiting" || laters[0].AskedBy != first.ID {
		t.Fatalf("waiting: %+v, %v", laters, err)
	}
	if in := time.Until(laters[0].Due); in < 71*time.Hour || in > 73*time.Hour {
		t.Fatalf("due in %s, want three days", in)
	}
	if got, _ := svc.Get(ctx(), dana, a.ID); got.Waiting != 1 {
		t.Fatalf("the automation says %d waiting", got.Waiting)
	}

	if n, err := laterScheduler().RunLater(ctx()); err != nil || n != 0 {
		t.Fatalf("not yet due, the scheduler ran %d: %v", n, err)
	}
	due(t, a)
	if n, err := laterScheduler().RunLater(ctx()); err != nil || n != 1 {
		t.Fatalf("due, the scheduler ran %d: %v", n, err)
	}
	runs := runsFor(t, dana, a)
	if len(runs) != 2 || !strings.Contains(runs[0].Logs, `step 1 due `) || !strings.Contains(runs[0].Logs, `"step":"check-in"`) {
		t.Fatalf("the later step: %d runs, %q", len(runs), runs[0].Logs)
	}
	var given []map[string]any
	if err := json.Unmarshal(runs[0].Inputs, &given); err != nil || given[0]["input"] != "event.later" || given[0]["run_id"] != first.ID.String() {
		t.Fatalf("its record keeps %s", runs[0].Inputs)
	}
	laters, _ = svc.Laters(ctx(), dana, a.ID, 10)
	if laters[0].Status != "ran" || laters[0].Run == nil || *laters[0].Run != runs[0].ID {
		t.Fatalf("after it ran: %+v", laters[0])
	}
}

// Asking again with a key replaces the step waiting under it; without one,
// every later waits.
func TestAKeyReplacesTheStepWaitingUnderIt(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `export default function ({ actions }) {
  actions.later('2h', { why: 'remind' }, { key: 'reminder' })
  actions.later('1h', null)
}`})
	tick(t, a)
	tick(t, a)
	laters, _ := svc.Laters(ctx(), dana, a.ID, 10)
	waiting, replaced := 0, 0
	for _, l := range laters {
		switch {
		case l.Status == "waiting":
			waiting++
		case l.Status == "replaced" && l.Key == "reminder":
			replaced++
		}
	}
	if waiting != 3 || replaced != 1 {
		t.Fatalf("%d waiting and %d replaced, want 3 (one keyed, two not) and 1: %+v", waiting, replaced, laters)
	}
}

// A step that comes due while its automation is off is dropped, saying so;
// its owner cancels what waits, and nobody else can.
func TestOffMeansAStepIsDroppedAndItsOwnerCancels(t *testing.T) {
	reset(t)
	dana, erin := newActor(t, "dana"), newActor(t, "erin")
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: checkIn})
	tick(t, a)
	tick(t, a)
	if _, err := svc.CancelLaters(ctx(), erin, a.ID, nil); err == nil {
		t.Fatal("someone else cancelled what waits")
	}
	laters, _ := svc.Laters(ctx(), dana, a.ID, 10)
	if n, err := svc.CancelLaters(ctx(), dana, a.ID, &laters[0].ID); err != nil || n != 1 {
		t.Fatalf("cancel one: %d, %v", n, err)
	}
	if _, err := svc.SetEnabled(ctx(), dana, a.ID, false); err != nil {
		t.Fatal(err)
	}
	due(t, a)
	if _, err := laterScheduler().RunLater(ctx()); err != nil {
		t.Fatal(err)
	}
	if runs := runsFor(t, dana, a); len(runs) != 2 {
		t.Fatalf("switched off, a step ran: %d runs", len(runs))
	}
	laters, _ = svc.Laters(ctx(), dana, a.ID, 10)
	dropped := 0
	for _, l := range laters {
		if l.Status == "dropped" && strings.Contains(l.Note, "switched off") {
			dropped++
		}
	}
	if dropped != 1 {
		t.Fatalf("want one dropped, saying why: %+v", laters)
	}
}

// What a later may be is checked when it is asked for; a dry run asks for
// nothing; a step is tried now, as if it had come due.
func TestALaterIsCheckedAndTriedByHand(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	cases := map[string]string{
		`actions.later('30s', null)`:                      "at least a minute",
		`actions.later('91d', null)`:                      "at most 90 days",
		`actions.later('soon', null)`:                     "takes when",
		`actions.later('1h', { big: 'x'.repeat(20000) })`: "at most 16 KB",
	}
	for call, why := range cases {
		a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *",
			Script: `export default function ({ actions }) { ` + call + ` }`})
		run := tick(t, a)
		if run.Actions[0].Applied || !strings.Contains(run.Actions[0].Reason, why) {
			t.Errorf("%s: %+v, want refused: %s", call, run.Actions[0], why)
		}
	}
	exact := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export default function ({ actions }) { actions.later('1m', null) }`})
	if run := tick(t, exact); !run.Actions[0].Applied {
		t.Fatalf("exactly a minute ahead was refused: %+v", run.Actions[0])
	}
	many := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export default function ({ actions }) { for (let i = 0; i < 21; i++) actions.later('1h', i) }`})
	if run := tick(t, many); run.Actions[20].Applied || !strings.Contains(run.Actions[20].Reason, "at most 20") {
		t.Fatalf("the 21st later: %+v", run.Actions[20])
	}

	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: checkIn})
	res, err := runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil || !res.Outcomes[0].Actions[0].WouldApply {
		t.Fatalf("dry run: %+v, %v", res, err)
	}
	if laters, _ := svc.Laters(ctx(), dana, a.ID, 10); len(laters) != 0 {
		t.Fatalf("a dry run asked for %d", len(laters))
	}
	res, err = runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true, Later: true, Then: json.RawMessage(`{"step":"check-in"}`)})
	if err != nil || res.Event != automation.EventLater || !strings.Contains(res.Outcomes[0].Logs, `then {"step":"check-in"}`) {
		t.Fatalf("tried as a later step: %+v, %v", res, err)
	}
}
