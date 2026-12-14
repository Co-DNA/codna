package automation_test

import (
	"context"
	"encoding/json"
	"github.com/Co-DNA/codna/internal/chat"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/linkgraph"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

func consumer() *automation.Consumer {
	return automation.NewConsumer(st, docs, runner, authSvc,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func eventFor(t *testing.T, kind string, doc document.Document, actor domain.Actor) outbox.Event {
	t.Helper()
	return outbox.Event{
		ID: domain.NewID(), Type: kind, SubjectType: "document",
		DocumentID: &doc.ID, ActorID: &actor.ID,
		Payload: json.RawMessage(`{}`), CreatedAt: time.Now().UTC(),
	}
}

func runsFor(t *testing.T, owner domain.Actor, a automation.Automation) []automation.Run {
	t.Helper()
	runs, err := svc.Runs(ctx(), owner, a.ID, 20)
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	return runs
}

/* ------------------------------------------------------------ the scoping -- */

// The SQL pre-filter is what keeps an automation scoped to one tag from
// starting a wasm runtime for every document in the company.
func TestScopeKeepsTheSandboxFromStarting(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	runbook := newDoc(t, dana, "Deploy Runbook", "runbook")
	other := newDoc(t, dana, "Lunch Menu", "social")

	a := register(t, dana, automation.Input{
		Scope:  automation.Scope{Tags: []string{"runbook"}},
		Script: `export default function ({ actions }) { actions.log('fired') }`,
	})

	c := consumer()
	if err := c.Handle(ctx(), eventFor(t, "document.updated", other, dana)); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if runs := runsFor(t, dana, a); len(runs) != 0 {
		t.Fatalf("the automation ran for an out-of-scope document: %+v", runs)
	}

	if err := c.Handle(ctx(), eventFor(t, "document.updated", runbook, dana)); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if runs := runsFor(t, dana, a); len(runs) != 1 {
		t.Fatalf("the automation did not run for a matching document: %+v", runs)
	}
}

func TestScopeFiltersBySpaceAndPath(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	inScope, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "engineering/onboarding",
		Title: "Laptop Setup", Content: "# Laptop Setup\n",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	outOfScope, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceOutput, Path: "reports", Title: "Q3", Content: "# Q3\n",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	a := register(t, dana, automation.Input{
		Scope:  automation.Scope{Space: "wiki", PathPrefix: "engineering"},
		Script: `export default function ({ actions }) { actions.log('fired') }`,
	})

	c := consumer()
	for _, doc := range []document.Document{outOfScope, inScope} {
		if err := c.Handle(ctx(), eventFor(t, "document.updated", doc, dana)); err != nil {
			t.Fatalf("handle: %v", err)
		}
	}

	runs := runsFor(t, dana, a)
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want only the in-scope one", len(runs))
	}
}

// A path scope is a folder and every folder beneath it. It was a string
// prefix, so an automation scoped to se also fired for se-old.
func TestScopePathIsAFolder(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	made := map[string]document.Document{}
	for _, path := range []string{"se", "se/proposals", "se-old", "sec"} {
		d, err := docs.Create(ctx(), dana, document.CreateInput{
			Space: domain.SpaceWiki, Path: path, Title: "Page in " + path, Content: "x",
		})
		if err != nil {
			t.Fatalf("create in %s: %v", path, err)
		}
		made[path] = d
	}

	a := register(t, dana, automation.Input{
		Scope:  automation.Scope{PathPrefix: "/se/"},
		Script: `export default function ({ doc, actions }) { actions.log(doc.path) }`,
	})
	if a.Scope.PathPrefix != "se" {
		t.Errorf("scope stored as %q, want the folder written plainly", a.Scope.PathPrefix)
	}

	fire := func() []string {
		t.Helper()
		if _, err := st.Pool().Exec(ctx(), `DELETE FROM automation_runs`); err != nil {
			t.Fatal(err)
		}
		c := consumer()
		for _, d := range made {
			if err := c.Handle(ctx(), eventFor(t, "document.updated", d, dana)); err != nil {
				t.Fatalf("handle: %v", err)
			}
		}
		var fired []string
		for _, r := range runsFor(t, dana, a) {
			fired = append(fired, r.Logs)
		}
		sort.Strings(fired)
		return fired
	}

	if got := strings.Join(fire(), ","); got != "se,se/proposals" {
		t.Errorf("fired for %s, want se and se/proposals", got)
	}

	// A scope stored before it was a folder, written with its slash.
	if _, err := st.Pool().Exec(ctx(),
		`UPDATE automations SET scope = '{"pathPrefix":"se/"}' WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fire(), ","); got != "se,se/proposals" {
		t.Errorf("an old scope with a trailing slash fired for %s", got)
	}
}

// The SQL pre-filter matches on facts the owner may not be entitled to. Handing
// a script a document its owner cannot open would leak through the one door
// that has no ACL on it.
func TestAScriptIsNotGivenADocumentItsOwnerCannotSee(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	mallory := newActor(t, "mallory")

	danas := newDoc(t, dana, "Salary Bands", "runbook")

	a := register(t, mallory, automation.Input{
		Scope: automation.Scope{Tags: []string{"runbook"}},
		Script: `export default function ({ doc, actions }) {
			actions.log('saw ' + (doc ? doc.title : 'nothing'))
		}`,
	})

	if err := consumer().Handle(ctx(), eventFor(t, "document.updated", danas, dana)); err != nil {
		t.Fatalf("handle: %v", err)
	}

	for _, run := range runsFor(t, mallory, a) {
		if strings.Contains(run.Logs, "Salary Bands") {
			t.Fatalf("a script saw a document its owner cannot read: %q", run.Logs)
		}
	}
}

func TestOnlySubscribedEventsFire(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	a := register(t, dana, automation.Input{
		Triggers: []string{"document.deleted"},
		Script:   `export default function ({ actions }) { actions.log('fired') }`,
	})

	c := consumer()
	if !c.Handles("document.deleted") {
		t.Error("the consumer does not handle a trigger it accepted at registration")
	}
	if err := c.Handle(ctx(), eventFor(t, "document.updated", doc, dana)); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if runs := runsFor(t, dana, a); len(runs) != 0 {
		t.Errorf("an automation fired on an event it did not subscribe to: %+v", runs)
	}
}

// A disabled automation must not run, which is the whole point of the switch.
func TestADisabledAutomationDoesNotFire(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) { actions.log('fired') }`,
	})
	if _, err := svc.SetEnabled(ctx(), dana, a.ID, false); err != nil {
		t.Fatalf("disable: %v", err)
	}

	if err := consumer().Handle(ctx(), eventFor(t, "document.updated", doc, dana)); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if runs := runsFor(t, dana, a); len(runs) != 0 {
		t.Errorf("a disabled automation ran: %+v", runs)
	}
}

// An automation acts as its owner. A deactivated owner's automations neither
// run nor fail on every event: they wait, the schedule stays due, and both
// resume when the owner is reactivated.
func TestADeactivatedOwnersAutomationsWaitForThem(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	onEvent := register(t, dana, automation.Input{
		Name:   "on event",
		Script: `export default function ({ actions }) { actions.log('fired') }`,
	})
	onSchedule := register(t, dana, automation.Input{
		Name: "on schedule", Kind: automation.KindSchedule, Schedule: "0 9 * * 1", Timezone: "UTC",
		Script: `export default function ({ actions }) { actions.log('ticked') }`,
	})
	due := time.Now().UTC().Add(-time.Minute)
	if err := st.SetAutomationNextRun(ctx(), sqlcgen.SetAutomationNextRunParams{
		ID: onSchedule.ID, NextRunAt: &due,
	}); err != nil {
		t.Fatalf("make due: %v", err)
	}
	scheduler := automation.NewScheduler(st, runner,
		automation.WithSchedulerLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	setActive := func(active bool) {
		t.Helper()
		if _, err := st.SetUserActive(ctx(), sqlcgen.SetUserActiveParams{ID: dana.ID, IsActive: active}); err != nil {
			t.Fatal(err)
		}
	}

	setActive(false)
	if err := consumer().Handle(ctx(), eventFor(t, "document.updated", doc, dana)); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if runs := runsFor(t, dana, onEvent); len(runs) != 0 {
		t.Errorf("an inactive owner's automation ran on an event: %+v", runs)
	}
	if fired, err := scheduler.RunDue(ctx()); err != nil || fired != 0 {
		t.Errorf("the scheduler fired %d of an inactive owner's automations (err %v)", fired, err)
	}
	if n, err := st.DueAutomationCount(ctx()); err != nil || n != 0 {
		t.Errorf("due count = %d (err %v); an inactive owner's schedule is not due work", n, err)
	}

	setActive(true)
	if err := consumer().Handle(ctx(), eventFor(t, "document.updated", doc, dana)); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if runs := runsFor(t, dana, onEvent); len(runs) != 1 {
		t.Errorf("after reactivation the event automation ran %d times, want 1", len(runs))
	}
	if fired, err := scheduler.RunDue(ctx()); err != nil || fired != 1 {
		t.Errorf("after reactivation the scheduler fired %d (err %v), want the one still due", fired, err)
	}
}

// One broken script must not stall the outbox behind it, or a single bad
// automation stops indexing, link resolution and notifications for everyone.
func TestOneFailingAutomationDoesNotBlockTheOthers(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	broken := register(t, dana, automation.Input{
		Name:   "broken",
		Script: `export default function () { throw new Error('boom') }`,
	})
	working := register(t, dana, automation.Input{
		Name:   "working",
		Script: `export default function ({ actions }) { actions.log('fine') }`,
	})

	if err := consumer().Handle(ctx(), eventFor(t, "document.updated", doc, dana)); err != nil {
		t.Fatalf("the consumer returned an error for a script failure: %v", err)
	}

	if runs := runsFor(t, dana, broken); len(runs) != 1 || runs[0].Status != automation.StatusFailed {
		t.Errorf("broken automation runs = %+v", runs)
	}
	if runs := runsFor(t, dana, working); len(runs) != 1 || runs[0].Status != automation.StatusOK {
		t.Errorf("the working automation did not run: %+v", runs)
	}
}

/* ----------------------------------------------------------- the schedule -- */

func TestTheSchedulerFiresWhatIsDueAndAdvancesIt(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newDoc(t, dana, "Stale Runbook", "runbook")

	a := register(t, dana, automation.Input{
		Kind: automation.KindSchedule, Schedule: "0 9 * * 1", Timezone: "UTC",
		Script: `export default function ({ codna, actions }) {
			const found = codna.find({ space: 'wiki', tags: ['runbook'] })
			actions.log('found ' + found.length)
		}`,
	})

	// Make it due. Registration schedules it for next Monday, which no test
	// should wait for.
	due := time.Now().UTC().Add(-time.Minute)
	if err := st.SetAutomationNextRun(ctx(), sqlcgen.SetAutomationNextRunParams{
		ID: a.ID, NextRunAt: &due,
	}); err != nil {
		t.Fatalf("make due: %v", err)
	}

	scheduler := automation.NewScheduler(st, runner,
		automation.WithSchedulerLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	fired, err := scheduler.RunDue(ctx())
	if err != nil {
		t.Fatalf("run due: %v", err)
	}
	if fired != 1 {
		t.Fatalf("fired %d, want 1", fired)
	}

	runs := runsFor(t, dana, a)
	if len(runs) != 1 || runs[0].Status != automation.StatusOK {
		t.Fatalf("runs = %+v", runs)
	}
	if !strings.Contains(runs[0].Logs, "found 1") {
		t.Errorf("logs = %q", runs[0].Logs)
	}

	// Advanced, so a second tick does not fire it again.
	after, err := svc.Get(ctx(), dana, a.ID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if after.NextRunAt == nil || !after.NextRunAt.After(time.Now()) {
		t.Fatalf("next run = %v, want a future time", after.NextRunAt)
	}

	if fired, err := scheduler.RunDue(ctx()); err != nil || fired != 0 {
		t.Errorf("a second tick fired %d automations (err %v)", fired, err)
	}
}

// Several replicas run the same scheduler. A claimed tick must belong to
// exactly one of them.
//
// The replicas arrive continuously rather than all at once, and that is the
// part that matters: releasing eight goroutines together has them all attempt
// the claim before the first one commits, so every loser simply finds nothing
// and the window is never probed. Staggered, looping arrivals land inside it.
// This test passed against code that double-fired until it was written this
// way -- and reproduces most readily under -race, which widens the window.
func TestConcurrentSchedulersDoNotDoubleFire(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	a := register(t, dana, automation.Input{
		Kind: automation.KindSchedule, Schedule: "*/5 * * * *", Timezone: "UTC",
		Script: `export default function ({ actions }) { actions.log('tick') }`,
	})
	due := time.Now().UTC().Add(-time.Minute)
	if err := st.SetAutomationNextRun(ctx(), sqlcgen.SetAutomationNextRunParams{
		ID: a.ID, NextRunAt: &due,
	}); err != nil {
		t.Fatalf("make due: %v", err)
	}

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	deadline := time.Now().Add(400 * time.Millisecond)

	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			time.Sleep(time.Duration(i) * 2 * time.Millisecond)
			s := automation.NewScheduler(st, runner, automation.WithSchedulerLogger(quiet))
			for time.Now().Before(deadline) {
				n, _ := s.RunDue(context.Background())
				mu.Lock()
				total += n
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	if total != 1 {
		t.Errorf("one due tick fired %d times", total)
	}
	if runs := runsFor(t, dana, a); len(runs) != 1 {
		t.Errorf("%d runs recorded for a single due tick", len(runs))
	}
}

// An automation that edits the document that triggered it re-triggers itself.
// The first script I wrote while testing did exactly this and only stopped
// because adding a tag that is already present does nothing. One that appends
// to content would run until someone noticed.
func TestASelfTriggeringAutomationStopsAtTheDepthLimit(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	// Appends on every run, so nothing about the change is idempotent: only
	// the depth bound can stop it.
	a := register(t, dana, automation.Input{
		Script: `export default function ({ doc, actions }) {
			actions.addTag('pass-' + (doc.tags.length + 1))
		}`,
	})

	c := consumer()
	if err := c.Handle(ctx(), eventFor(t, "document.updated", doc, dana)); err != nil {
		t.Fatalf("handle: %v", err)
	}

	// Drain the cascade the way the worker would, following each write's event
	// back into the consumer.
	for range 20 {
		events, err := st.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
			WorkerID: strPtr("cascade-test"), MaxAttempts: 5, BatchSize: 50,
			Lease: pgtype.Interval{Microseconds: int64(30 * time.Second / time.Microsecond), Valid: true},
		})
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if len(events) == 0 {
			break
		}
		for _, row := range events {
			ev := outbox.Event{
				ID: row.ID, Type: row.EventType, SubjectType: row.SubjectType,
				DocumentID: row.DocumentID, ActorID: row.ActorID,
				Payload: row.Payload, CreatedAt: row.CreatedAt,
			}
			if !c.Handles(ev.Type) {
				continue
			}
			if err := c.Handle(ctx(), ev); err != nil {
				t.Fatalf("handle: %v", err)
			}
		}
	}

	runs := runsFor(t, dana, a)
	if len(runs) == 0 {
		t.Fatal("the automation never ran")
	}
	if len(runs) > outbox.MaxChainDepth+1 {
		t.Errorf("the automation ran %d times; the depth limit is %d",
			len(runs), outbox.MaxChainDepth)
	}
}

func strPtr(s string) *string { return &s }

// Every trigger registration accepts must be one CoDNA actually emits. These
// two were accepted for a while and emitted by nothing, so an automation on
// them registered cleanly and never ran.
func TestAnAutomationOnABrokenLinkFiresForTheLinkingDocument(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	target, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Deploy", Content: "# Deploy\n",
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	if _, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Runbook Index",
		Content: "# Runbook Index\n\nSee [deploy](deploy.md) and [its steps](deploy.md#steps).\n",
	}); err != nil {
		t.Fatalf("create source: %v", err)
	}

	a := register(t, dana, automation.Input{
		Triggers: []string{"link.became_broken"},
		Script: `export default function ({ doc, event, actions }) {
			actions.log(event.type + ' in ' + doc.title)
		}`,
	})

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := outbox.New(st,
		[]outbox.Consumer{linkgraph.New(st), consumer()},
		outbox.WithLogger(quiet))
	drainAll := func() {
		for range 20 {
			n, err := worker.DrainOnce(ctx())
			if err != nil {
				t.Fatalf("drain: %v", err)
			}
			if n == 0 {
				return
			}
		}
	}
	drainAll()

	if err := docs.Delete(ctx(), dana, target.ID.String()); err != nil {
		t.Fatalf("delete target: %v", err)
	}
	drainAll()

	runs := runsFor(t, dana, a)
	// Once, although the index links to the deleted page twice: it is one
	// page for its author to fix.
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want exactly 1", len(runs))
	}
	if !strings.Contains(runs[0].Logs, "link.became_broken in Runbook Index") {
		t.Errorf("the script was not handed the linking document: %q", runs[0].Logs)
	}
}

// And when the target is deleted before the outbox has read the link at all,
// so there is no edge yet for the delete to break: the link breaks as it is
// read, and the script still hears of it once.
func TestAnAutomationHearsOfALinkWhoseTargetWentBeforeItWasRead(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := outbox.New(st,
		[]outbox.Consumer{linkgraph.New(st), consumer()},
		outbox.WithLogger(quiet))
	drainAll := func() {
		for range 20 {
			n, err := worker.DrainOnce(ctx())
			if err != nil {
				t.Fatalf("drain: %v", err)
			}
			if n == 0 {
				return
			}
		}
	}

	target, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Deploy", Content: "# Deploy\n",
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	drainAll()

	a := register(t, dana, automation.Input{
		Triggers: []string{"link.became_broken"},
		Script: `export default function ({ doc, event, actions }) {
			actions.log(event.type + ' in ' + doc.title)
		}`,
	})
	if _, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Runbook Index",
		Content: "# Runbook Index\n\nSee [deploy](deploy.md) and [its steps](deploy.md#steps).\n",
	}); err != nil {
		t.Fatalf("create source: %v", err)
	}
	if err := docs.Delete(ctx(), dana, target.ID.String()); err != nil {
		t.Fatalf("delete target: %v", err)
	}
	drainAll()

	runs := runsFor(t, dana, a)
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want exactly 1", len(runs))
	}
	if !strings.Contains(runs[0].Logs, "link.became_broken in Runbook Index") {
		t.Errorf("the script was not handed the linking document: %q", runs[0].Logs)
	}
}

// And the same for every trigger in the vocabulary: registration is the only
// place a typo'd or unemitted trigger can be caught, so the list registration
// checks against must be exactly the list something emits.
func TestEveryAcceptedTriggerIsOneSomethingEmits(t *testing.T) {
	emitted := map[string]bool{
		document.EventCreated: true, document.EventUpdated: true,
		document.EventMoved: true, document.EventDeleted: true,
		document.EventRestored: true,
		"access.granted":       true, "access.revoked": true,
		linkgraph.EventLinkBecameStale: true, linkgraph.EventLinkBecameBroken: true,
		comment.EventCreated: true,
		question.EventPut:    true, question.EventReminder: true,
		dashboard.EventStateChanged: true,
		check.EventChecked:          true,
		reads.EventFeedback:         true,
		gap.EventReported:           true,
		chat.EventSessionEnded:      true,
	}
	for _, trigger := range automation.TriggerEvents {
		if !emitted[trigger] {
			t.Errorf("%q is accepted as a trigger but nothing emits it", trigger)
		}
	}
}
