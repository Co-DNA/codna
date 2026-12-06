package automation_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

// A script writes its report page itself (docs/adr/0026): made as its owner
// in output, then a new version on the next run, with the automation named in
// the page's history. Anywhere but output, too large, or a page the owner
// cannot edit, is refused with the reason.
func TestAScriptWritesAPageInOutput(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	erin := newActor(t, "erin")
	theirs, err := docs.Create(ctx(), erin, document.CreateInput{Space: domain.SpaceOutput, Path: "reports", Slug: "erins", Title: "Erin's", Content: "Hers."})
	if err != nil {
		t.Fatal(err)
	}
	a := register(t, dana, automation.Input{Name: "Daily campaigns", Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export default function ({ event, actions }) {
  const day = event.at.slice(0, 10)
  actions.write({ into: 'output:reports/campaigns/today', title: 'Campaigns', content: '# Campaigns\n\nClicks: 150\n' })
  actions.write({ into: 'wiki:reports/' + day, content: 'Not here.' })
  actions.write({ into: 'output:reports/big', content: 'x'.repeat(300 * 1024) })
  actions.write({ into: '` + theirs.Address.String() + `', content: 'Mine now.' })
}`})
	at := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	run, err := runner.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || len(run.Actions) != 4 {
		t.Fatalf("run = %s %s %+v", run.Status, run.Error, run.Actions)
	}
	if w := run.Actions[0]; !w.Applied || w.Content != "" || w.Title != "Campaigns" {
		t.Errorf("the write = %+v: applied, its text left out of the record", w)
	}
	for i, want := range map[int]string{1: "only in output", 2: "at most 256 KB", 3: "cannot edit"} {
		if a := run.Actions[i]; a.Applied || !strings.Contains(a.Reason, want) {
			t.Errorf("write %d = %+v, want refused saying %q", i, a, want)
		}
	}

	page, err := docs.Get(ctx(), dana, "output:reports/campaigns/today")
	if err != nil {
		t.Fatal(err)
	}
	if page.Title != "Campaigns" || !strings.Contains(page.Content, "Clicks: 150") || page.CreatedBy != dana.ID {
		t.Errorf("page = %q %q by %s", page.Title, page.Content, page.CreatedBy)
	}
	revs, err := docs.History(ctx(), dana, page.ID.String(), 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 || revs[0].ChangeSummary != "Written by the automation “Daily campaigns”" {
		t.Errorf("history = %+v", revs)
	}

	// The same text again is already so in a dry run; new text is a new
	// version.
	tried, err := runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if w := tried.Outcomes[0].Actions[0]; !w.Unchanged {
		t.Errorf("a dry run of the same write = %+v, want already so", w)
	}

	// New text is a new version, its title kept when none is given.
	b := register(t, dana, automation.Input{Name: "Evening campaigns", Kind: automation.KindSchedule, Schedule: "0 18 * * *", Script: `
export default function ({ actions }) {
  actions.write({ into: 'output:reports/campaigns/today', content: '# Campaigns\n\nClicks: 200\n' })
}`})
	if run, err := runner.Run(ctx(), b, automation.Trigger{Type: "schedule.tick", At: at}); err != nil || !run.Actions[0].Applied {
		t.Fatalf("second write: %+v (%v)", run, err)
	}
	page, _ = docs.Get(ctx(), dana, "output:reports/campaigns/today")
	if page.Version != 2 || page.Title != "Campaigns" || !strings.Contains(page.Content, "Clicks: 200") {
		t.Errorf("after the second write: v%d %q %q", page.Version, page.Title, page.Content)
	}
	if revs, _ := docs.History(ctx(), dana, page.ID.String(), 10, 0); revs[0].ChangeSummary != "Written by the automation “Evening campaigns”" {
		t.Errorf("latest revision = %+v", revs[0])
	}
}
