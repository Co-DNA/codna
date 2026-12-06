package suggest_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/linkgraph"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st      *store.Store
	docs    *document.Service
	shares  *sharing.Service
	authSvc *auth.Service
	svc     *suggest.Service
	worker  *outbox.Worker
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "suggest")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping suggest tests: %v\n", err)
		// The pure helper tests still run.
		os.Exit(m.Run())
	}
	st = s
	docs = document.New(s)
	shares = sharing.New(s)
	authSvc = auth.New(s)
	svc = suggest.New(s, docs)
	worker = outbox.New(s, []outbox.Consumer{linkgraph.New(s)},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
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
}

// drain runs the link resolver, so edges exist for co-citation and backlinks.
func drain(t *testing.T) {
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

func newActor(t *testing.T, name string) domain.Actor {
	t.Helper()
	return newPerson(t, authSvc, name)
}

func doc(t *testing.T, a domain.Actor, path, title, content string, tags ...string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: domain.SpaceWiki, Path: path, Title: title, Content: content, Tags: tags,
	})
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	return d
}

func titles(cs []suggest.Candidate) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Title)
	}
	return out
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

/* ------------------------------------------------------------ candidates -- */

func TestCandidatesShareTags(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	deploy := doc(t, dana, "ops", "Deploy", "# Deploy\n", "runbook", "deploy")
	doc(t, dana, "ops", "Rollback", "# Rollback\n", "runbook")
	doc(t, dana, "social", "Lunch Menu", "# Lunch\n", "food")

	got, err := svc.Candidates(ctx(), dana, deploy.ID.String(), 10)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	names := titles(got)
	if !contains(names, "Rollback") {
		t.Errorf("a document sharing a tag was not suggested: %v", names)
	}
	if contains(names, "Lunch Menu") {
		t.Errorf("an unrelated document was suggested: %v", names)
	}
}

// Two documents cited together by others are usually related even with no
// vocabulary in common -- the one signal here that needs no tags at all.
func TestCandidatesIncludeCoCitations(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	deploy := doc(t, dana, "ops", "Deploy", "# Deploy\n")
	doc(t, dana, "ops", "Pager Rota", "# Pager Rota\n")
	doc(t, dana, "ops", "Incident Guide", "# Incident Guide\n\n"+
		"Before you [deploy](deploy.md), check the [rota](pager-rota.md).\n")
	drain(t)

	got, err := svc.Candidates(ctx(), dana, deploy.ID.String(), 10)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	var found *suggest.Candidate
	for i := range got {
		if got[i].Title == "Pager Rota" {
			found = &got[i]
		}
	}
	if found == nil {
		t.Fatalf("a co-cited document was not suggested: %v", titles(got))
	}
	if found.CoCitations != 1 {
		t.Errorf("co_citations = %d, want 1", found.CoCitations)
	}
}

// A candidate list is a list of titles. Listing one the actor cannot open
// would disclose it exactly as an unfiltered search result would.
func TestCandidatesAreLimitedToWhatTheActorCanSee(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")

	mine := doc(t, dana, "ops", "Deploy", "# Deploy\n", "runbook")
	doc(t, sam, "ops", "Sam's Private Runbook", "# Private\n", "runbook")

	got, err := svc.Candidates(ctx(), dana, mine.ID.String(), 10)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if contains(titles(got), "Sam's Private Runbook") {
		t.Error("a document dana cannot read was suggested to her")
	}
}

// Co-citation counts only the citing pages the actor can read: a count made
// of a page they cannot see would say it exists and what it links to.
func TestCoCitationsCountOnlyPagesTheActorCanSee(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")

	deploy := doc(t, dana, "ops", "Deploy", "# Deploy\n")
	rota := doc(t, dana, "ops", "Pager Rota", "# Pager Rota\n")
	shareWith(t, dana, deploy, sam.Email, domain.PermissionRead)
	shareWith(t, dana, rota, sam.Email, domain.PermissionRead)
	doc(t, sam, "ops", "Sam's Incident Notes", "# Notes\n\n"+
		"Before you [deploy](deploy.md), check the [rota](pager-rota.md).\n")
	drain(t)

	got, err := svc.Candidates(ctx(), dana, deploy.ID.String(), 10)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	for _, c := range got {
		if c.CoCitations != 0 {
			t.Errorf("%s counts %d co-citation(s) from a page dana cannot read", c.Title, c.CoCitations)
		}
	}
	// Sam, who can read his own page, sees what it says.
	mine, err := svc.Candidates(ctx(), sam, deploy.ID.String(), 10)
	if err != nil || !contains(titles(mine), "Pager Rota") {
		t.Errorf("sam's candidates: %v, %v", titles(mine), err)
	}
}

func TestCandidatesSkipWhatIsAlreadyLinked(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	doc(t, dana, "ops", "Rollback", "# Rollback\n", "runbook")
	deploy := doc(t, dana, "ops", "Deploy", "# Deploy\n\nSee [rollback](rollback.md).\n", "runbook")
	drain(t)

	got, err := svc.Candidates(ctx(), dana, deploy.ID.String(), 10)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if contains(titles(got), "Rollback") {
		t.Error("a document already linked was suggested again")
	}
}

/* ------------------------------------------------------ propose / decide -- */

// The whole loop: proposed, listed for the person who can decide, accepted,
// and the link is then an ordinary link in the document's text.
func TestAcceptingPutsARealLinkInTheDocument(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	deploy := doc(t, dana, "ops/runbooks", "Deploy", "# Deploy\n\nSteps.\n")
	rollback := doc(t, dana, "ops", "Rollback", "# Rollback\n")

	proposed, err := svc.Propose(ctx(), dana, deploy.ID.String(), rollback.ID.String(),
		"a failed deploy is the usual reason to roll back")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	pending, err := svc.Pending(ctx(), dana, 50)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if len(pending) != 1 || pending[0].ID != proposed.ID {
		t.Fatalf("pending = %+v", pending)
	}

	if _, err := svc.Accept(ctx(), dana, proposed.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}

	after, err := docs.Get(ctx(), dana, deploy.ID.String())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	// Relative from ops/runbooks to ops: one level up.
	if !strings.Contains(after.Content, "## Related\n\n- [Rollback](../rollback.md)") {
		t.Errorf("the link is not in the document:\n%s", after.Content)
	}
	if after.Version != deploy.Version+1 {
		t.Errorf("version %d → %d: accepting should be one ordinary edit", deploy.Version, after.Version)
	}

	// And the edge follows from the text, as every edge does.
	drain(t)
	backlinks, err := docs.Backlinks(ctx(), dana, rollback.ID.String())
	if err != nil {
		t.Fatalf("backlinks: %v", err)
	}
	if len(backlinks) != 1 || backlinks[0].Document.ID != deploy.ID {
		t.Errorf("the accepted link did not become an edge: %+v", backlinks)
	}

	if pending, _ := svc.Pending(ctx(), dana, 50); len(pending) != 0 {
		t.Errorf("an accepted suggestion is still pending: %+v", pending)
	}
}

// A rejection is remembered. Without that, an agent re-proposes the same link
// on every pass and people learn to dismiss suggestions unread.
func TestARejectedLinkIsNeverProposedAgain(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	deploy := doc(t, dana, "ops", "Deploy", "# Deploy\n", "runbook")
	lunch := doc(t, dana, "ops", "Team Lunch", "# Lunch\n", "runbook")

	proposed, err := svc.Propose(ctx(), dana, deploy.ID.String(), lunch.ID.String(), "")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if _, err := svc.Reject(ctx(), dana, proposed.ID); err != nil {
		t.Fatalf("reject: %v", err)
	}

	after, _ := docs.Get(ctx(), dana, deploy.ID.String())
	if after.Version != deploy.Version {
		t.Error("rejecting a suggestion edited the document")
	}

	_, err = svc.Propose(ctx(), dana, deploy.ID.String(), lunch.ID.String(), "")
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("re-proposing a rejected link: err = %v, want a conflict", err)
	}
	if !strings.Contains(domain.Message(err), "rejected") {
		t.Errorf("the refusal does not say it was rejected: %q", domain.Message(err))
	}

	got, _ := svc.Candidates(ctx(), dana, deploy.ID.String(), 10)
	if contains(titles(got), "Team Lunch") {
		t.Error("a rejected link came back as a candidate")
	}
}

// Deciding means editing the source, so a reader of it can see a suggestion's
// effects but cannot make the decision.
func TestOnlySomeoneWhoCanEditTheSourceDecides(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")

	deploy := doc(t, dana, "ops", "Deploy", "# Deploy\n")
	rollback := doc(t, dana, "ops", "Rollback", "# Rollback\n")
	for _, d := range []document.Document{deploy, rollback} {
		if _, err := shares.Share(ctx(), dana, sharing.ShareRequest{
			DocumentRefs: []string{d.ID.String()}, Recipient: sam.Email,
			Permission: domain.PermissionRead,
		}); err != nil {
			t.Fatalf("share: %v", err)
		}
	}

	// Sam can propose -- noticing two documents belong together needs only
	// read access -- but it lands in dana's inbox, not his.
	proposed, err := svc.Propose(ctx(), sam, deploy.ID.String(), rollback.ID.String(), "")
	if err != nil {
		t.Fatalf("a reader could not propose: %v", err)
	}
	if pending, _ := svc.Pending(ctx(), sam, 50); len(pending) != 0 {
		t.Errorf("a reader was asked to decide: %+v", pending)
	}
	if pending, _ := svc.Pending(ctx(), dana, 50); len(pending) != 1 {
		t.Errorf("the owner was not asked to decide: %+v", pending)
	}

	if _, err := svc.Accept(ctx(), sam, proposed.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a reader accepted a link into someone else's document: err = %v", err)
	}
}

// Raw is never edited, so a link from it could never be accepted.
func TestNothingIsProposedFromRaw(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	wiki := doc(t, dana, "ops", "Deploy", "# Deploy\n")

	raw, err := st.CreateDocument(ctx(), rawParams(dana))
	if err != nil {
		t.Fatalf("seed raw: %v", err)
	}

	_, err = svc.Propose(ctx(), dana, raw.ID.String(), wiki.ID.String(), "")
	if !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("err = %v, want a refusal", err)
	}
}

// Accepting twice -- a retry after the decision failed to record -- must not
// write the link into the document twice.
func TestAcceptingDoesNotDuplicateALinkAlreadyThere(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	rollback := doc(t, dana, "ops", "Rollback", "# Rollback\n")
	deploy := doc(t, dana, "ops", "Deploy", "# Deploy\n")

	proposed, err := svc.Propose(ctx(), dana, deploy.ID.String(), rollback.ID.String(), "")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	// Somebody added the link by hand in the meantime.
	body := "# Deploy\n\nSee [rollback](rollback.md).\n"
	if _, err := docs.Update(ctx(), dana, deploy.ID.String(), document.UpdateInput{Content: &body}); err != nil {
		t.Fatalf("hand edit: %v", err)
	}

	if _, err := svc.Accept(ctx(), dana, proposed.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	after, _ := docs.Get(ctx(), dana, deploy.ID.String())
	// Counted by where the links resolve. This test once counted the string
	// "(rollback.md)" and passed while the document held both "rollback.md"
	// and "./rollback.md" -- the same link, written twice.
	links := 0
	for _, l := range markdown.InternalLinks(markdown.ExtractLinks(after.Address, after.Content)) {
		if l.Target == rollback.Address {
			links += l.Occurrences
		}
	}
	if links != 1 {
		t.Errorf("%d links to rollback, want 1:\n%s", links, after.Content)
	}
}

// newPerson adds someone the way management does, and returns them as an
// actor with their groups -- Everyone included -- as they would sign in.
func newPerson(t *testing.T, svc *auth.Service, name string) domain.Actor {
	t.Helper()
	u, err := svc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := svc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return a
}
