package usage_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
	"github.com/Co-DNA/codna/internal/usage"
)

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "usage")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping usage tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

var management = domain.Management(domain.AuthToken, uuid.New())

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	svc := auth.New(st)
	u, err := svc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil), name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func reset(t *testing.T) {
	t.Helper()
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatal(err)
	}
}

// One person working this week through the web app and an agent, one whose
// agent worked last week, and one who has never done anything: the weeks,
// the last seven days and the people each say so, and say it in counts.
func TestTheReportCountsWeeksAndPeople(t *testing.T) {
	reset(t)
	ana, ben := person(t, "Ana"), person(t, "Ben")
	person(t, "Cai")

	now := time.Now().UTC()
	at := now
	svc := usage.New(st, nil).WithClock(func() time.Time { return at })

	svc.SignedIn(ctx(), ana.ID)
	svc.UsedWeb(ctx(), ana.ID)
	svc.UsedWeb(ctx(), ana.ID)
	svc.CalledTool(ctx(), ana.ID, "search", usage.OK)
	svc.CalledTool(ctx(), ana.ID, "search", usage.OK)
	svc.CalledTool(ctx(), ana.ID, "get_document", usage.Refused)

	docs := document.New(st)
	doc, err := docs.Create(ctx(), ana, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Quarterly secrets", Content: "first",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"second", "third"} {
		if _, err := docs.Update(ctx(), ana, doc.ID.String(), document.UpdateInput{Content: &body}); err != nil {
			t.Fatal(err)
		}
	}

	// A week ago to the day: last calendar week, and not the last seven days.
	at = now.AddDate(0, 0, -7)
	svc.CalledTool(ctx(), ben.ID, "whoami", usage.OK)
	at = now

	report, err := svc.Report(ctx(), management, 2)
	if err != nil {
		t.Fatal(err)
	}

	if len(report.Weeks) != 2 {
		t.Fatalf("%d weeks, want 2", len(report.Weeks))
	}
	this, last := report.Weeks[1], report.Weeks[0]
	if this.Start.Weekday() != time.Monday || this.Start.After(now) || now.Sub(this.Start) >= 7*24*time.Hour {
		t.Errorf("this week starts %v, want the Monday before %v", this.Start, now)
	}
	if !last.Start.Equal(this.Start.AddDate(0, 0, -7)) {
		t.Errorf("last week starts %v, want a week before %v", last.Start, this.Start)
	}

	if want := (usage.PeopleCounts{Active: 1, Writing: 1, OnWeb: 1, WithAgents: 1}); this.People != want {
		t.Errorf("this week's people = %+v, want %+v", this.People, want)
	}
	if this.SignIns != 1 {
		t.Errorf("this week's sign-ins = %d, want 1", this.SignIns)
	}
	if got, want := this.Pages[domain.SpaceWiki], (usage.Pages{Created: 1, Edited: 1, Edits: 2, Written: 1}); got != want {
		t.Errorf("this week's wiki pages = %+v, want %+v", got, want)
	}
	if got := this.Pages[domain.SpaceRaw]; got != (usage.Pages{}) {
		t.Errorf("raw = %+v, want nothing written there", got)
	}
	if want := []usage.ToolCalls{{Tool: "search", OK: 2}, {Tool: "get_document", Refused: 1}}; fmt.Sprint(this.Tools) != fmt.Sprint(want) {
		t.Errorf("this week's tools = %+v, want %+v", this.Tools, want)
	}

	if want := (usage.PeopleCounts{Active: 1, WithAgents: 1}); last.People != want {
		t.Errorf("last week's people = %+v, want %+v", last.People, want)
	}
	if want := []usage.ToolCalls{{Tool: "whoami", OK: 1}}; fmt.Sprint(last.Tools) != fmt.Sprint(want) {
		t.Errorf("last week's tools = %+v, want %+v", last.Tools, want)
	}

	if report.Recent.People.Active != 1 || len(report.Recent.Tools) != 2 {
		t.Errorf("the last seven days = %+v, want Ana alone", report.Recent)
	}

	if len(report.People) != 3 {
		t.Fatalf("%d people, want 3", len(report.People))
	}
	first, second, third := report.People[0], report.People[1], report.People[2]
	if first.Name != "Ana" || second.Name != "Ben" || third.Name != "Cai" {
		t.Fatalf("people in the order %s, %s, %s; want the most recently active first", first.Name, second.Name, third.Name)
	}
	if first.SignIns != 1 || first.WebDays != 1 || first.PagesCreated != 1 || first.PagesEdited != 1 || first.Edits != 2 ||
		first.PagesWritten != 1 || first.ToolTotal() != 3 {
		t.Errorf("Ana = %+v", first)
	}
	if first.LastActiveAt == nil || now.Sub(*first.LastActiveAt) > time.Minute {
		t.Errorf("Ana was last active %v, want just now", first.LastActiveAt)
	}
	if second.LastActiveAt == nil || second.ToolTotal() != 1 || second.PagesCreated != 0 {
		t.Errorf("Ben = %+v", second)
	}
	if third.LastActiveAt != nil || third.ToolTotal() != 0 || !third.Active {
		t.Errorf("Cai = %+v, want never seen", third)
	}

	if report.CountedSince == nil {
		t.Error("the report does not say when counting began")
	}
}

// Running the instance is management's; nobody else reads how it is used.
func TestOnlyManagementReadsTheReport(t *testing.T) {
	reset(t)
	ana := person(t, "Ana")
	svc := usage.New(st, nil)

	if _, err := svc.Report(ctx(), ana, 4); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person read the report: %v", err)
	}
	for _, weeks := range []int{0, usage.MaxWeeks + 1} {
		if _, err := svc.Report(ctx(), management, weeks); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%d weeks: %v, want invalid", weeks, err)
		}
	}
	var none *usage.Service
	none.SignedIn(ctx(), ana.ID)
	none.UsedWeb(ctx(), ana.ID)
	none.CalledTool(ctx(), ana.ID, "search", usage.OK)
	if _, err := none.Report(ctx(), management, 4); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a server that counts nothing answered: %v", err)
	}
}

// The web app asks for nearly everything it shows; a person is counted at
// most once an hour, and the count is the hours they were seen.
func TestWebUseIsCountedOnceAnHour(t *testing.T) {
	reset(t)
	ana := person(t, "Ana")
	at := time.Date(2026, 10, 14, 9, 5, 0, 0, time.UTC)
	svc := usage.New(st, nil).WithClock(func() time.Time { return at })

	for range 5 {
		svc.UsedWeb(ctx(), ana.ID)
	}
	at = at.Add(40 * time.Minute) // 09:45, the same hour
	svc.UsedWeb(ctx(), ana.ID)
	at = at.Add(30 * time.Minute) // 10:15
	svc.UsedWeb(ctx(), ana.ID)

	var hours int64
	var last time.Time
	if err := st.Pool().QueryRow(ctx(),
		`SELECT count, last_at FROM usage_daily WHERE user_id = $1 AND activity = 'web'`, ana.ID).Scan(&hours, &last); err != nil {
		t.Fatal(err)
	}
	if hours != 2 {
		t.Errorf("counted %d hours, want 2", hours)
	}
	if !last.Equal(at) {
		t.Errorf("last seen %v, want %v", last, at)
	}
}

// Whether a person's agent works is the last tool call it made for them, of
// any outcome; someone else's calls are not theirs.
func TestLastAgentCallIsThePersonsOwn(t *testing.T) {
	reset(t)
	ana, ben := person(t, "Ana"), person(t, "Ben")
	at := time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC)
	svc := usage.New(st, nil).WithClock(func() time.Time { return at })

	if last, err := svc.LastAgentCall(ctx(), ana.ID); err != nil || last != nil {
		t.Fatalf("before any call: %v, %v; want none", last, err)
	}
	svc.UsedWeb(ctx(), ana.ID)
	svc.SignedIn(ctx(), ana.ID)
	if last, _ := svc.LastAgentCall(ctx(), ana.ID); last != nil {
		t.Errorf("the web and a sign-in read as an agent call: %v", last)
	}

	svc.CalledTool(ctx(), ana.ID, "whoami", usage.OK)
	at = at.Add(26 * time.Hour)
	svc.CalledTool(ctx(), ana.ID, "share_document", usage.Refused)
	last, err := svc.LastAgentCall(ctx(), ana.ID)
	if err != nil || last == nil || !last.Equal(at) {
		t.Errorf("after a refused call the next day: %v, %v; want %v", last, err, at)
	}
	if last, _ := svc.LastAgentCall(ctx(), ben.ID); last != nil {
		t.Errorf("Ben has Ana's call: %v", last)
	}

	var none *usage.Service
	if last, err := none.LastAgentCall(ctx(), ana.ID); last != nil || err != nil {
		t.Errorf("a server that counts nothing: %v, %v", last, err)
	}
}

// Questions put to people (adr/0045) are counted by week, by how they ended,
// with how quickly they were answered, and who asked and answered the most.
func TestTheReportCountsQuestions(t *testing.T) {
	reset(t)
	ana, ben := person(t, "Ana"), person(t, "Ben")
	ben.Via = domain.AuthSession
	qs := question.New(st)
	in := func() question.Input {
		return question.Input{To: []string{"ben@codna.test"}, Text: "Send it?", Answers: []question.Option{{Label: "Yes"}, {Label: "No"}}}
	}
	for i := 0; i < 3; i++ {
		q, err := qs.Put(ctx(), ana, in(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			if _, err := qs.Answer(ctx(), ben, q.ID, question.AnswerInput{Answer: "Yes"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	report, err := usage.New(st, nil).Report(ctx(), management, 2)
	if err != nil {
		t.Fatal(err)
	}
	week := report.Weeks[1].Questions
	if week.Put != 3 || week.Answered != 2 || week.Expired != 0 || week.MedianAnswerSeconds == nil {
		t.Errorf("this week = %+v", week)
	}
	if report.Recent.Questions.Put != 3 || report.Weeks[0].Questions.Put != 0 {
		t.Errorf("recent %+v, last week %+v", report.Recent.Questions, report.Weeks[0].Questions)
	}
	if len(report.Askers) != 1 || !strings.EqualFold(report.Askers[0].Email, "ana@codna.test") || report.Askers[0].Count != 3 {
		t.Errorf("askers = %+v", report.Askers)
	}
	if len(report.Answerers) != 1 || !strings.EqualFold(report.Answerers[0].Email, "ben@codna.test") || report.Answerers[0].Count != 2 || report.Answerers[0].MedianSeconds == nil {
		t.Errorf("answerers = %+v", report.Answerers)
	}
}
