package automation_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st      *store.Store
	docs    *document.Service
	shares  *sharing.Service
	authSvc *auth.Service
	svc     *automation.Service
	runner  *automation.Runner
	rt      = sandbox.NewQuickJS()
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "automation")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping automation tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	docs = document.New(s)
	shares = sharing.New(s)
	authSvc = auth.New(s)
	svc = automation.NewService(s, rt).WithDocuments(docs)
	opts := []automation.RunnerOption{automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))}
	if raceDetector {
		// The race detector slows the sandbox several times over, and on a
		// busy CI machine a script that builds a 300 KB page ran past the
		// 500 ms a run gets. The tests sharing this runner check what a
		// script does, not how fast: the ordinary run keeps the real limit,
		// and a test of the limit itself makes a runner of its own.
		opts = append(opts, automation.WithLimits(sandbox.Limits{Timeout: 5 * time.Second}))
	}
	runner = automation.NewRunner(s, docs, shares, authSvc, rt, opts...)

	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

func newActor(t *testing.T, name string) domain.Actor {
	t.Helper()
	return newPerson(t, authSvc, name)
}

func newDoc(t *testing.T, a domain.Actor, title string, tags ...string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: domain.SpaceWiki, Title: title, Content: "# " + title + "\n", Tags: tags,
	})
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	return d
}

func register(t *testing.T, owner domain.Actor, in automation.Input) automation.Automation {
	t.Helper()
	if in.Name == "" {
		in.Name = "test automation"
	}
	if in.Kind == "" {
		in.Kind = automation.KindEvent
	}
	if in.Kind == automation.KindEvent && len(in.Triggers) == 0 {
		in.Triggers = []string{"document.updated"}
	}
	in.Enabled = true

	a, err := svc.Create(ctx(), owner, in)
	if err != nil {
		t.Fatalf("register automation: %v", err)
	}
	return a
}

func fire(t *testing.T, a automation.Automation, subject *document.Document, actor domain.Actor) automation.Run {
	t.Helper()
	trigger := automation.Trigger{
		Type: "document.updated", At: time.Now().UTC(), Document: subject, Actor: &actor,
	}
	run, err := runner.Run(ctx(), a, trigger)
	if err != nil {
		t.Fatalf("run automation: %v", err)
	}
	return run
}

/* ------------------------------------------------------ propose and apply -- */

// A run that logs, or fails with, more than is kept of a line in Georgian is
// recorded: the line is cut between letters. A cut through one, three bytes
// in UTF-8, made Postgres refuse the whole run on 2026-11-05.
func TestALongLineInGeorgianIsKeptCutBetweenLetters(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Supper club", "")
	for _, tc := range []struct{ script, cut string }{
		{`export default function ({ actions }) { actions.log('x' + 'ქართული '.repeat(400)) }`, "logs"},
		{`export default function () { throw 'x' + 'ქართული '.repeat(400) }`, "error"},
	} {
		a := register(t, dana, automation.Input{Script: tc.script})
		run := fire(t, a, &doc, dana)
		if run.ID == uuid.Nil {
			t.Fatalf("the run was not recorded: %+v", run)
		}
		kept := map[string]string{"logs": run.Logs, "error": run.Error}[tc.cut]
		if !utf8.ValidString(run.Logs) || !utf8.ValidString(run.Error) || !strings.Contains(kept, "ქართული") || !strings.HasSuffix(kept, "…") {
			t.Errorf("%s: logs %q…, error %q…", tc.cut, firstOf(run.Logs), firstOf(run.Error))
		}
	}
}

func firstOf(s string) string {
	if r := []rune(s); len(r) > 20 {
		return string(r[:20])
	}
	return s
}

func TestAScriptSharesWhatItsOwnerCanShare(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	doc := newDoc(t, dana, "Deploy Runbook", "runbook")

	a := register(t, dana, automation.Input{
		Scope: automation.Scope{Tags: []string{"runbook"}},
		Script: `export default function ({ doc, actions }) {
			if (doc.tags.includes('runbook')) {
				actions.share('sam@codna.test', 'read')
				actions.log('shared ' + doc.slug)
			}
		}`,
	})

	run := fire(t, a, &doc, dana)

	if run.Status != automation.StatusOK {
		t.Fatalf("status = %s, error = %s", run.Status, run.Error)
	}
	if len(run.Actions) != 1 || !run.Actions[0].Applied {
		t.Fatalf("actions = %+v", run.Actions)
	}

	// The grant is real: sam can now read it.
	if _, err := docs.Get(ctx(), sam, doc.ID.String()); err != nil {
		t.Errorf("sam cannot read the document the script shared: %v", err)
	}
	if !strings.Contains(run.Logs, "deploy-runbook") {
		t.Errorf("logs = %q", run.Logs)
	}
}

// The heart of the design. A script proposes; the host decides. No amount of
// cleverness in the script changes what the host will approve.
func TestAScriptCannotExceedItsOwner(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	mallory := newActor(t, "mallory")

	// Dana's private document. Mallory cannot see it, let alone share it.
	danas := newDoc(t, dana, "Salary Bands", "confidential")

	a := register(t, mallory, automation.Input{
		Kind: automation.KindSchedule, Schedule: "0 9 * * 1", Timezone: "UTC",
		Script: fmt.Sprintf(`export default function ({ actions }) {
			actions.share('mallory@codna.test', 'write', { document: '%s' })
		}`, danas.ID),
	})

	run, err := runner.Run(ctx(), a, automation.Trigger{
		Type: "schedule.tick", At: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(run.Actions) != 1 {
		t.Fatalf("actions = %+v", run.Actions)
	}
	if run.Actions[0].Applied {
		t.Fatal("a script granted its author access to a document its author could not see")
	}
	if run.Actions[0].Reason == "" {
		t.Error("the rejection was recorded without a reason")
	}

	// And nothing changed.
	if _, err := docs.Get(ctx(), mallory, danas.ID.String()); err == nil {
		t.Error("mallory can now read dana's document")
	}
	if _, err := docs.Get(ctx(), sam, danas.ID.String()); err == nil {
		t.Error("the document leaked to a third party")
	}
}

// Reads run as the owner too, or a scheduled script becomes a way to walk the
// whole knowledge base.
func TestReadsAreScopedToTheOwner(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	mallory := newActor(t, "mallory")

	newDoc(t, dana, "Salary Bands", "confidential")
	newDoc(t, dana, "Board Minutes", "confidential")
	mine := newDoc(t, mallory, "My Notes", "confidential")

	a := register(t, mallory, automation.Input{
		Kind: automation.KindSchedule, Schedule: "0 9 * * 1", Timezone: "UTC",
		Script: `export default function ({ codna, actions }) {
			const found = codna.find({ space: 'wiki', tags: ['confidential'] })
			actions.log('saw ' + found.map(d => d.title).join('|'))
		}`,
	})

	run, err := runner.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Status != automation.StatusOK {
		t.Fatalf("status = %s error = %s", run.Status, run.Error)
	}

	if !strings.Contains(run.Logs, mine.Title) {
		t.Errorf("the script could not see its owner's own document: %q", run.Logs)
	}
	for _, hidden := range []string{"Salary Bands", "Board Minutes"} {
		if strings.Contains(run.Logs, hidden) {
			t.Errorf("a read returned %q, which the owner cannot see: %q", hidden, run.Logs)
		}
	}
}

func TestATagIsAddedAndRecordedAsARevision(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) { actions.addTag('reviewed') }`,
	})
	run := fire(t, a, &doc, dana)

	if run.Status != automation.StatusOK || !run.Actions[0].Applied {
		t.Fatalf("run = %+v", run)
	}
	after, err := docs.Get(ctx(), dana, doc.ID.String())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !hasTag(after.Tags, "reviewed") {
		t.Errorf("tags = %v", after.Tags)
	}
	if after.Version <= doc.Version {
		t.Error("the tag change did not produce a revision")
	}
}

// Writing a revision that changes nothing would fill the history a user asked
// to keep clean, on every matching event forever.
func TestAddingATagThatIsAlreadyThereWritesNothing(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook", "reviewed")

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) { actions.addTag('reviewed') }`,
	})
	run := fire(t, a, &doc, dana)

	if run.Status != automation.StatusOK {
		t.Fatalf("status = %s error = %s", run.Status, run.Error)
	}
	after, err := docs.Get(ctx(), dana, doc.ID.String())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if after.Version != doc.Version {
		t.Errorf("version went %d → %d for a change that changed nothing", doc.Version, after.Version)
	}
}

/* ------------------------------------------------------------ misbehaving -- */

func TestARunawayScriptIsRecordedAsATimeout(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	bounded := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLimits(sandbox.Limits{Timeout: 150 * time.Millisecond}),
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) {
			actions.addTag('first')
			while (true) {}
		}`,
	})

	run, err := bounded.Run(ctx(), a, automation.Trigger{
		Type: "document.updated", At: time.Now().UTC(), Document: &doc, Actor: &dana,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if run.Status != automation.StatusTimeout {
		t.Errorf("status = %s, want timeout", run.Status)
	}
	if run.LimitHit != "execution_time" {
		t.Errorf("limit_hit = %q", run.LimitHit)
	}
	// Nothing is applied on a breach, including what was queued before it.
	after, _ := docs.Get(ctx(), dana, doc.ID.String())
	if hasTag(after.Tags, "first") {
		t.Error("an action queued before the timeout was applied")
	}
}

func TestAThrowingScriptIsRecordedWithItsMessage(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	a := register(t, dana, automation.Input{
		Script: `export default function () { throw new Error('the vendor list is empty') }`,
	})
	run := fire(t, a, &doc, dana)

	if run.Status != automation.StatusFailed {
		t.Errorf("status = %s", run.Status)
	}
	if !strings.Contains(run.Error, "vendor list is empty") {
		t.Errorf("error = %q, want the script's own message", run.Error)
	}
}

// A script that has been erroring since a schema change three weeks ago should
// not stay quietly broken: it burns a sandbox on every matching event while its
// owner believes it works.
func TestRepeatedFailuresDisableTheAutomationAndTellItsOwner(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	a := register(t, dana, automation.Input{
		Script: `export default function () { throw new Error('still broken') }`,
	})

	for range 5 {
		fire(t, a, &doc, dana)
	}

	after, err := svc.Get(ctx(), dana, a.ID)
	if err != nil {
		t.Fatalf("reload automation: %v", err)
	}
	if after.Enabled {
		t.Error("an automation that failed five times in a row is still enabled")
	}

	notes, err := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{
		RecipientID: dana.ID, RowLimit: 20,
	})
	if err != nil {
		t.Fatalf("notifications: %v", err)
	}
	var told bool
	for _, n := range notes {
		if n.Type == "automation.disabled" {
			told = true
		}
	}
	if !told {
		t.Error("the owner was not told their automation was disabled")
	}

	// Run by hand while off, to see what is wrong, it fails again: no news.
	fire(t, after, &doc, dana)
	notes, err = st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{
		RecipientID: dana.ID, RowLimit: 20,
	})
	if err != nil {
		t.Fatalf("notifications: %v", err)
	}
	told = false
	for _, n := range notes {
		if n.Type == "automation.disabled" {
			if told {
				t.Error("told twice that it was switched off")
			}
			told = true
		}
	}

	// Why stays on it, where its owner sees that it is off, until it is on.
	if !strings.Contains(after.DisabledReason, "still broken") || after.DisabledAt == nil {
		t.Errorf("reason = %q at %v, want the last run's error and a time", after.DisabledReason, after.DisabledAt)
	}
	on, err := svc.SetEnabled(ctx(), dana, a.ID, true)
	if err != nil {
		t.Fatalf("switch it back on: %v", err)
	}
	reloaded, err := svc.Get(ctx(), dana, a.ID)
	if err != nil {
		t.Fatalf("reload automation: %v", err)
	}
	if on.DisabledReason != "" || reloaded.DisabledReason != "" || reloaded.DisabledAt != nil {
		t.Errorf("switched on, it still says why it was off: %q", reloaded.DisabledReason)
	}
}

// A run whose every action CoDNA refused ends "ok" and changes nothing. Five
// of them in a row are a broken automation, like five that threw.
func TestRunsRefusedEverythingDisableTheAutomation(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) { actions.share('nobody@codna.test', 'read') }`,
	})
	for range 5 {
		if run := fire(t, a, &doc, dana); run.Status != automation.StatusOK || !run.Failed() {
			t.Fatalf("run = %s, failed = %v, want an ok run that failed", run.Status, run.Failed())
		}
	}

	after, err := svc.Get(ctx(), dana, a.ID)
	if err != nil {
		t.Fatalf("reload automation: %v", err)
	}
	if after.Enabled {
		t.Fatal("an automation refused everything five times in a row is still enabled")
	}
	if !strings.Contains(after.DisabledReason, "refused everything") {
		t.Errorf("reason = %q, want it to say what was refused", after.DisabledReason)
	}
}

// Only a run that changed nothing at all counts. One that did some of what it
// proposed, or proposed what already held, did its job.
func TestRunsThatDidSomethingAreNotFailures(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newActor(t, "sam")
	doc := newDoc(t, dana, "Deploy Runbook")

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) {
			actions.share('sam@codna.test', 'read')
			actions.share('nobody@codna.test', 'read')
		}`,
	})
	for range 6 {
		if run := fire(t, a, &doc, dana); run.Failed() {
			t.Fatalf("run failed: %+v", run.Actions)
		}
	}

	after, err := svc.Get(ctx(), dana, a.ID)
	if err != nil {
		t.Fatalf("reload automation: %v", err)
	}
	if !after.Enabled {
		t.Errorf("switched off, though each run shared with sam or found it shared: %s", after.DisabledReason)
	}
}

/* ------------------------------------------------------------- validation -- */

func TestRegistrationRejectsWhatCannotWork(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	for name, in := range map[string]automation.Input{
		"no script": {
			Name: "x", Kind: automation.KindEvent, Triggers: []string{"document.updated"},
		},
		"unknown trigger": {
			Name: "x", Kind: automation.KindEvent, Triggers: []string{"document.sneezed"},
			Script: "export default function () {}",
		},
		"event with no trigger": {
			Name: "x", Kind: automation.KindEvent, Script: "export default function () {}",
		},
		"schedule with no cron": {
			Name: "x", Kind: automation.KindSchedule, Script: "export default function () {}",
		},
		"invalid cron": {
			Name: "x", Kind: automation.KindSchedule, Schedule: "not a cron",
			Script: "export default function () {}",
		},
		"unknown timezone": {
			Name: "x", Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
			Timezone: "Mars/Olympus", Script: "export default function () {}",
		},
		"script too large": {
			Name: "x", Kind: automation.KindEvent, Triggers: []string{"document.updated"},
			Script: strings.Repeat("// padding\n", 20000),
		},
		"script that does not compile": {
			Name: "x", Kind: automation.KindEvent, Triggers: []string{"document.updated"},
			Script: "export default function ( {",
		},
		"script with no default export": {
			Name: "x", Kind: automation.KindEvent, Triggers: []string{"document.updated"},
			Script: "function run() {}",
		},
		"async script": {
			Name: "x", Kind: automation.KindEvent, Triggers: []string{"document.updated"},
			Script: "export default async function () {}",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := svc.Create(ctx(), dana, in); err == nil {
				t.Error("accepted")
			}
		})
	}
}

// A script that cannot run is refused when it is written, saying where, rather
// than failing on the first event it meets and being switched off five later.
func TestAScriptThatCannotRunIsRefusedWhenSaved(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	broken := "export default function ({ actions }) {\n  actions.addTag('x'\n}\n"

	_, err := svc.Create(ctx(), dana, automation.Input{
		Name: "x", Kind: automation.KindEvent, Triggers: []string{"document.updated"}, Script: broken,
	})
	if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "(line 3)") {
		t.Fatalf("create = %v, want it refused, naming line 3", err)
	}

	a := register(t, dana, automation.Input{Script: `export default function () {}`})
	_, err = svc.Update(ctx(), dana, a.ID, automation.Input{
		Name: a.Name, Kind: a.Kind, Triggers: a.Triggers, Script: broken,
	})
	if !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("update = %v, want it refused", err)
	}

	// One stored before scripts were checked stays off until it is mended.
	stored, err := st.CreateAutomation(ctx(), sqlcgen.CreateAutomationParams{
		ID: domain.NewID(), Name: "older", Kind: sqlcgen.AutomationKindEvent,
		TriggerEvents: []string{"document.updated"}, Scope: []byte(`{}`), Timezone: "UTC",
		Script: broken, ScriptHash: []byte("x"), OwnerID: dana.ID,
	})
	if err != nil {
		t.Fatalf("store an older automation: %v", err)
	}
	if _, err := svc.SetEnabled(ctx(), dana, stored.ID, true); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("enable = %v, want it refused", err)
	}
	if _, err := svc.SetEnabled(ctx(), dana, stored.ID, false); err != nil {
		t.Errorf("switching it off = %v, want that always allowed", err)
	}
}

// A cron expression that does not parse is a script that silently never fires.
// Catching it at registration is the only place anyone is listening.
func TestAScheduledAutomationGetsANextRun(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	a := register(t, dana, automation.Input{
		Kind: automation.KindSchedule, Schedule: "0 9 * * 1", Timezone: "Asia/Tbilisi",
		Script: `export default function () {}`,
	})

	if a.NextRunAt == nil {
		t.Fatal("no next run computed")
	}
	if !a.NextRunAt.After(time.Now()) {
		t.Errorf("next run %v is in the past", a.NextRunAt)
	}
	// 09:00 in Tbilisi (UTC+4, no DST) is 05:00 UTC.
	if h := a.NextRunAt.UTC().Hour(); h != 5 {
		t.Errorf("next run is at %02d:00 UTC; the timezone was ignored", h)
	}
}

// An event automation given a schedule becomes a scheduled one, and back.
// The kind was not saved, so the change failed the table's shape check and
// answered "an internal error occurred" (2026-11-05).
func TestAnAutomationCanChangeBetweenEventsAndASchedule(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	script := `export default function () {}`
	a := register(t, dana, automation.Input{
		Kind: automation.KindEvent, Triggers: []string{"document.created"}, Script: script,
	})

	a, err := svc.Update(ctx(), dana, a.ID, automation.Input{Name: a.Name, Kind: automation.KindSchedule,
		Schedule: "0 12 * * *", Timezone: "Asia/Tbilisi", Script: script})
	if err != nil {
		t.Fatalf("event to schedule: %v", err)
	}
	if a.Kind != automation.KindSchedule || a.NextRunAt == nil || len(a.Triggers) != 0 {
		t.Errorf("after event to schedule: kind %s, next run %v, triggers %v", a.Kind, a.NextRunAt, a.Triggers)
	}

	a, err = svc.Update(ctx(), dana, a.ID, automation.Input{Name: a.Name, Kind: automation.KindEvent,
		Triggers: []string{"document.updated"}, Script: script})
	if err != nil {
		t.Fatalf("schedule to event: %v", err)
	}
	if a.Kind != automation.KindEvent || a.Schedule != "" || a.NextRunAt != nil {
		t.Errorf("after schedule to event: kind %s, schedule %q, next run %v", a.Kind, a.Schedule, a.NextRunAt)
	}
}

/* ------------------------------------------------------------- visibility -- */

func TestOneMemberCannotSeeOrChangeAnothersAutomation(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")

	a := register(t, dana, automation.Input{Script: `export default function () {}`})

	if _, err := svc.Get(ctx(), sam, a.ID); err == nil {
		t.Error("sam can read dana's automation")
	}
	if err := svc.Delete(ctx(), sam, a.ID); err == nil {
		t.Error("sam can delete dana's automation")
	}
	if list, err := svc.List(ctx(), sam, 50); err != nil || len(list) != 0 {
		t.Errorf("sam's list = %d automations (err %v)", len(list), err)
	}
}

// An automation's code says what its owner works on, so nobody else reads it:
// not another person, and not management.
func TestOnlyItsOwnerSeesAnAutomation(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	a := register(t, dana, automation.Input{Script: `export default function () {}`})

	m := domain.Management(domain.AuthToken, uuid.New())
	if list, err := svc.List(ctx(), m, 50); err != nil || len(list) != 0 {
		t.Errorf("management lists %d automations (err %v), want none", len(list), err)
	}
	if _, err := svc.Get(ctx(), m, a.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("management read an automation: err = %v", err)
	}
}

func hasTag(tags []string, want string) bool {
	for _, t := range tags {
		if t == want {
			return true
		}
	}
	return false
}

// newPerson adds someone the way management does, and returns them as an
// actor with their groups -- Everyone included -- as they would sign in.
func newPerson(t *testing.T, svc *auth.Service, name string) domain.Actor {
	t.Helper()
	u, err := svc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := svc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return a
}
