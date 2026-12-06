package gap_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st      *store.Store
	docs    *document.Service
	shares  *sharing.Service
	authSvc *auth.Service
	svc     *gap.Service
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "gap")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping gap tests: %v\n", err)
		os.Exit(m.Run())
	}
	st = s
	docs = document.New(s)
	shares = sharing.New(s)
	authSvc = auth.New(s)
	svc = gap.New(s, docs)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

// asTool is a call made by a person's AI tool over MCP.
func asTool(tool string) context.Context {
	return domain.WithVia(context.Background(), domain.ViaTool(tool))
}

func reset(t *testing.T) {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(context.Background(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := authSvc.ActorByID(context.Background(), u.ID)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return a
}

func page(t *testing.T, a domain.Actor, path, title string) document.Document {
	t.Helper()
	d, err := docs.Create(context.Background(), a, document.CreateInput{
		Space: domain.SpaceWiki, Path: path, Title: title, Content: "# " + title + "\n",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return d
}

func share(t *testing.T, owner domain.Actor, d document.Document, who string) {
	t.Helper()
	if _, err := shares.Share(context.Background(), owner, sharing.ShareRequest{
		DocumentRefs: []string{d.ID.String()}, Recipient: who, Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatalf("share: %v", err)
	}
}

// Only the readers of a gap's folder see it, the reporter among them; a
// topic reported again in the same folder is the same gap, a person and a
// tool counting once a day; nobody is named.
func TestOnlyTheFoldersReadersSeeAGap(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	levan := person(t, "levan")
	nino := person(t, "nino")
	billing := page(t, dana, "billing", "Plans")
	page(t, dana, "hr", "Pay bands")
	share(t, dana, billing, levan.Email)

	// Levan's Claude reports a gap in billing, twice; then in other words.
	for range 2 {
		if _, err := svc.Report(asTool("Claude"), levan, gap.ReportInput{Folder: "wiki:billing", Topic: "Refunds for annual plans cancelled mid-year"}); err != nil {
			t.Fatalf("report: %v", err)
		}
	}
	r, err := svc.Report(asTool("ChatGPT"), dana, gap.ReportInput{Folder: "billing/", Topic: "  refunds for annual plans   cancelled mid-year? "})
	if err != nil {
		t.Fatalf("report again: %v", err)
	}
	if r.New || r.Reports != 2 || r.People != 2 || strings.Join(r.Tools, ",") != "ChatGPT,Claude" {
		t.Fatalf("the same topic was not one gap: %+v", r)
	}

	// Levan cannot report into a folder he reads nothing in.
	if _, err := svc.Report(asTool("Claude"), levan, gap.ReportInput{Folder: "wiki:hr", Topic: "Pay bands for 2027"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("reported into a folder he cannot read: %v", err)
	}

	for who, want := range map[string]int{"dana": 1, "levan": 1, "nino": 0} {
		a := map[string]domain.Actor{"dana": dana, "levan": levan, "nino": nino}[who]
		list, err := svc.List(context.Background(), a, gap.ListFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != want {
			t.Fatalf("%s sees %d gaps, want %d", who, len(list), want)
		}
	}
	if list, _ := svc.List(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), gap.ListFilter{}); len(list) != 0 {
		t.Fatalf("management sees gaps: %v", list)
	}

	// The web pages, a script with no tool, and management report nothing.
	if _, err := svc.Report(context.Background(), dana, gap.ReportInput{Folder: "wiki:billing", Topic: "x"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a gap came from outside MCP: %v", err)
	}
	for _, bad := range []gap.ReportInput{
		{Folder: "wiki:", Topic: "x"},
		{Folder: "output:reports", Topic: "x"},
		{Folder: "wiki:billing", Topic: "   "},
		{Folder: "wiki:billing", Topic: strings.Repeat("x", gap.MaxTopicChars+1)},
	} {
		if _, err := svc.Report(asTool("Claude"), dana, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("%+v: got %v, want invalid", bad, err)
		}
	}

	var actors int
	if err := st.Pool().QueryRow(context.Background(),
		"SELECT count(*) FROM events WHERE event_type = $1 AND actor_id IS NULL", gap.EventReported).Scan(&actors); err != nil || actors != 3 {
		t.Fatalf("gap.reported events with no actor = %d (%v), want 3", actors, err)
	}
}

// A page only its maker can read does not make them a reader of a folder
// other people keep pages in: putting one there shows them nothing of what
// colleagues' tools failed to find, and lets them close nothing. Their own
// folder, and a page of theirs that is shared, still count.
func TestAPrivatePageDoesNotMakeAReaderOfSomeoneElsesFolder(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	levan := person(t, "levan")
	sam := person(t, "sam")
	plans := page(t, dana, "billing", "Plans")
	share(t, dana, plans, levan.Email)
	r, err := svc.Report(asTool("Claude"), levan, gap.ReportInput{Folder: "wiki:billing", Topic: "Refunds for annual plans"})
	if err != nil {
		t.Fatalf("report: %v", err)
	}

	sees := func(a domain.Actor, folder string) int {
		t.Helper()
		list, err := svc.List(context.Background(), a, gap.ListFilter{Folder: folder})
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}

	// Sam puts a page of his own in billing, and one beneath it.
	page(t, sam, "billing", "Sam's notes")
	planted := page(t, sam, "billing/drafts", "More notes")
	if n := sees(sam, ""); n != 0 {
		t.Fatalf("a private page showed Sam %d gaps", n)
	}
	if _, err := svc.Get(context.Background(), sam, r.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Sam read the gap: %v", err)
	}
	if _, err := svc.Close(context.Background(), sam, r.ID, gap.CloseInput{Dismiss: "not ours"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Sam closed the gap: %v", err)
	}
	if _, err := svc.Report(asTool("Claude"), sam, gap.ReportInput{Folder: "wiki:billing", Topic: "Refunds for annual plans"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Sam reported into it: %v", err)
	}
	if n := sees(dana, ""); n != 1 {
		t.Fatalf("Dana, whose shared page is there, sees %d gaps", n)
	}

	// A folder that holds only his own pages is his: his tool's gaps there
	// are his to see.
	page(t, sam, "sam-only", "Scratch")
	if _, err := svc.Report(asTool("Claude"), sam, gap.ReportInput{Folder: "wiki:sam-only", Topic: "Where the scratch notes go"}); err != nil {
		t.Fatalf("report into his own folder: %v", err)
	}
	if n := sees(sam, "wiki:sam-only"); n != 1 {
		t.Fatalf("Sam sees %d gaps in his own folder", n)
	}

	// Sharing the page he put in billing makes it a page others read too.
	share(t, sam, planted, dana.Email)
	if n := sees(sam, "wiki:billing"); n != 1 {
		t.Fatalf("with a shared page there Sam sees %d gaps", n)
	}
	// And a page Dana shares with him does, without one of his own.
	nino := person(t, "nino")
	if n := sees(nino, ""); n != 0 {
		t.Fatalf("Nino sees %d gaps", n)
	}
	share(t, dana, plans, nino.Email)
	if n := sees(nino, ""); n != 1 {
		t.Fatalf("Nino, shared with, sees %d gaps", n)
	}
}

// A gap is answered by a wiki page, or dismissed by a person; a later
// report opens it again.
func TestClosingAndReopeningAGap(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	plans := page(t, dana, "billing", "Plans")
	refunds := page(t, dana, "billing", "Refunds")
	out, err := docs.Create(context.Background(), dana, document.CreateInput{Space: domain.SpaceOutput, Title: "Draft", Content: "# Draft\n"})
	if err != nil {
		t.Fatal(err)
	}
	_ = plans
	r, err := svc.Report(asTool("Claude"), dana, gap.ReportInput{Folder: "wiki:billing", Topic: "Refunds for annual plans"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Close(context.Background(), dana, r.ID, gap.CloseInput{Answer: out.Address.String()}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("answered by an output page: %v", err)
	}
	g, err := svc.Close(context.Background(), dana, r.ID, gap.CloseInput{Answer: refunds.Address.String()})
	if err != nil {
		t.Fatal(err)
	}
	if g.Status != gap.Answered || g.Answer == nil || g.Answer.ID != refunds.ID || g.ClosedBy != "dana" {
		t.Fatalf("answered = %+v", g)
	}
	again, err := svc.Report(asTool("Claude"), dana, gap.ReportInput{Folder: "wiki:billing", Topic: "refunds for annual plans."})
	if err != nil {
		t.Fatal(err)
	}
	if !again.Reopened || again.Status != gap.Open || again.Answer != nil {
		t.Fatalf("not reopened: %+v", again)
	}
	g, err = svc.Close(context.Background(), dana, r.ID, gap.CloseInput{Dismiss: "Refunds are decided case by case."})
	if err != nil || g.Status != gap.Dismissed || g.Reason != "Refunds are decided case by case." {
		t.Fatalf("dismissed = %+v, %v", g, err)
	}
	if list, _ := svc.List(context.Background(), dana, gap.ListFilter{Status: gap.Open}); len(list) != 0 {
		t.Fatalf("a dismissed gap is listed as open")
	}
}

func TestParseFolderAndTopicKey(t *testing.T) {
	for in, want := range map[string]string{"wiki:ops/runbooks": "ops/runbooks", "ops/runbooks/": "ops/runbooks", " /ops ": "ops"} {
		f, err := gap.ParseFolder(in)
		if err != nil || f.Path != want || f.Space != domain.SpaceWiki {
			t.Fatalf("%q: %+v %v", in, f, err)
		}
	}
	if gap.TopicKey("  Refunds  for Annual plans?! ") != "refunds for annual plans" {
		t.Fatalf("topic key = %q", gap.TopicKey("  Refunds  for Annual plans?! "))
	}
}
