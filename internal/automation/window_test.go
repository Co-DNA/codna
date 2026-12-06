package automation_test

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

// A scheduled tick stands for the period since the tick before it, in the
// schedule's own time zone: a report on [previous, due) covers each period
// once, and on a weekday schedule Monday's covers the weekend.
func TestATickKnowsThePeriodItStandsFor(t *testing.T) {
	const weekdays = "30 8 * * 1-5" // 08:30 on weekdays
	for _, c := range []struct {
		name              string
		at, due, previous string
	}{
		{"on time, midweek", "2026-10-28T04:30:02Z", "2026-10-28T04:30:00Z", "2026-10-27T04:30:00Z"},
		{"on Monday, after the weekend", "2026-11-02T04:30:00Z", "2026-11-02T04:30:00Z", "2026-10-30T04:30:00Z"},
		{"by hand, in the afternoon", "2026-10-28T11:00:00Z", "2026-10-28T04:30:00Z", "2026-10-27T04:30:00Z"},
		{"by hand, on Sunday", "2026-11-01T09:00:00Z", "2026-10-30T04:30:00Z", "2026-10-29T04:30:00Z"},
	} {
		at, _ := time.Parse(time.RFC3339, c.at)
		due, previous, ok := automation.Window(weekdays, "Asia/Tbilisi", at)
		if !ok || due.Format(time.RFC3339) != c.due || previous.Format(time.RFC3339) != c.previous {
			t.Errorf("%s: due %s, previous %s (%v); want %s, %s", c.name, due.Format(time.RFC3339), previous.Format(time.RFC3339), ok, c.due, c.previous)
		}
	}
	if _, _, ok := automation.Window(weekdays, "Mars/Olympus", time.Now()); ok {
		t.Error("a time zone that does not exist gave a period")
	}
}

// The script is told its tick's period, and a tick run by hand can be run as
// of a time that has passed, to try it on a period that had something in it.
func TestAScriptIsToldItsTicksPeriod(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "30 8 * * 1-5", Timezone: "Asia/Tbilisi", Script: `
export default function ({ event, actions }) { actions.log(event.previous + ' to ' + event.due) }`})

	monday, _ := time.Parse(time.RFC3339, "2026-10-26T09:00:00+04:00")
	res, err := r.RunNow(ctx(), a, automation.ManualRun{DryRun: true, At: monday})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Outcomes[0].Logs; got != "2026-10-23T04:30:00Z to 2026-10-26T04:30:00Z" {
		t.Errorf("as of Monday the script was told %q", got)
	}

	if _, err := r.RunNow(ctx(), a, automation.ManualRun{DryRun: true, At: time.Now().Add(time.Hour)}); err == nil ||
		!strings.Contains(err.Error(), "has passed") {
		t.Errorf("a tick as of the future = %v", err)
	}
	onEvents := register(t, dana, automation.Input{Script: `export default function () {}`})
	if _, err := r.RunNow(ctx(), onEvents, automation.ManualRun{DryRun: true, At: monday, AllInScope: true}); err == nil {
		t.Error("an automation on events was run as of a time")
	}
}

// A report on CoDNA's own pages takes the period's pages by comparing times
// as text, which holds because every time a script sees is UTC.
func TestAReportTakesThePagesOfItsPeriod(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	const daily = "0 9 * * *"
	due, previous, _ := automation.Window(daily, "Asia/Tbilisi", time.Now())
	page := func(slug string, created, updated time.Time) {
		d, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Path: "decisions", Slug: slug, Title: slug, Content: "# " + slug + "\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool().Exec(ctx(), `UPDATE documents SET created_at = $2, updated_at = $3 WHERE id = $1`, d.ID, created, updated); err != nil {
			t.Fatal(err)
		}
	}
	page("new-in-period", due.Add(-time.Hour), due.Add(-time.Hour))
	page("changed-in-period", previous.Add(-48*time.Hour), previous.Add(time.Hour))
	page("before-period", previous.Add(-48*time.Hour), previous.Add(-time.Hour))
	page("after-period", due.Add(time.Minute), due.Add(time.Minute))

	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: daily, Timezone: "Asia/Tbilisi", Script: `
export default function ({ event, codna, actions }) {
  const pages = codna.find({ space: 'wiki', pathPrefix: 'decisions', updatedAfter: event.previous, limit: 19 })
    .filter((p) => p.updatedAt < event.due)
  actions.log(pages.map((p) => p.title + (p.createdAt >= event.previous ? ' new' : ' changed')).sort().join(', '))
}`})
	res, err := r.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Outcomes[0].Logs; got != "changed-in-period changed, new-in-period new" {
		t.Errorf("the period's pages = %q", got)
	}
}
