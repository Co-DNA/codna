package automation_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
)

// A change to what a page keeps runs the automations that hear of it at once
// (docs/adr/0055): one event for one request, however many keys it changed,
// given the keys as they now are. A scope of one page keeps the others out.
func TestAChangeToWhatAPageKeepsRunsItsAutomation(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	dashboards := dashboard.New(st, docs, nil)

	requests, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceOutput, Path: "studio", Title: "Requests", Content: "# Requests\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceOutput, Path: "studio", Title: "Other", Content: "# Other\n",
	})
	if err != nil {
		t.Fatal(err)
	}

	a := register(t, dana, automation.Input{
		Triggers: []string{dashboard.EventStateChanged},
		Scope:    automation.Scope{Document: "output:studio/requests"},
		Script: `export default function ({ doc, actor, event, actions }) {
			actions.log(doc.title + ' by ' + actor.name + ': ' + JSON.stringify(event.state))
		}`,
	})
	if a.Scope.Document != requests.ID.String() {
		t.Fatalf("the scope keeps %q, want the page's id %s", a.Scope.Document, requests.ID)
	}
	// Sam's hears every page's state, but may read none of dana's.
	b := register(t, sam, automation.Input{
		Triggers: []string{dashboard.EventStateChanged},
		Script:   `export default function ({ actions }) { actions.log('heard') }`,
	})

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := outbox.New(st, []outbox.Consumer{consumer()}, outbox.WithLogger(quiet))
	drain := func() {
		t.Helper()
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
	drain()

	by := 1.0
	if _, err := dashboards.ChangeState(ctx(), dana, requests.ID.String(), []dashboard.Change{
		{Key: "request", Value: json.RawMessage(`{"source":"raw:2026/11/intro","voice":"nino"}`)},
		{Key: "clicks", Add: &by},
		{Key: "never-there"}, // taken out, but it was not there: nothing to tell of
	}, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.ChangeState(ctx(), dana, other.ID.String(), []dashboard.Change{
		{Key: "request", Value: json.RawMessage(`1`)},
	}, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	drain()

	runs := runsFor(t, dana, a)
	if len(runs) != 1 {
		t.Fatalf("got %d runs, want one: one request, and the other page out of scope", len(runs))
	}
	want := `Requests by dana: {"changes":[{"key":"request","value":{"source":"raw:2026/11/intro","voice":"nino"}},{"key":"clicks","value":1}]}`
	if runs[0].Logs != want {
		t.Errorf("the script was told\n%s\nwant\n%s", runs[0].Logs, want)
	}
	if got := runsFor(t, sam, b); len(got) != 0 {
		t.Errorf("sam's automation ran on pages sam cannot read: %+v", got)
	}

	// Clearing is a change too: the keys that went, as null.
	if _, err := dashboards.ClearState(ctx(), dana, requests.ID.String(), nil); err != nil {
		t.Fatal(err)
	}
	drain()
	runs = runsFor(t, dana, a)
	if len(runs) != 2 || !strings.Contains(runs[0].Logs, `{"changes":[{"key":"clicks","value":null},{"key":"request","value":null}]}`) {
		t.Fatalf("after clearing, runs = %d, latest %q", len(runs), runs[0].Logs)
	}
	// And clearing what is not there tells of nothing.
	if _, err := dashboards.ClearState(ctx(), dana, requests.ID.String(), nil); err != nil {
		t.Fatal(err)
	}
	drain()
	if runs = runsFor(t, dana, a); len(runs) != 2 {
		t.Fatalf("clearing nothing ran it: %d runs", len(runs))
	}
}

// A scope names a page its owner can read, or none.
func TestAScopeOfOnePageMustBeOneTheOwnerCanRead(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	newDoc(t, dana, "Private")
	_, err := svc.Create(ctx(), sam, automation.Input{
		Name: "nosy", Kind: automation.KindEvent, Triggers: []string{dashboard.EventStateChanged},
		Scope:  automation.Scope{Document: "wiki:private"},
		Script: `export default function () {}`,
	})
	if err == nil || !strings.Contains(err.Error(), "not a page you can read") {
		t.Fatalf("err = %v", err)
	}
	_, err = svc.Create(ctx(), dana, automation.Input{
		Name: "weekly", Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Scope:  automation.Scope{Document: "wiki:private"},
		Script: `export default function () {}`,
	})
	if err == nil || !strings.Contains(err.Error(), "event automation") {
		t.Fatalf("a schedule with a page scope: err = %v", err)
	}
}
