package automation_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/storage"
)

// A script reads what a dashboard keeps of what people changed in it
// (docs/adr/0042), with the page, as its owner. It does not change it: what
// a script works out goes in the page's data, and the state is what people
// changed on top.
func TestAScriptReadsWhatADashboardKeeps(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dashboards := dashboard.New(st, docs, attachment.New(st, blobs, docs))
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), automation.WithDashboards(dashboards))

	tasks, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/tasks", Title: "Tasks", Description: "The tasks of the week.", HTML: dailyDrawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.ChangeState(ctx(), dana, tasks.Document.ID.String(), []dashboard.Change{
		{Key: "done.1", Value: json.RawMessage(`true`)},
		{Key: "note.2", Value: json.RawMessage(`{"text":"waiting on finance"}`)},
	}, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	// A page that keeps nothing has no state to speak of.
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/empty", Title: "Empty", Description: "Nothing ticked.", HTML: dailyDrawing,
	}); err != nil {
		t.Fatal(err)
	}

	const script = `
export default function ({ codna, actions }) {
  const tasks = codna.get('output:pm/tasks')
  const empty = codna.get('output:pm/empty')
  actions.write({ into: 'output:pm/seen', title: 'Seen', content: JSON.stringify({
    done: tasks.state['done.1'], note: tasks.state['note.2'].text, empty: empty.state === undefined,
  }) })
}`
	at := time.Date(2026, 11, 11, 8, 30, 0, 0, time.UTC)
	a := register(t, dana, automation.Input{Name: "Reads the ticks", Kind: automation.KindSchedule, Schedule: "30 8 * * *", Script: script})
	run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || len(run.Actions) != 1 || !run.Actions[0].Applied {
		t.Fatalf("run = %s %s %+v", run.Status, run.Error, run.Actions)
	}
	seen, err := docs.Get(ctx(), dana, "output:pm/seen")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seen.Content, `{"done":true,"note":"waiting on finance","empty":true}`) {
		t.Errorf("the script saw %s", seen.Content)
	}

	// As its owner: sam's script, which cannot read the page, is given no
	// page, so no state.
	b := register(t, sam, automation.Input{Name: "Sam's", Kind: automation.KindSchedule, Schedule: "30 8 * * *", Script: `
export default function ({ codna, actions }) {
  actions.write({ into: 'output:pm/sams', title: 'Sam', content: String(codna.get('output:pm/tasks')) })
}`})
	if run, err = r.Run(ctx(), b, automation.Trigger{Type: "schedule.tick", At: at}); err != nil || run.Status != automation.StatusOK {
		t.Fatalf("sam's run = %+v (%v)", run, err)
	}
	sams, err := docs.Get(ctx(), sam, "output:pm/sams")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sams.Content, "null") {
		t.Errorf("sam's script saw %s, want null", sams.Content)
	}
}
