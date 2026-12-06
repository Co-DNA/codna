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
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/storage"
)

// A script that writes a dashboard a day copies a drawing its owner
// published (docs/adr/0037). A data page is named by whoever publishes a
// drawing (docs/adr/0042), and a script has no way to say so: so the copy
// draws the data pages its owner named for the drawing it copies, and no
// other link the script's text holds.
func TestAScriptsDashboardDrawsWhatItsOwnerNamedForTheDrawingItCopies(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dashboards := dashboard.New(st, docs, attachment.New(st, blobs, docs))
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), automation.WithDashboards(dashboards))

	for address, title := range map[string]string{"output:pm/issues": "Issues", "output:hr/payroll": "Payroll"} {
		if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
			Document: address, Title: title, Description: title + ".",
			Data: []markdown.DatasetChange{{Name: "rows", Value: json.RawMessage(`[{"t":"` + title + `"}]`)}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	// The drawing to copy, published once, naming both: issues, and payroll
	// under the name pay.
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:templates/report", Title: "Report", Description: "The template.", HTML: dailyDrawing,
		Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}, {Name: "pay", Document: "output:hr/payroll"}},
	}); err != nil {
		t.Fatal(err)
	}

	a := register(t, dana, automation.Input{Name: "Daily report", Kind: automation.KindSchedule, Schedule: "30 8 * * *", Script: `
export default function ({ actions, event }) {
  actions.write({
    into: 'output:reports/' + event.due.slice(0, 10), title: 'Report',
    content: 'The day.\n\n## Data\n\n[issues](../pm/issues.md)\n[payroll](../hr/payroll.md)\n',
    data: { own: [1] }, drawing: 'output:templates/report',
  })
}`})
	for _, day := range []string{"2026-11-11", "2026-11-12"} {
		at, _ := time.Parse(time.RFC3339, day+"T08:30:00Z")
		run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at})
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != automation.StatusOK || len(run.Actions) != 1 || !run.Actions[0].Applied {
			t.Fatalf("%s: run = %s %s %+v", day, run.Status, run.Error, run.Actions)
		}
		served, err := dashboards.Serve(ctx(), dana, "output/reports/"+day+".files/dashboard.html", "light", "")
		if err != nil {
			t.Fatal(err)
		}
		body := string(served.Body)
		if !strings.Contains(body, `"issues/rows":[{"t":"Issues"}]`) {
			t.Errorf("%s: the page a script wrote does not draw what its owner named for the drawing it copies", day)
		}
		if strings.Contains(body, `"t":"Payroll"`) || strings.Contains(body, `"payroll/rows"`) {
			t.Errorf("%s: a link in the script's text was named, which its owner never named", day)
		}
	}

	// A link someone writes into a page the script wrote is not named by its
	// next run, though its owner named that page, by that name, for the
	// drawing it copies: the script's own text does not link to it.
	day := "output:reports/2026-11-11"
	page, err := docs.Get(ctx(), dana, day)
	if err != nil {
		t.Fatal(err)
	}
	planted := strings.Replace(page.Content, "[issues](../pm/issues.md)", "[issues](../pm/issues.md)\n[pay](../hr/payroll.md)", 1)
	if planted == page.Content {
		t.Fatalf("the page is not as expected:\n%s", page.Content)
	}
	if _, err := docs.Update(ctx(), dana, day, document.UpdateInput{Content: &planted}); err != nil {
		t.Fatal(err)
	}
	// The same day again, with new numbers so that it is written.
	b := register(t, dana, automation.Input{Name: "Daily report, again", Kind: automation.KindSchedule, Schedule: "30 9 * * *", Script: `
export default function ({ actions }) {
  actions.write({
    into: 'output:reports/2026-11-11', title: 'Report',
    content: 'The day, again.\n\n## Data\n\n[issues](../pm/issues.md)\n',
    data: { own: [2] }, drawing: 'output:templates/report',
  })
}`})
	at, _ := time.Parse(time.RFC3339, "2026-11-11T09:30:00Z")
	run, err := r.Run(ctx(), b, automation.Trigger{Type: "schedule.tick", At: at})
	if err != nil || run.Status != automation.StatusOK || len(run.Actions) != 1 || !run.Actions[0].Applied {
		t.Fatalf("the second script's run = %+v (%v)", run, err)
	}
	after, err := docs.Get(ctx(), dana, day)
	if err != nil {
		t.Fatal(err)
	}
	served, err := dashboards.Serve(ctx(), dana, "output/reports/2026-11-11.files/dashboard.html", "light", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(served.Body), `"t":"Payroll"`) {
		t.Errorf("a link written into the page was named by the script's next run:\n%s", after.Content)
	}
	if !strings.Contains(string(served.Body), `"issues/rows":[{"t":"Issues"}]`) {
		t.Errorf("the script's own link is no longer drawn:\n%s", after.Content)
	}
}
