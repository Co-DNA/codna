package automation_test

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/domain"
)

/* -------------------------------------- what it keeps between runs (0029) -- */

func tick(t *testing.T, a automation.Automation) automation.Run {
	t.Helper()
	current, err := svc.Get(ctx(), mustOwner(t, a), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	run, err := runner.Run(ctx(), current, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func mustOwner(t *testing.T, a automation.Automation) domain.Actor {
	t.Helper()
	o, err := authSvc.ActorByID(ctx(), a.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func stateOf(t *testing.T, a automation.Automation) map[string]any {
	t.Helper()
	current, err := svc.Get(ctx(), mustOwner(t, a), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(current.State, &out); err != nil {
		t.Fatalf("state %s: %v", current.State, err)
	}
	return out
}

// A run remembers, and the next run is given what it kept, in its inputs
// export too; null forgets a key, and a run's record keeps the state it was
// given.
func TestARunIsGivenWhatTheRunsBeforeItKept(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export function inputs({ state }) {
  if (state.cursor !== undefined && typeof state.cursor !== 'number') throw new Error('cursor is ' + state.cursor)
  return {}
}
export default function ({ state, actions }) {
  actions.log('cursor ' + state.cursor)
  actions.remember('cursor', (state.cursor || 0) + 10)
  actions.remember('seen', ['a', 'b'])
  actions.remember('gone', state.cursor ? null : 'here')
}`})
	first := tick(t, a)
	if first.Status != automation.StatusOK || !strings.Contains(first.Logs, "cursor undefined") {
		t.Fatalf("first run: %s %q %q", first.Status, first.Error, first.Logs)
	}
	if st := stateOf(t, a); st["cursor"] != 10.0 || st["gone"] != "here" {
		t.Fatalf("after one run: %v", st)
	}
	second := tick(t, a)
	if !strings.Contains(second.Logs, "cursor 10") {
		t.Fatalf("second run was told %q", second.Logs)
	}
	st := stateOf(t, a)
	if _, there := st["gone"]; there || st["cursor"] != 20.0 {
		t.Fatalf("after two runs: %v", st)
	}
	runs := runsFor(t, dana, a)
	var given map[string]any
	if err := json.Unmarshal(runs[0].State, &given); err != nil || given["cursor"] != 10.0 {
		t.Fatalf("the second run's record keeps %s", runs[0].State)
	}
}

// Runs that add at the same time both count.
func TestRunsThatCountAtOnceBothCount(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export default function ({ actions }) { actions.add('runs', 1); actions.add('half', 0.5) }`})
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := runner.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if st := stateOf(t, a); st["runs"] != 10.0 || st["half"] != 5.0 {
		t.Fatalf("ten runs at once counted %v", st)
	}
}

// A run that fails changes nothing it kept; a dry run changes nothing either;
// a change past the limit is refused and the others go ahead.
func TestWhatItKeepsChangesOnlyWithARunThatWorked(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	failing := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export default function ({ actions }) { actions.remember('x', 1); throw new Error('no') }`})
	tick(t, failing)
	if st := stateOf(t, failing); len(st) != 0 {
		t.Fatalf("a failed run kept %v", st)
	}

	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export default function ({ actions }) {
  actions.remember('big', 'x'.repeat(70 * 1024))
  actions.add('count', 'two')
  actions.remember('small', 1)
}`})
	res, err := runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if acts := res.Outcomes[0].Actions; len(acts) != 3 || acts[2].WouldApply != true || !strings.Contains(acts[0].Reason, "at most 64 KB") {
		t.Fatalf("dry run: %+v", acts)
	}
	if st := stateOf(t, a); len(st) != 0 {
		t.Fatalf("a dry run kept %v", st)
	}
	run := tick(t, a)
	if run.Actions[0].Applied || !strings.Contains(run.Actions[1].Reason, "adds a number") || !run.Actions[2].Applied {
		t.Fatalf("run: %+v", run.Actions)
	}
	if st := stateOf(t, a); len(st) != 1 || st["small"] != 1.0 {
		t.Fatalf("kept %v, want only small", st)
	}
	var recorded map[string]int
	_ = json.Unmarshal(run.Actions[0].Payload, &recorded)
	if recorded["bytes"] == 0 {
		t.Fatalf("the record kept the whole large value: %.80s", run.Actions[0].Payload)
	}
}

// Its owner forgets a key, or everything; nobody else can.
func TestItsOwnerForgetsWhatItKeeps(t *testing.T) {
	reset(t)
	dana, erin := newActor(t, "dana"), newActor(t, "erin")
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export default function ({ actions }) { actions.remember('a', 1); actions.remember('b', 2) }`})
	tick(t, a)
	if _, err := svc.ClearState(ctx(), erin, a.ID, ""); err == nil {
		t.Fatal("someone else cleared it")
	}
	got, err := svc.ClearState(ctx(), dana, a.ID, "a")
	if err != nil || string(got.State) != `{"b": 2}` {
		t.Fatalf("forget a: %s, %v", got.State, err)
	}
	if got, err = svc.ClearState(ctx(), dana, a.ID, ""); err != nil || string(got.State) != `{}` {
		t.Fatalf("forget all: %s, %v", got.State, err)
	}
}
