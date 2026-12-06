package automation_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

const campaignsPage = "Spend for each campaign, from the campaign database.\n\n" +
	"![Campaigns](campaigns.files/dashboard.html)\n\n" +
	"## Data\n\n" +
	"```json stats\n[]\n```\n\n" +
	"```json target\n{\n  \"spend\": 100\n}\n```\n"

// A script keeps a dashboard's numbers current (docs/adr/0036): it writes
// the datasets it names into the page and leaves the rest as it is. The
// version names the automation, so the page can say what refreshes it, and
// its owner, alone, is told which automation that is and how its last run
// went.
func TestAScriptRefreshesADashboardsData(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	page, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceOutput, Path: "dashboards", Slug: "campaigns", Title: "Campaigns", Content: campaignsPage,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shares.Share(ctx(), dana, sharing.ShareRequest{
		DocumentRefs: []string{page.ID.String()}, Recipient: "sam@codna.test", Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatal(err)
	}
	dashboards := dashboard.New(st, docs, nil)
	if r, err := dashboards.RefresherOf(ctx(), dana, page.ID.String()); err != nil || r != nil {
		t.Fatalf("before any automation wrote it: %+v (%v)", r, err)
	}

	a := register(t, dana, automation.Input{Name: "Daily campaigns", Kind: automation.KindSchedule, Schedule: "30 8 * * *", Script: `
export default function ({ actions }) {
  actions.write({ into: 'output:dashboards/campaigns', data: { stats: [{ day: '2026-11-05', spend: 120.5 }], extra: 7 } })
  actions.write({ into: 'output:dashboards/none', data: { stats: [] } })
  actions.write({ into: 'output:dashboards/campaigns', content: 'Gone.', data: { stats: [] } })
  actions.write({ into: 'output:dashboards/campaigns', data: { 'has space': 1 } })
  actions.write({ into: 'wiki:dashboards/campaigns', data: { stats: [] } })
}`})
	at := time.Date(2026, 11, 6, 8, 30, 0, 0, time.UTC)
	run, err := runner.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || len(run.Actions) != 5 {
		t.Fatalf("run = %s %s %+v", run.Status, run.Error, run.Actions)
	}
	if w := run.Actions[0]; !w.Applied || len(w.Data) != 0 || !strings.Contains(strings.ReplaceAll(string(w.Payload), " ", ""), `"datasets":["stats","extra"]`) {
		t.Errorf("the write = %+v (%s): applied, its data left out of the record, its datasets named", w, w.Payload)
	}
	for i, want := range map[int]string{1: "publish its dashboard first", 2: "content or data, not both", 3: "cannot name a dataset", 4: "only in output"} {
		if a := run.Actions[i]; a.Applied || !strings.Contains(a.Reason, want) {
			t.Errorf("write %d = %+v, want refused saying %q", i, a, want)
		}
	}

	page, err = docs.Get(ctx(), dana, page.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(campaignsPage, "```json stats\n[]\n```", "```json stats\n[\n{\"day\":\"2026-11-05\",\"spend\":120.5}\n]\n```", 1) +
		"\n```json extra\n7\n```\n"
	if page.Content != want || page.Version != 2 {
		t.Fatalf("page v%d =\n%s\nwant\n%s", page.Version, page.Content, want)
	}
	revs, err := docs.History(ctx(), dana, page.ID.String(), 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if revs[0].ChangeSummary != "Data refreshed by the automation “Daily campaigns”" {
		t.Errorf("history = %+v", revs[0])
	}

	mine, err := dashboards.RefresherOf(ctx(), dana, page.ID.String())
	if err != nil || mine == nil {
		t.Fatalf("dana's: %+v (%v)", mine, err)
	}
	if mine.Automation != "Daily campaigns" || !mine.Yours || mine.ID != a.ID || mine.Kind != "schedule" || mine.LastFailure != nil {
		t.Errorf("dana's = %+v", mine)
	}
	theirs, err := dashboards.RefresherOf(ctx(), sam, page.ID.String())
	if err != nil || theirs == nil {
		t.Fatalf("sam's: %+v (%v)", theirs, err)
	}
	if theirs.Automation != "Daily campaigns" || theirs.Yours || theirs.ID != uuid.Nil || theirs.Kind != "" {
		t.Errorf("sam's = %+v: the name and when, nothing of dana's automation", theirs)
	}

	// The same data again makes no version, in a dry run and a real one.
	tried, err := runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if w := tried.Outcomes[0].Actions[0]; !w.Unchanged {
		t.Errorf("a dry run of the same data = %+v, want already so", w)
	}
	again, err := runner.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at.Add(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if w := again.Actions[0]; w.Applied || !w.Unchanged {
		t.Errorf("the same data again = %+v", w)
	}
	if page, _ = docs.Get(ctx(), dana, page.ID.String()); page.Version != 2 {
		t.Errorf("the same data made v%d", page.Version)
	}
	if later, _ := dashboards.RefresherOf(ctx(), dana, page.ID.String()); !later.RefreshedAt.After(mine.RefreshedAt) {
		t.Errorf("a run that found the numbers unchanged did not count as a refresh: %v, then %v", mine.RefreshedAt, later.RefreshedAt)
	}

	// Its owner is told when it last failed.
	if _, err := svc.Update(ctx(), dana, a.ID, automation.Input{Name: a.Name, Kind: automation.KindSchedule, Schedule: a.Schedule,
		Script: `export default function () { throw new Error('the campaign database is down') }`}); err != nil {
		t.Fatal(err)
	}
	a, _ = svc.Get(ctx(), dana, a.ID)
	if _, err := runner.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at.Add(48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	failed, err := dashboards.RefresherOf(ctx(), dana, page.ID.String())
	if err != nil || failed.LastFailure == nil || !strings.Contains(failed.LastFailure.Error, "the campaign database is down") {
		t.Errorf("after a failed run: %+v (%v)", failed, err)
	}
	if theirs, _ := dashboards.RefresherOf(ctx(), sam, page.ID.String()); theirs.LastFailure != nil {
		t.Errorf("sam was told of dana's failure: %+v", theirs.LastFailure)
	}
}
