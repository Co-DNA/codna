package notify_test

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

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/linkgraph"
	"github.com/Co-DNA/codna/internal/notify"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st      *store.Store
	docs    *document.Service
	shares  *sharing.Service
	svc     *notify.Service
	worker  *outbox.Worker
	enabled bool
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "notify")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping notify tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	enabled = true
	docs = document.New(s)
	shares = sharing.New(s)
	svc = notify.NewService(s, docs)
	worker = outbox.New(s,
		// No indexer: these tests are about the link graph and the inbox, and
		// adding Typesense would make them skip on a machine without it.
		[]outbox.Consumer{linkgraph.New(s), notify.New(s)},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if !enabled {
		t.Skip("no database")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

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
	u, err := st.CreateUser(ctx(), sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: name + "@codna.test", Name: name,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return domain.Actor{ID: u.ID, Email: u.Email, Name: name, Kind: domain.KindPerson, GroupIDs: []uuid.UUID{domain.EveryoneGroupID}, Via: domain.AuthSession}
}

func newDoc(t *testing.T, a domain.Actor, path, title, content string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: domain.SpaceWiki, Path: path, Title: title, Content: content,
	})
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	return d
}

// The flow the design promises: a move leaves other people's links pointing at
// an address that no longer exists, and they are asked what to do about it.
func TestMoveRaisesADecisionForLinkingAuthors(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	linker := newActor(t, "linker")

	target := newDoc(t, owner, "eng", "Deploy Runbook", "# Deploy\n")
	// The linker must be able to see the target, or they are told nothing.
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{target.ID.String()}, Recipient: linker.Email,
	}); err != nil {
		t.Fatal(err)
	}

	source := newDoc(t, linker, "eng", "Onboarding",
		"# Onboarding\n\nRead the [deploy runbook](./deploy-runbook.md) first.\n")
	drain(t)

	if _, err := docs.Move(ctx(), owner, target.ID.String(), domain.Address{
		Space: domain.SpaceWiki, Path: "ops", Slug: "deploy-runbook",
	}); err != nil {
		t.Fatal(err)
	}
	drain(t)

	t.Run("the linking author is notified", func(t *testing.T) {
		items, err := svc.Notifications(ctx(), linker, 50)
		if err != nil {
			t.Fatal(err)
		}
		// Filtered by type: the linker was also notified when the document was
		// shared with them, which is correct and not what this asserts.
		moved := ofType(items, notify.TypeTargetMoved)
		if len(moved) != 1 {
			t.Fatalf("%d move notifications, want 1 (of %d total)", len(moved), len(items))
		}
		if !moved[0].RequiresDecision {
			t.Error("a move notification should ask for a decision")
		}
		// The payload names both addresses, so the prompt can say what moved
		// where rather than just "a link is stale".
		if moved[0].Payload["from"] == nil || moved[0].Payload["to"] == nil {
			t.Errorf("payload lacks from/to: %v", moved[0].Payload)
		}
	})

	t.Run("whoever moved it is not told about their own move", func(t *testing.T) {
		items, _ := svc.Notifications(ctx(), owner, 50)
		if moved := ofType(items, notify.TypeTargetMoved); len(moved) != 0 {
			t.Errorf("the mover was notified about their own move: %+v", moved)
		}
	})

	t.Run("the decision offers a concrete replacement", func(t *testing.T) {
		pending, err := svc.Pending(ctx(), linker)
		if err != nil {
			t.Fatal(err)
		}
		if len(pending) != 1 {
			t.Fatalf("%d decisions, want 1", len(pending))
		}
		d := pending[0]
		if d.Href != "./deploy-runbook.md" {
			t.Errorf("href = %q", d.Href)
		}
		if d.SuggestedHref == "" || d.SuggestedHref == d.Href {
			t.Errorf("suggested href = %q, want something different", d.SuggestedHref)
		}
	})

	t.Run("updating rewrites the body and closes the decision", func(t *testing.T) {
		pending, _ := svc.Pending(ctx(), linker)
		if _, err := svc.UpdateLink(ctx(), linker, pending[0].LinkID); err != nil {
			t.Fatalf("update: %v", err)
		}
		drain(t)

		updated, err := docs.Get(ctx(), linker, source.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(updated.Content, "./deploy-runbook.md") {
			t.Errorf("old href survived:\n%s", updated.Content)
		}
		if !strings.Contains(updated.Content, "[deploy runbook]") {
			t.Error("link text was lost")
		}
		// A normal revision by the person who decided, not a silent repair.
		if updated.Version < 2 {
			t.Errorf("version = %d, want a new revision", updated.Version)
		}

		if left, _ := svc.Pending(ctx(), linker); len(left) != 0 {
			t.Errorf("%d decisions still pending after acting", len(left))
		}
	})
}

func TestDeleteAndRestore(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	linker := newActor(t, "linker")

	target := newDoc(t, owner, "eng", "Payroll", "# Payroll\n")
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{target.ID.String()}, Recipient: linker.Email,
	}); err != nil {
		t.Fatal(err)
	}
	newDoc(t, linker, "eng", "Notes", "See [payroll](./payroll.md).\n")
	drain(t)

	if err := docs.Delete(ctx(), owner, target.ID.String()); err != nil {
		t.Fatal(err)
	}
	drain(t)

	t.Run("a deletion raises a decision", func(t *testing.T) {
		pending, err := svc.Pending(ctx(), linker)
		if err != nil {
			t.Fatal(err)
		}
		if len(pending) != 1 || !pending[0].TargetDeleted {
			t.Fatalf("decisions = %+v", pending)
		}
		// Nothing to point at, so no replacement is proposed: the choices are
		// drop it or restore the target.
		if pending[0].SuggestedHref != "" {
			t.Errorf("suggested %q for a deleted target", pending[0].SuggestedHref)
		}
	})

	t.Run("restoring answers the question by itself", func(t *testing.T) {
		if _, err := docs.Restore(ctx(), owner, target.ID.String()); err != nil {
			t.Fatal(err)
		}
		drain(t)

		items, _ := svc.Notifications(ctx(), linker, 50)
		for _, n := range items {
			if n.RequiresDecision && n.Status != "resolved" {
				t.Errorf("a decision survived the restore: %+v", n)
			}
		}
	})
}

func TestDropLinkKeepsTheSentence(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	linker := newActor(t, "linker")

	target := newDoc(t, owner, "eng", "Gone", "# Gone\n")
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{target.ID.String()}, Recipient: linker.Email,
	}); err != nil {
		t.Fatal(err)
	}
	source := newDoc(t, linker, "eng", "Notes", "Consult the [old guide](./gone.md) for background.\n")
	drain(t)

	if err := docs.Delete(ctx(), owner, target.ID.String()); err != nil {
		t.Fatal(err)
	}
	drain(t)

	pending, _ := svc.Pending(ctx(), linker)
	if len(pending) != 1 {
		t.Fatalf("%d decisions", len(pending))
	}
	if err := svc.DropLink(ctx(), linker, pending[0].LinkID); err != nil {
		t.Fatalf("drop: %v", err)
	}

	updated, _ := docs.Get(ctx(), linker, source.ID.String())
	if strings.Contains(updated.Content, "./gone.md") {
		t.Errorf("href survived:\n%s", updated.Content)
	}
	if !strings.Contains(updated.Content, "Consult the old guide for background.") {
		t.Errorf("the sentence did not survive:\n%s", updated.Content)
	}
}

// The leak this feature could easily become: anyone can write a link to a
// guessed address, and telling them it moved would confirm the document exists
// and name it.
func TestDecisionsDoNotRevealPrivateTargets(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	outsider := newActor(t, "outsider")

	secret := newDoc(t, owner, "legal", "Acquisition 2027", "# Confidential\n")
	guesses := newDoc(t, outsider, "legal", "Guesses", "Maybe [this](./acquisition-2027.md) exists.\n")
	drain(t)

	if _, err := docs.Move(ctx(), owner, secret.ID.String(), domain.Address{
		Space: domain.SpaceWiki, Path: "legal", Slug: "project-atlas",
	}); err != nil {
		t.Fatal(err)
	}
	drain(t)

	t.Run("no notification", func(t *testing.T) {
		items, _ := svc.Notifications(ctx(), outsider, 50)
		if len(items) != 0 {
			t.Errorf("the outsider was told about a private document: %+v", items)
		}
	})

	t.Run("no decision", func(t *testing.T) {
		pending, _ := svc.Pending(ctx(), outsider)
		if len(pending) != 0 {
			t.Errorf("a decision revealed a private document: %+v", pending)
		}
	})

	// The decision is never offered, but its id can be had another way. Taking
	// it anyway must not write the target's new address -- derived from its
	// title -- into the outsider's document.
	t.Run("nor does updating the link", func(t *testing.T) {
		var linkID uuid.UUID
		if err := st.Pool().QueryRow(ctx(),
			`SELECT id FROM document_links WHERE source_id = $1`, guesses.ID).Scan(&linkID); err != nil {
			t.Fatalf("the link was not recorded: %v", err)
		}
		if _, err := svc.UpdateLink(ctx(), outsider, linkID); err == nil {
			t.Error("the outsider updated a link to a document they cannot read")
		}
		after, err := docs.Get(ctx(), outsider, guesses.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(after.Content, "project-atlas") {
			t.Errorf("the new address reached the outsider's document: %q", after.Content)
		}
	})

	t.Run("and deleting it is equally silent", func(t *testing.T) {
		if err := docs.Delete(ctx(), owner, secret.ID.String()); err != nil {
			t.Fatal(err)
		}
		drain(t)
		items, _ := svc.Notifications(ctx(), outsider, 50)
		if len(items) != 0 {
			t.Errorf("deletion told the outsider the document existed: %+v", items)
		}
	})
}

// ofType narrows an inbox to one notification type. Sharing a document also
// notifies its recipient, so tests about link decisions have to say which
// kind they mean.
// A moved link may be left as written: it still reaches its document, only its
// text is out of date. Keeping it is an answer, and an answered question is not
// asked again -- until the link changes once more.
func TestKeepingAMovedLink(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	linker := newActor(t, "linker")
	outsider := newActor(t, "outsider")

	target := newDoc(t, owner, "eng", "Deploy Runbook", "# Deploy\n")
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{target.ID.String()}, Recipient: linker.Email,
	}); err != nil {
		t.Fatal(err)
	}
	source := newDoc(t, linker, "eng", "Onboarding",
		"# Onboarding\n\nRead the [deploy runbook](./deploy-runbook.md) first.\n")
	drain(t)
	if _, err := docs.Move(ctx(), owner, target.ID.String(), domain.Address{
		Space: domain.SpaceWiki, Path: "ops", Slug: "deploy-runbook",
	}); err != nil {
		t.Fatal(err)
	}
	drain(t)

	pending, err := svc.Pending(ctx(), linker)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("%d decisions, want 1", len(pending))
	}
	linkID := pending[0].LinkID

	t.Run("nobody else can keep it", func(t *testing.T) {
		if err := svc.KeepLink(ctx(), outsider, linkID); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("an outsider keeping it = %v, want not found", err)
		}
		if err := svc.KeepLink(ctx(), owner, linkID); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("the target's owner keeping it = %v, want not found: the link is in someone else's document", err)
		}
		if left, _ := svc.Pending(ctx(), linker); len(left) != 1 {
			t.Errorf("someone else's attempt changed the linker's decisions: %d left", len(left))
		}
	})

	t.Run("keeping it closes the question and changes nothing", func(t *testing.T) {
		if err := svc.KeepLink(ctx(), linker, linkID); err != nil {
			t.Fatalf("keep: %v", err)
		}
		drain(t)
		if left, _ := svc.Pending(ctx(), linker); len(left) != 0 {
			t.Errorf("%d decisions after keeping, want 0", len(left))
		}
		doc, err := docs.Get(ctx(), linker, source.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		if doc.Version != 1 {
			t.Errorf("version = %d: keeping a link must not edit the document", doc.Version)
		}
		if !strings.Contains(doc.Content, "./deploy-runbook.md") {
			t.Error("the link was rewritten")
		}
		items, _ := svc.Notifications(ctx(), linker, 50)
		moved := ofType(items, notify.TypeTargetMoved)
		if len(moved) == 0 {
			t.Fatal("no move notification to check")
		}
		for _, n := range moved {
			if n.Status != "resolved" {
				t.Errorf("the move notification is %q after keeping, want resolved", n.Status)
			}
		}
	})

	t.Run("editing the document leaves it kept", func(t *testing.T) {
		body := "# Onboarding\n\nRead the [deploy runbook](./deploy-runbook.md) first, then ask.\n"
		if _, err := docs.Update(ctx(), linker, source.ID.String(), document.UpdateInput{Content: &body}); err != nil {
			t.Fatal(err)
		}
		drain(t)
		if left, _ := svc.Pending(ctx(), linker); len(left) != 0 {
			t.Errorf("an edit brought a kept link back: %d decisions", len(left))
		}
	})

	t.Run("deleting the target asks again", func(t *testing.T) {
		if err := docs.Delete(ctx(), owner, target.ID.String()); err != nil {
			t.Fatal(err)
		}
		drain(t)
		left, _ := svc.Pending(ctx(), linker)
		if len(left) != 1 || !left[0].TargetDeleted {
			t.Fatalf("decisions after the delete = %+v, want the broken link", left)
		}
		if err := svc.KeepLink(ctx(), linker, linkID); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("keeping a link to a deleted document = %v, want invalid", err)
		}
	})
}

// The badge counts a moved link once: as the decision it asks for, never again
// as an unread notification. And marking everything read clears the news, not
// the question.
func TestUnreadNewsLeavesDecisionsOut(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	linker := newActor(t, "linker")

	target := newDoc(t, owner, "eng", "Deploy Runbook", "# Deploy\n")
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{target.ID.String()}, Recipient: linker.Email,
	}); err != nil {
		t.Fatal(err)
	}
	newDoc(t, linker, "eng", "Onboarding", "# Onboarding\n\n[runbook](./deploy-runbook.md)\n")
	drain(t)
	if _, err := docs.Move(ctx(), owner, target.ID.String(), domain.Address{
		Space: domain.SpaceWiki, Path: "ops", Slug: "deploy-runbook",
	}); err != nil {
		t.Fatal(err)
	}
	drain(t)

	// Two notifications: the share (news) and the move (a decision).
	unread, err := svc.UnreadCount(ctx(), linker)
	if err != nil {
		t.Fatal(err)
	}
	if unread != 1 {
		t.Errorf("unread = %d, want 1: the move is a decision, counted by Pending", unread)
	}

	marked, err := svc.MarkAllRead(ctx(), linker)
	if err != nil {
		t.Fatal(err)
	}
	if marked != 1 {
		t.Errorf("marked %d read, want 1", marked)
	}
	if pending, _ := svc.Pending(ctx(), linker); len(pending) != 1 {
		t.Errorf("%d decisions after marking all read, want 1: reading is not answering", len(pending))
	}
	items, _ := svc.Notifications(ctx(), linker, 50)
	for _, n := range ofType(items, notify.TypeTargetMoved) {
		if n.Status != "unread" {
			t.Errorf("the move notification is %q after marking all read, want unread", n.Status)
		}
	}
}

// A raw document is never edited, so a link written in one can be neither
// updated nor dropped. Asking its author about it would be a question with no
// answer, asked on every visit.
func TestLinksInRawAreNeverADecision(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	uploader := newActor(t, "uploader")
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ing := ingest.New(st, blobs)

	target := newDoc(t, owner, "eng", "Deploy Runbook", "# Deploy\n")
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{target.ID.String()}, Recipient: uploader.Email,
	}); err != nil {
		t.Fatal(err)
	}
	notes, err := ing.Text(ctx(), uploader, ingest.TextInput{
		Title:   "Incident notes",
		Content: "# Incident notes\n\nWe followed the [runbook](/wiki/eng/deploy-runbook.md).\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(t)
	if notes.Address.Space != domain.SpaceRaw {
		t.Fatalf("pasted text landed in %s, want raw", notes.Address)
	}

	if _, err := docs.Move(ctx(), owner, target.ID.String(), domain.Address{
		Space: domain.SpaceWiki, Path: "ops", Slug: "deploy-runbook",
	}); err != nil {
		t.Fatal(err)
	}
	drain(t)

	// The link is real, and stale: what is withheld is the question.
	links, err := st.LinksFromDocument(ctx(), notes.DocumentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].State != sqlcgen.LinkStateStaleText {
		t.Fatalf("links from the raw document = %+v, want one stale link", links)
	}
	if left, _ := svc.Pending(ctx(), uploader); len(left) != 0 {
		t.Errorf("%d decisions about a link in raw, want 0", len(left))
	}
	items, _ := svc.Notifications(ctx(), uploader, 50)
	if moved := ofType(items, notify.TypeTargetMoved); len(moved) != 0 {
		t.Errorf("the uploader was told about a link in raw: %+v", moved)
	}
}

func ofType(items []notify.Notification, kind string) []notify.Notification {
	var out []notify.Notification
	for _, n := range items {
		if n.Type == kind {
			out = append(out, n)
		}
	}
	return out
}

// A link in a page's frontmatter is one of its links (docs/adr/0049): it is
// a backlink of its target, a fix after the target moved rewrites it there,
// and moving the page rebases it.
func TestLinksInFrontmatterAreThePagesLinks(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	linker := newActor(t, "linker")

	target := newDoc(t, owner, "companies", "Evex", "# Evex\n")
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{target.ID.String()}, Recipient: linker.Email,
	}); err != nil {
		t.Fatal(err)
	}
	contact := newDoc(t, linker, "contacts", "Ia",
		"---\ncompany: \"[Evex](../companies/evex.md)\"\n---\n\nMet at a conference.\n")
	if contact.FrontmatterExtra["company"] != "[Evex](../companies/evex.md)" {
		t.Fatalf("frontmatter = %#v", contact.FrontmatterExtra)
	}
	drain(t)

	t.Run("its target lists it as a backlink", func(t *testing.T) {
		back, err := docs.Backlinks(ctx(), linker, target.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		if len(back) != 1 || back[0].Document.ID != contact.ID {
			t.Errorf("backlinks = %+v, want the contact", back)
		}
	})

	t.Run("updating it after the target moved rewrites the frontmatter", func(t *testing.T) {
		if _, err := docs.Move(ctx(), owner, target.ID.String(), domain.Address{
			Space: domain.SpaceWiki, Path: "clients", Slug: "evex",
		}); err != nil {
			t.Fatal(err)
		}
		drain(t)
		pending, err := svc.Pending(ctx(), linker)
		if err != nil || len(pending) != 1 {
			t.Fatalf("%d decisions (%v), want 1", len(pending), err)
		}
		if _, err := svc.UpdateLink(ctx(), linker, pending[0].LinkID); err != nil {
			t.Fatalf("update: %v", err)
		}
		drain(t)
		got, _ := docs.Get(ctx(), linker, contact.ID.String())
		if got.FrontmatterExtra["company"] != "[Evex](../clients/evex.md)" || got.Content != "Met at a conference.\n" {
			t.Errorf("frontmatter %#v, content %q", got.FrontmatterExtra, got.Content)
		}
	})

	t.Run("moving the page rebases it", func(t *testing.T) {
		moved, err := docs.Move(ctx(), linker, contact.ID.String(), domain.Address{
			Space: domain.SpaceWiki, Path: "people/sales", Slug: "ia",
		})
		if err != nil {
			t.Fatal(err)
		}
		if moved.FrontmatterExtra["company"] != "[Evex](../../clients/evex.md)" {
			t.Errorf("frontmatter = %#v", moved.FrontmatterExtra)
		}
		drain(t)
		// Asked as the linker: backlinks are what the asker can read, and the
		// contact is theirs alone.
		back, _ := docs.Backlinks(ctx(), linker, target.ID.String())
		if len(back) != 1 || back[0].State != domain.LinkResolved {
			t.Errorf("backlinks after the move = %+v", back)
		}
	})
}
