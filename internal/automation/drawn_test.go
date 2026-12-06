package automation_test

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/storage"
)

const dailyDrawing = `<!doctype html><html><body><div id="c"></div>
<script>document.getElementById('c').textContent = JSON.stringify(codna.data('sends'))</script></body></html>`

// A script makes a dashboard of each page it writes (docs/adr/0037): it
// copies the drawing a page its owner published shows, and the page it
// writes draws its own data with it.
func TestAScriptWritesADashboardWithADrawingItsOwnerPublished(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := attachment.New(st, blobs, docs)
	dashboards := dashboard.New(st, docs, files)
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), automation.WithDashboards(dashboards))

	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:campaigns/dashboard", Title: "Campaigns", Description: "The latest day.", HTML: dailyDrawing,
	}); err != nil {
		t.Fatal(err)
	}
	sams, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{
		Document: "output:campaigns/sams", Title: "Sam's", Description: "Sam's.", HTML: dailyDrawing + "<!-- sam -->",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shares.Share(ctx(), sam, sharing.ShareRequest{
		DocumentRefs: []string{sams.Document.ID.String()}, Recipient: "dana@codna.test", Permission: domain.PermissionWrite,
	}); err != nil {
		t.Fatal(err)
	}

	a := register(t, dana, automation.Input{Name: "Daily campaigns", Kind: automation.KindSchedule, Schedule: "30 8 * * *", Script: `
export default function ({ actions }) {
  actions.write({ into: 'output:campaigns/daily/2026-11-05', title: 'Campaigns, 5 November',
    content: 'Sends on 5 November.\n\n![Campaigns](dashboard.html)\n\n## Sent out\n\n| Channel | Sent |\n|---|---|\n| SMS | 12 |\n',
    data: { sends: [{ channel: 'SMS', sent: 12 }] }, drawing: 'output:campaigns/dashboard' })
  actions.write({ into: 'output:campaigns/daily/x', content: 'X.', drawing: 'output:campaigns/sams' })
  actions.write({ into: 'output:campaigns/daily/y', data: { sends: [] }, drawing: 'output:campaigns/dashboard' })
  actions.write({ into: 'output:campaigns/daily/z', content: 'Z.', drawing: 'output:campaigns/nowhere' })
  actions.write({ into: 'wiki:campaigns/daily/w', content: 'W.', drawing: 'output:campaigns/dashboard' })
}`})
	at := time.Date(2026, 11, 6, 8, 30, 0, 0, time.UTC)
	run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || len(run.Actions) != 5 {
		t.Fatalf("run = %s %s %+v", run.Status, run.Error, run.Actions)
	}
	said := strings.ReplaceAll(string(run.Actions[0].Payload), " ", "")
	if w := run.Actions[0]; !w.Applied || w.Content != "" || len(w.Data) != 0 ||
		!strings.Contains(said, `"drawing":"output:campaigns/dashboard"`) || !strings.Contains(said, `"datasets":["sends"]`) {
		t.Errorf("the write = %+v (%s): applied, its text and data left out of the record, its drawing named", w, w.Payload)
	}
	for i, want := range map[int]string{1: "did not publish", 2: "needs content", 3: "no page", 4: "only in output"} {
		if a := run.Actions[i]; a.Applied || !strings.Contains(a.Reason, want) {
			t.Errorf("write %d = %+v, want refused saying %q", i, a, want)
		}
	}

	page, err := docs.Get(ctx(), dana, "output:campaigns/daily/2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	want := "Sends on 5 November.\n\n![Campaigns](2026-11-05.files/dashboard.html)\n\n## Sent out\n\n| Channel | Sent |\n|---|---|\n| SMS | 12 |\n\n## Data\n\n" +
		"```json sends\n[\n{\"channel\":\"SMS\",\"sent\":12}\n]\n```\n"
	if page.Content != want || page.Title != "Campaigns, 5 November" || page.Version != 1 {
		t.Fatalf("page v%d %q =\n%s\nwant\n%s", page.Version, page.Title, page.Content, want)
	}
	copied, err := files.FindIn(ctx(), dana, page.ID.String(), "dashboard.html")
	if err != nil || !copied.IsDrawing() || copied.CreatedBy == nil || *copied.CreatedBy != dana.ID {
		t.Fatalf("the copy = %+v (%v): a drawing of the page's own, added as dana", copied, err)
	}
	served, err := dashboards.Serve(ctx(), dana, "output/campaigns/daily/2026-11-05.files/dashboard.html", "light", "")
	if err != nil || !strings.Contains(string(served.Body), `"sent":12`) {
		t.Fatalf("served: %v\n%s", err, served.Body)
	}
	revs, err := docs.History(ctx(), dana, page.ID.String(), 10, 0)
	if err != nil || revs[0].ChangeSummary != "Written by the automation “Daily campaigns”" {
		t.Errorf("history = %+v (%v)", revs, err)
	}
	if refresher, err := dashboards.RefresherOf(ctx(), dana, page.ID.String()); err != nil || refresher == nil || refresher.Automation != "Daily campaigns" {
		t.Errorf("refresher = %+v (%v)", refresher, err)
	}

	// The same page again changes nothing, in a dry run and a real one.
	tried, err := r.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if w := tried.Outcomes[0].Actions[0]; !w.Unchanged {
		t.Errorf("a dry run of the same page = %+v, want already so", w)
	}
	again, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at.Add(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if w := again.Actions[0]; w.Applied || !w.Unchanged {
		t.Errorf("the same page again = %+v", w)
	}

	// A new drawing published on the page it copies from reaches the pages
	// written after it; what a page drew before stays in its history.
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:campaigns/dashboard", HTML: dailyDrawing + "<!-- v2 -->",
	}); err != nil {
		t.Fatal(err)
	}
	tried, err = r.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if w := tried.Outcomes[0].Actions[0]; w.Unchanged || !w.WouldApply {
		t.Errorf("a dry run with a new drawing = %+v, want it would apply", w)
	}
	if _, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at.Add(48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	page, _ = docs.Get(ctx(), dana, page.ID.String())
	if page.Version != 2 || !strings.Contains(page.Content, "](2026-11-05.files/dashboard-2.html)") || strings.Count(page.Content, "![") != 1 {
		t.Errorf("after the new drawing, v%d:\n%s", page.Version, page.Content)
	}
}
