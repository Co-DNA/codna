package check_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/notify"
	"github.com/Co-DNA/codna/internal/people"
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
	svc     *check.Service
	clock   = &fakeClock{t: time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)}
)

// fakeClock is the service's clock: moved on to see a check run out.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "check")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping check tests: %v\n", err)
		os.Exit(m.Run())
	}
	st = s
	docs = document.New(s)
	shares = sharing.New(s)
	authSvc = auth.New(s)
	svc = check.New(s, docs, check.WithClock(clock.now))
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
	// Marks are ordered by seq and dated by the database; the service's
	// clock is what decides whether a check has run out.
	clock.set(time.Now().UTC())
}

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := authSvc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return a
}

func agent(t *testing.T, responsible domain.Actor) domain.Actor {
	t.Helper()
	a, err := people.New(st, people.WithAgentIssuer("https://idp.test")).CreateAgent(ctx(),
		domain.Management(domain.AuthCLI, uuid.Nil), people.AgentInput{
			Slug: "docs-bot", Name: "Docs Bot", Subject: "svc-docs", Responsible: []string{responsible.Email},
		})
	if err != nil {
		t.Fatalf("make agent: %v", err)
	}
	return domain.Actor{ID: a.ID, Name: a.Name, Kind: domain.KindAgent, Via: domain.AuthOIDC}
}

var pages int

func page(t *testing.T, a domain.Actor, space domain.Space) document.Document {
	t.Helper()
	pages++
	title := fmt.Sprintf("Deploy runbook %d", pages)
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: space, Path: "ops", Title: title, Content: "# " + title + "\n\nRun deploy.sh.\n",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return d
}

func share(t *testing.T, owner domain.Actor, d document.Document, who string, perm domain.Permission) {
	t.Helper()
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{d.ID.String()}, Recipient: who, Permission: perm,
	}); err != nil {
		t.Fatalf("share: %v", err)
	}
}

func mark(t *testing.T, a domain.Actor, d document.Document, in check.Input) check.Check {
	t.Helper()
	c, _, err := svc.Mark(ctx(), a, d.ID.String(), in)
	if err != nil {
		t.Fatalf("mark %s as %s: %v", d.Address, in.State, err)
	}
	return c
}

func told(t *testing.T, a domain.Actor, kind string) []notify.Notification {
	t.Helper()
	list, err := notify.NewService(st, docs).Notifications(ctx(), a, 50)
	if err != nil {
		t.Fatalf("notifications: %v", err)
	}
	var out []notify.Notification
	for _, n := range list {
		if n.Type == kind {
			out = append(out, n)
		}
	}
	return out
}

// sqlState is where a page stands as codna_check_state says it.
func sqlState(t *testing.T, d document.Document, at time.Time) string {
	t.Helper()
	s, err := st.DocumentCheckState(ctx(), sqlcgen.DocumentCheckStateParams{DocumentID: d.ID, At: at})
	if err != nil {
		t.Fatalf("codna_check_state: %v", err)
	}
	return s
}

// events is the document.checked events for a page, oldest first.
func events(t *testing.T, d document.Document) []map[string]any {
	t.Helper()
	rows, err := st.Pool().Query(ctx(),
		"SELECT payload FROM events WHERE event_type = $1 AND document_id = $2 ORDER BY created_at, id",
		check.EventChecked, d.ID)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatalf("scan: %v", err)
		}
		var p struct {
			Check map[string]any `json:"check"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatalf("payload: %v", err)
		}
		out = append(out, p.Check)
	}
	return out
}

// TestWhereAPageStands walks one page through every mark, and holds the Go
// and the SQL to the same answer at each step.
func TestWhereAPageStands(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	levan := person(t, "levan")
	d := page(t, dana, domain.SpaceWiki)
	share(t, dana, d, levan.Email, domain.PermissionRead)

	agree := func(want check.State) {
		t.Helper()
		c, err := svc.Of(ctx(), d)
		if err != nil {
			t.Fatal(err)
		}
		if c.State != want {
			t.Fatalf("Go says %s, want %s", c.State, want)
		}
		if got := sqlState(t, d, clock.now()); got != string(want) {
			t.Fatalf("SQL says %s, want %s", got, want)
		}
	}

	agree(check.Unchecked)
	c := mark(t, dana, d, check.Input{State: check.Checked, Until: "30d"})
	if c.State != check.Checked || c.Base == nil || c.Base.Until == nil || c.Base.By.Email != dana.Email {
		t.Fatalf("checked: %+v", c)
	}
	agree(check.Checked)

	mark(t, levan, d, check.Input{State: check.Outdated, Reason: "The deploy now goes through hosting/deploy.sh."})
	agree(check.Outdated)

	// Levan takes his own mark off: back to Dana's check.
	c = mark(t, levan, d, check.Input{State: check.Unchecked})
	if c.State != check.Checked || c.Base.By.Email != dana.Email {
		t.Fatalf("after taking the mark off: %+v", c)
	}
	agree(check.Checked)

	// A month on, the check has run out.
	clock.set(clock.now().Add(31 * 24 * time.Hour))
	agree(check.Expired)

	// Marked outdated over an expired check, then checked again.
	mark(t, levan, d, check.Input{State: check.Outdated, Reason: "Still names the old host."})
	agree(check.Outdated)
	mark(t, dana, d, check.Input{State: check.Checked, Until: "none"})
	agree(check.Checked)

	// Dana takes the check off.
	mark(t, dana, d, check.Input{State: check.Unchecked})
	agree(check.Unchecked)
	if _, _, err := svc.Mark(ctx(), dana, d.ID.String(), check.Input{State: check.Unchecked}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("took a mark off a page with none: %v", err)
	}

	_, marks, _, err := svc.History(ctx(), levan, d.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	kinds := make([]string, len(marks))
	for i, m := range marks {
		kinds[i] = m.Kind
	}
	if got := strings.Join(kinds, ","); got != "unchecked,checked,outdated,cleared,outdated,checked" {
		t.Fatalf("history, newest first: %s", got)
	}
}

func TestWhoMayMark(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	levan := person(t, "levan")
	nino := person(t, "nino")
	editor := person(t, "ana")
	d := page(t, dana, domain.SpaceWiki)
	share(t, dana, d, levan.Email, domain.PermissionRead)
	share(t, dana, d, nino.Email, domain.PermissionRead)
	share(t, dana, d, editor.Email, domain.PermissionWrite)
	bot := agent(t, dana)
	// An agent is given pages to read, never to edit.
	share(t, dana, d, "agent:docs-bot", domain.PermissionRead)

	denied := func(a domain.Actor, in check.Input, why string) {
		t.Helper()
		if _, _, err := svc.Mark(ctx(), a, d.ID.String(), in); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s: got %v, want refused", why, err)
		}
	}

	denied(levan, check.Input{State: check.Checked}, "a reader checked the page")
	denied(bot, check.Input{State: check.Checked}, "an agent checked the page")
	// Management never reaches a page's content, so cannot mark it either.
	if _, _, err := svc.Mark(ctx(), domain.Management(domain.AuthCLI, uuid.Nil), d.ID.String(),
		check.Input{State: check.Outdated, Reason: "x"}); err == nil {
		t.Fatal("management marked a page")
	}

	// An editor other than the owner checks it.
	mark(t, editor, d, check.Input{State: check.Checked})

	// The agent may mark it outdated, and take only its own mark off.
	mark(t, bot, d, check.Input{State: check.Outdated, Reason: "The command in step 2 fails."})
	denied(nino, check.Input{State: check.Unchecked}, "a reader took someone else's mark off")
	mark(t, bot, d, check.Input{State: check.Unchecked})

	// A reader's mark, taken off by an editor.
	mark(t, nino, d, check.Input{State: check.Outdated, Reason: "Wrong port."})
	c := mark(t, editor, d, check.Input{State: check.Unchecked})
	if c.State != check.Checked {
		t.Fatalf("the editor's taking the mark off left %s", c.State)
	}
	// Taking the check itself off is for people who can edit.
	denied(nino, check.Input{State: check.Unchecked}, "a reader took the check off")
	denied(bot, check.Input{State: check.Unchecked}, "an agent took the check off")

	// Only wiki pages.
	out := page(t, dana, domain.SpaceOutput)
	if _, _, err := svc.Mark(ctx(), dana, out.ID.String(), check.Input{State: check.Checked}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("checked an output page: %v", err)
	}

	// A reason, and only where it belongs.
	for _, in := range []check.Input{
		{State: check.Outdated},
		{State: check.Outdated, Reason: "   "},
		{State: check.Outdated, Reason: strings.Repeat("x", check.MaxReasonBytes+1)},
		{State: check.Outdated, Reason: "x", Until: "30d"},
		{State: check.Checked, Reason: "looked fine"},
		{State: "verified"},
	} {
		if _, _, err := svc.Mark(ctx(), dana, d.ID.String(), in); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%+v: got %v, want invalid", in, err)
		}
	}
}

func TestOutdatedTellsOwnerAndChecker(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	ana := person(t, "ana")
	levan := person(t, "levan")
	d := page(t, dana, domain.SpaceWiki)
	share(t, dana, d, ana.Email, domain.PermissionWrite)
	share(t, dana, d, levan.Email, domain.PermissionRead)

	mark(t, ana, d, check.Input{State: check.Checked})
	mark(t, levan, d, check.Input{State: check.Outdated, Reason: "Step 3 names the old host."})

	for _, who := range []domain.Actor{dana, ana} {
		got := told(t, who, check.NotifyOutdated)
		if len(got) != 1 {
			t.Fatalf("%s was told %d times", who.Name, len(got))
		}
		if got[0].Payload["reason"] != "Step 3 names the old host." || got[0].Payload["by_name"] != "levan" {
			t.Fatalf("notice: %v", got[0].Payload)
		}
	}
	if got := told(t, levan, check.NotifyOutdated); len(got) != 0 {
		t.Fatalf("levan was told of his own mark")
	}

	// The owner marking their own page outdated tells the checker only.
	mark(t, dana, d, check.Input{State: check.Outdated, Reason: "Moving to the new host."})
	if got := told(t, dana, check.NotifyOutdated); len(got) != 1 {
		t.Fatalf("dana was told of her own mark: %d", len(got))
	}
	if got := told(t, ana, check.NotifyOutdated); len(got) != 2 {
		t.Fatalf("ana was told %d times", len(got))
	}

	evs := events(t, d)
	if len(evs) != 3 {
		t.Fatalf("%d events, want 3", len(evs))
	}
	last := evs[2]
	if last["state"] != "outdated" || last["was"] != "outdated" {
		t.Fatalf("event: %v", last)
	}
	if m := last["mark"].(map[string]any); m["kind"] != "outdated" || m["reason"] != "Moving to the new host." {
		t.Fatalf("event mark: %v", m)
	}
}

func TestSweepTellsOnceWhenACheckRunsOut(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	ana := person(t, "ana")
	d := page(t, dana, domain.SpaceWiki)
	share(t, dana, d, ana.Email, domain.PermissionWrite)
	quiet := page(t, dana, domain.SpaceWiki)
	flagged := page(t, dana, domain.SpaceWiki)
	share(t, dana, flagged, ana.Email, domain.PermissionRead)

	start := clock.now()
	mark(t, ana, d, check.Input{State: check.Checked, Until: "1d"})
	mark(t, dana, quiet, check.Input{State: check.Checked, Until: "none"})
	mark(t, dana, flagged, check.Input{State: check.Checked, Until: "1d"})
	mark(t, ana, flagged, check.Input{State: check.Outdated, Reason: "Wrong."})

	// Before it runs out: nothing to do.
	if n, err := svc.Sweep(ctx(), start.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("early sweep: %d, %v", n, err)
	}

	later := start.Add(49 * time.Hour)
	clock.set(later)
	n, err := svc.Sweep(ctx(), later)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("handled %d checks, want 2 (the expired one and the flagged one)", n)
	}
	for _, who := range []domain.Actor{dana, ana} {
		got := told(t, who, check.NotifyExpired)
		if len(got) != 1 {
			t.Fatalf("%s was told %d times of the check running out", who.Name, len(got))
		}
		if got[0].Payload["checked_by_name"] != "ana" {
			t.Fatalf("notice: %v", got[0].Payload)
		}
	}
	evs := events(t, d)
	last := evs[len(evs)-1]
	if last["state"] != "expired" || last["was"] != "checked" || last["mark"].(map[string]any)["kind"] != "expired" {
		t.Fatalf("event: %v", last)
	}
	// The flagged page's people were told when it was marked, not again.
	if got := len(events(t, flagged)); got != 2 {
		t.Fatalf("the flagged page has %d events, want 2", got)
	}

	if n, err := svc.Sweep(ctx(), later.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("second sweep: %d, %v", n, err)
	}

	// Checked again, it runs out again, and is told again.
	mark(t, ana, d, check.Input{State: check.Checked, Until: "1d"})
	clock.set(later.Add(49 * time.Hour))
	if n, err := svc.Sweep(ctx(), clock.now()); err != nil || n != 1 {
		t.Fatalf("sweep after checking again: %d, %v", n, err)
	}
	if got := told(t, ana, check.NotifyExpired); len(got) != 2 {
		t.Fatalf("ana was told %d times", len(got))
	}
}

func TestChangedSinceAndHeaderLine(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	d := page(t, dana, domain.SpaceWiki)
	if line := check.Line(check.Check{State: check.Unchecked}, d.Version); line != "" {
		t.Fatalf("an unchecked page has a line: %q", line)
	}
	c := mark(t, dana, d, check.Input{State: check.Checked, Until: "2027-02-26"})
	if c.ChangedSince(d.Version) {
		t.Fatal("changed since, at the same version")
	}
	res, err := docs.Edit(ctx(), dana, d.ID.String(), document.EditInput{
		Edits: []markdown.Edit{{Op: markdown.OpReplace, Old: "Run deploy.sh.", New: "Run hosting/deploy.sh."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	edited := res.Document
	c, err = svc.Of(ctx(), edited)
	if err != nil {
		t.Fatal(err)
	}
	if c.State != check.Checked || !c.ChangedSince(edited.Version) {
		t.Fatalf("an edit took the check off, or was not seen: %+v", c)
	}
	line := check.Line(c, edited.Version)
	want := fmt.Sprintf("check: checked by dana <dana@codna.test>, %s, until 2027-02-26, at version %d (now %d)\n",
		c.Base.At.UTC().Format("2006-01-02"), d.Version, edited.Version)
	if line != want {
		t.Fatalf("line:\n got %q\nwant %q", line, want)
	}
}

func TestListFilter(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	checked := page(t, dana, domain.SpaceWiki)
	outdated := page(t, dana, domain.SpaceWiki)
	page(t, dana, domain.SpaceWiki)
	mark(t, dana, checked, check.Input{State: check.Checked})
	mark(t, dana, outdated, check.Input{State: check.Outdated, Reason: "Old."})

	for state, want := range map[string]int{"checked": 1, "outdated": 1, "unchecked": 1, "expired": 0} {
		got, err := docs.List(ctx(), dana, document.ListFilter{Check: state})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != want {
			t.Fatalf("%s: %d pages, want %d", state, len(got), want)
		}
	}
	if _, err := docs.List(ctx(), dana, document.ListFilter{Check: "verified"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an unknown check filtered: %v", err)
	}
}

func TestParseUntil(t *testing.T) {
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	cases := map[string]string{
		"":           "2027-02-27T09:00:00Z",
		"30d":        "2026-12-29T09:00:00Z",
		"180 days":   "2027-05-28T09:00:00Z",
		"90":         "2027-02-27T09:00:00Z",
		"2027-02-26": "2027-02-26T23:59:59Z",
		"none":       "",
		"No end":     "",
	}
	for in, want := range cases {
		got, err := check.ParseUntil(in, now, time.UTC)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		switch {
		case want == "" && got != nil:
			t.Fatalf("%q: until %s, want no end", in, got)
		case want != "" && (got == nil || got.Format(time.RFC3339) != want):
			t.Fatalf("%q: until %v, want %s", in, got, want)
		}
	}
	for _, bad := range []string{"2026-11-29", "0d", "-3d", "3y", "2029-01-01", "tomorrow"} {
		if _, err := check.ParseUntil(bad, now, time.UTC); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%q: got %v, want invalid", bad, err)
		}
	}
}

// A date is a day where the person checking is: a check until 31 May made in
// Tbilisi (+04:00) lasts all of their 31 May, and no longer; one made in New
// York lasts all of theirs. A day the clocks change in is 23 hours long.
func TestParseUntilInTheCheckersZone(t *testing.T) {
	zone := func(name string) *time.Location {
		loc, err := check.Zone(name)
		if err != nil {
			t.Fatalf("zone %s: %v", name, err)
		}
		return loc
	}
	now := time.Date(2026, 11, 29, 21, 0, 0, 0, time.UTC) // 30 Nov, 01:00 in Tbilisi
	cases := []struct{ zone, in, want string }{
		{"Asia/Tbilisi", "2027-05-31", "2027-05-31T19:59:59Z"},
		{"America/New_York", "2027-05-31", "2027-06-01T03:59:59Z"},
		{"Europe/Berlin", "2027-03-28", "2027-03-28T21:59:59Z"},
		{"", "2027-05-31", "2027-05-31T23:59:59Z"},
		{"Asia/Tbilisi", "2026-12-01", "2026-12-01T19:59:59Z"},
		// A number of days is a length of time, wherever it is asked for.
		{"Asia/Tbilisi", "30d", "2026-12-29T21:00:00Z"},
	}
	for _, c := range cases {
		got, err := check.ParseUntil(c.in, now, zone(c.zone))
		if err != nil {
			t.Fatalf("%s in %q: %v", c.in, c.zone, err)
		}
		if got.Format(time.RFC3339) != c.want {
			t.Fatalf("%s in %q: until %s, want %s", c.in, c.zone, got.Format(time.RFC3339), c.want)
		}
	}
	// It is already 30 November in Tbilisi: a check until today is less than
	// a day, and the date said is Tbilisi's, not UTC's 29 November.
	_, err := check.ParseUntil("2026-11-30", now, zone("Asia/Tbilisi"))
	if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "after 2026-11-30") {
		t.Fatalf("until today in Tbilisi: %v", err)
	}
	for _, bad := range []string{"Local", "Mars/Olympus", "+04:00"} {
		if _, err := check.Zone(bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("zone %q: got %v, want invalid", bad, err)
		}
	}
}

// A check until a date shows that date to the person who made it, wherever
// they are, to AI tools and on the page alike, and runs out at the end of
// that day there: Nino in Tbilisi (+04:00) checks a page until 31 May.
func TestACheckUntilADayIsThatDayWhereItWasMade(t *testing.T) {
	reset(t)
	clock.set(time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
	nino := person(t, "nino")
	d := page(t, nino, domain.SpaceWiki)
	mark(t, nino, d, check.Input{State: check.Checked, Until: "2027-05-31", TimeZone: "Asia/Tbilisi"})

	c, err := svc.Of(ctx(), d)
	if err != nil {
		t.Fatal(err)
	}
	b := c.Base
	if b == nil || b.Until == nil || b.Until.UTC().Format(time.RFC3339) != "2027-05-31T19:59:59Z" || b.UntilZone != "Asia/Tbilisi" {
		t.Fatalf("the check as kept: %+v", b)
	}
	if b.UntilDay() != "2027-05-31" || b.UntilInZone().Format(time.RFC3339) != "2027-05-31T23:59:59+04:00" {
		t.Fatalf("the day it runs to: %s (%s)", b.UntilDay(), b.UntilInZone().Format(time.RFC3339))
	}
	if line := check.Line(c, d.Version); !strings.Contains(line, ", until 2027-05-31, ") {
		t.Fatalf("line: %q", line)
	}
	if v := check.ScriptView(c)["checked"].(map[string]any); v["until"] != "2027-05-31T19:59:59Z" || v["until_zone"] != "Asia/Tbilisi" {
		t.Fatalf("a script reads: %v", v)
	}

	// The last second of 31 May in Tbilisi, and the first of 1 June. The
	// page has the one mark so far.
	_, marks, _, err := svc.History(ctx(), nino, d.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	last, next := time.Date(2027, 5, 31, 19, 59, 58, 0, time.UTC), time.Date(2027, 5, 31, 20, 0, 0, 0, time.UTC)
	if got := check.Stand(marks, last).State; got != check.Checked || sqlState(t, d, last) != "checked" {
		t.Fatalf("at the end of 31 May in Tbilisi: %s, sql %s", got, sqlState(t, d, last))
	}
	expired := check.Stand(marks, next)
	if expired.State != check.Expired || sqlState(t, d, next) != "expired" {
		t.Fatalf("on 1 June in Tbilisi: %s, sql %s", expired.State, sqlState(t, d, next))
	}
	if line := check.Line(expired, d.Version); !strings.HasPrefix(line, "check: expired 2027-05-31; ") {
		t.Fatalf("expired line: %q", line)
	}

	// Made without a zone, through the API or MCP, the day is UTC's, and it
	// is said as the same day.
	mark(t, nino, d, check.Input{State: check.Checked, Until: "2027-05-31"})
	c, err = svc.Of(ctx(), d)
	if err != nil {
		t.Fatal(err)
	}
	if c.Base.UntilZone != "" || c.Base.Until.UTC().Format(time.RFC3339) != "2027-05-31T23:59:59Z" || c.Base.UntilDay() != "2027-05-31" {
		t.Fatalf("a check with no zone: %+v", c.Base)
	}

	// A zone is for a check.
	_, _, err = svc.Mark(ctx(), nino, d.ID.String(), check.Input{State: check.Outdated, Reason: "Wrong host.", TimeZone: "Asia/Tbilisi"})
	if !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("outdated with a zone: %v", err)
	}
	_, _, err = svc.Mark(ctx(), nino, d.ID.String(), check.Input{State: check.Checked, Until: "2027-05-31", TimeZone: "Tbilisi"})
	if !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a zone that is not one: %v", err)
	}
}
