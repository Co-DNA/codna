package comment_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/notify"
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
	svc     *comment.Service
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "comment")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping comment tests: %v\n", err)
		os.Exit(m.Run())
	}
	st = s
	docs = document.New(s)
	shares = sharing.New(s)
	authSvc = auth.New(s)
	svc = comment.New(s, docs)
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

func page(t *testing.T, a domain.Actor, content string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Runbook", Content: content,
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

func edit(t *testing.T, a domain.Actor, d document.Document, old, new string) {
	t.Helper()
	if _, err := docs.Edit(ctx(), a, d.ID.String(), document.EditInput{
		Edits: []markdown.Edit{{Op: markdown.OpReplace, Old: old, New: new}},
	}); err != nil {
		t.Fatalf("edit: %v", err)
	}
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

const runbook = "# Runbook\n\nThe cut-over happens after the DNS change.\n\nCheck the DNS change twice.\n"

func TestAReaderCommentsOnAPassageAndTheThreadFollowsTheText(t *testing.T) {
	reset(t)
	dana, sam := person(t, "dana"), person(t, "sam")
	d := page(t, dana, runbook)
	share(t, dana, d, sam.Email, domain.PermissionRead)

	th, err := svc.Open(ctx(), sam, d.ID.String(), comment.OpenInput{
		Quote: "The cut-over happens after the DNS change.", Body: "Isn't it before?",
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if th.Detached || th.At != strings.Index(runbook, "The cut-over") {
		t.Fatalf("thread placed at %d (detached %v)", th.At, th.Detached)
	}
	if len(th.Comments) != 1 || th.Comments[0].Author.Name != "sam" {
		t.Fatalf("comments: %+v", th.Comments)
	}

	// Text added above it moves it; the thread is found where it went.
	edit(t, dana, d, "# Runbook\n", "# Runbook\n\nRead this first.\n")
	list, cur, err := svc.Threads(ctx(), dana, d.ID.String(), false)
	if err != nil || len(list) != 1 {
		t.Fatalf("threads: %v %d", err, len(list))
	}
	if want := strings.Index(cur.Content, "The cut-over"); list[0].At != want || list[0].Detached {
		t.Fatalf("after an edit above it: at %d, want %d (detached %v)", list[0].At, want, list[0].Detached)
	}

	// Rewriting the passage itself detaches it, and it stays open.
	edit(t, dana, d, "happens after the DNS change", "happens before the DNS change")
	list, _, _ = svc.Threads(ctx(), dana, d.ID.String(), false)
	if len(list) != 1 || !list[0].Detached || list[0].Status != comment.Open {
		t.Fatalf("after rewriting it: %+v", list)
	}
	now, _ := docs.Get(ctx(), dana, d.ID.String())
	if open, detached, _ := svc.Counts(ctx(), now); open != 1 || detached != 1 {
		t.Fatalf("counts: %d open, %d detached", open, detached)
	}
}

func TestAQuoteThatAppearsTwiceMustSayWhich(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	d := page(t, dana, runbook)
	_, err := svc.Open(ctx(), dana, d.ID.String(), comment.OpenInput{Quote: "the DNS change", Body: "which?"})
	if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "2 times") {
		t.Fatalf("got %v", err)
	}
	// The web pages say where: the second one.
	at := strings.LastIndex(runbook, "the DNS change") // ASCII: bytes are UTF-16 units
	th, err := svc.Open(ctx(), dana, d.ID.String(), comment.OpenInput{Quote: "the DNS change", At: &at, Version: d.Version, Body: "this one"})
	if err != nil || th.At != at {
		t.Fatalf("placed at %d, want %d: %v", th.At, at, err)
	}
	// And an edit before both keeps it on the second.
	edit(t, dana, d, "# Runbook", "# The runbook")
	list, cur, _ := svc.Threads(ctx(), dana, d.ID.String(), false)
	if list[0].At != strings.LastIndex(cur.Content, "the DNS change") {
		t.Fatalf("moved to the wrong one: %d", list[0].At)
	}
}

func TestWhoMayResolveDeleteAndChangeWhat(t *testing.T) {
	reset(t)
	dana, sam, ana := person(t, "dana"), person(t, "sam"), person(t, "ana")
	d := page(t, dana, runbook)
	share(t, dana, d, sam.Email, domain.PermissionRead)
	share(t, dana, d, ana.Email, domain.PermissionRead)

	th, err := svc.Open(ctx(), sam, d.ID.String(), comment.OpenInput{Body: "Who owns this page?"})
	if err != nil || !th.WholePage() {
		t.Fatalf("whole-page thread: %v", err)
	}
	if _, _, err := svc.Reply(ctx(), ana, th.ID, "Dana does."); err != nil {
		t.Fatalf("reply: %v", err)
	}
	// Another reader may not resolve it; its opener and the editor may.
	if _, err := svc.Resolve(ctx(), ana, th.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a reader resolved it: %v", err)
	}
	if _, err := svc.Resolve(ctx(), sam, th.ID); err != nil {
		t.Fatalf("opener resolve: %v", err)
	}
	if _, err := svc.Reopen(ctx(), dana, th.ID); err != nil {
		t.Fatalf("editor reopen: %v", err)
	}
	// Only its author changes a comment.
	if _, err := svc.Edit(ctx(), ana, th.Comments[0].ID, "mine now"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("someone else changed it: %v", err)
	}
	got, err := svc.Edit(ctx(), sam, th.Comments[0].ID, "Who owns this runbook?")
	if err != nil || got.Comments[0].EditedAt == nil {
		t.Fatalf("edit: %v", err)
	}
	// The first comment, answered, stays as deleted.
	after, err := svc.Delete(ctx(), sam, th.Comments[0].ID)
	if err != nil || after == nil || !after.Comments[0].Deleted || len(after.Comments) != 2 {
		t.Fatalf("delete first: %v %+v", err, after)
	}
	// A reader cannot delete the thread; the editor can.
	if err := svc.DeleteThread(ctx(), ana, th.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a reader deleted the thread: %v", err)
	}
	if err := svc.DeleteThread(ctx(), dana, th.ID); err != nil {
		t.Fatalf("editor delete: %v", err)
	}
	if _, _, err := svc.Thread(ctx(), dana, th.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("thread still there: %v", err)
	}
}

// A mention that would reach nobody is refused in the same words whether
// the address is nobody's, a switched-off account's or that of someone who
// cannot read the page: a comment box is not a way to ask which.
func TestAMentionSaysNothingOfWhoIsBehindAnAddress(t *testing.T) {
	reset(t)
	dana, eve, gone := person(t, "dana"), person(t, "eve"), person(t, "gone")
	d := page(t, dana, runbook)
	share(t, dana, d, gone.Email, domain.PermissionRead)
	if _, err := st.SetUserActive(ctx(), sqlcgen.SetUserActiveParams{ID: gone.ID, IsActive: false}); err != nil {
		t.Fatal(err)
	}
	answer := func(addr string) string {
		t.Helper()
		_, err := svc.Open(ctx(), dana, d.ID.String(), comment.OpenInput{Body: "@" + addr + " please look"})
		if !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("a mention of %s: %v", addr, err)
		}
		return strings.ReplaceAll(err.Error(), addr, "ADDRESS")
	}
	nobody, cannot, off := answer("nobody@codna.test"), answer(eve.Email), answer(gone.Email)
	if nobody != cannot || cannot != off {
		t.Errorf("the answers differ:\n  no account:   %s\n  cannot read:  %s\n  switched off: %s", nobody, cannot, off)
	}
}

func TestSomeoneWhoCannotReadThePageSeesNoCommentsAndCannotBeMentioned(t *testing.T) {
	reset(t)
	dana, sam, eve := person(t, "dana"), person(t, "sam"), person(t, "eve")
	d := page(t, dana, runbook)
	share(t, dana, d, sam.Email, domain.PermissionRead)

	th, err := svc.Open(ctx(), dana, d.ID.String(), comment.OpenInput{Body: "@sam@codna.test can you check this?"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if len(told(t, sam, comment.NotifyMention)) != 1 {
		t.Fatal("sam was not told of the mention")
	}
	if _, _, err := svc.Thread(ctx(), eve, th.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("eve read it: %v", err)
	}
	if _, _, err := svc.Reply(ctx(), eve, th.ID, "hi"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("eve replied: %v", err)
	}
	_, _, err = svc.Reply(ctx(), dana, th.ID, "and @eve@codna.test?")
	if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "would reach nobody who can read") {
		t.Fatalf("a mention of someone who cannot read: %v", err)
	}
	// Sam's reply tells the opener; nobody is told of their own.
	if _, _, err := svc.Reply(ctx(), sam, th.ID, "Looks right."); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if len(told(t, dana, comment.NotifyReply)) != 1 || len(told(t, sam, comment.NotifyReply)) != 0 {
		t.Fatal("replies told the wrong people")
	}
	mine, err := svc.Mine(ctx(), sam, true, 20)
	if err != nil || len(mine) != 1 || mine[0].Kind != "mention" {
		t.Fatalf("sam's mentions: %v %+v", err, mine)
	}
	mine, _ = svc.Mine(ctx(), dana, true, 20)
	if len(mine) != 1 || mine[0].Kind != "reply" {
		t.Fatalf("dana's answered threads: %+v", mine)
	}
}

func TestAQuoteMustBeOnThePageAndRawTakesNoComments(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	d := page(t, dana, runbook)
	content := "# Vendor Contract\n"
	sum := sha256.Sum256([]byte(content))
	raw, err := st.CreateDocument(ctx(), sqlcgen.CreateDocumentParams{
		ID: domain.NewID(), Space: sqlcgen.SpaceRaw, Path: "2026/09", Slug: "vendor-contract",
		Title: "Vendor Contract", Content: content, FrontmatterExtra: json.RawMessage(`{}`),
		Tags: []string{}, Status: sqlcgen.DocumentStatusActive, ContentHash: sum[:], CreatedBy: dana.ID,
	})
	if err != nil {
		t.Fatalf("raw: %v", err)
	}
	if _, err := svc.Open(ctx(), dana, raw.ID.String(), comment.OpenInput{Body: "x"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a comment in raw: %v", err)
	}
	if _, err := svc.Open(ctx(), dana, d.ID.String(), comment.OpenInput{Quote: "not on the page", Body: "x"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a quote not on the page: %v", err)
	}
	if _, err := svc.Open(ctx(), dana, d.ID.String(), comment.OpenInput{Body: "   "}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an empty comment: %v", err)
	}
}
