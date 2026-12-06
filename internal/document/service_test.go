package document_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
	"strings"
)

var (
	testStore *store.Store
	svc       *document.Service
)

func TestMain(m *testing.M) {
	st, err := testdb.Open(context.Background(), "document")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping document tests: %v\n", err)
		os.Exit(0)
	}
	testStore = st
	svc = document.New(st)
	code := m.Run()
	st.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if err := testdb.Reset(ctx(), testStore); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

func newActor(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := testStore.CreateUser(ctx(), sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: name + "@codna.test", Name: name,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return domain.Actor{ID: u.ID, Email: u.Email, Name: u.Name, Kind: domain.KindPerson, GroupIDs: []uuid.UUID{domain.EveryoneGroupID}, Via: domain.AuthSession}
}

func events(t *testing.T) []sqlcgen.ClaimEventsRow {
	t.Helper()
	rows, err := testStore.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
		MaxAttempts: 99, BatchSize: 100,
		WorkerID: ptr("test"), Lease: pgInterval(time.Minute),
	})
	if err != nil {
		t.Fatalf("claim events: %v", err)
	}
	return rows
}

func eventTypes(rows []sqlcgen.ClaimEventsRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.EventType
	}
	return out
}

func ptr[T any](v T) *T { return &v }

func TestCreateWritesRevisionAndEvent(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "Engineering/On Boarding",
		Title: "Laptop Setup", Content: "# Laptop Setup\n\nSteps.\n",
		Tags: []string{"IT", "onboarding", "IT"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	t.Run("address is normalised and the slug derived from the title", func(t *testing.T) {
		if got := doc.Address.String(); got != "wiki:engineering/on-boarding/laptop-setup" {
			t.Errorf("address = %s", got)
		}
	})
	t.Run("tags are slugified and deduplicated", func(t *testing.T) {
		if len(doc.Tags) != 2 || doc.Tags[0] != "it" {
			t.Errorf("tags = %v, want [it onboarding]", doc.Tags)
		}
	})
	t.Run("creator has full access without an ACL row", func(t *testing.T) {
		want := domain.Access{CanRead: true, CanWrite: true, CanShare: true, CanDelete: true, CanMove: true}
		if doc.Access != want {
			t.Errorf("access = %+v, want %+v", doc.Access, want)
		}
		grants, _ := testStore.GrantsForDocument(ctx(), doc.ID)
		if len(grants) != 0 {
			t.Errorf("%d ACL rows written for the creator; creator access is implicit", len(grants))
		}
	})
	t.Run("a revision and an event were written", func(t *testing.T) {
		revs, err := testStore.ListRevisions(ctx(), sqlcgen.ListRevisionsParams{
			DocumentID: doc.ID, RowLimit: 10,
		})
		if err != nil || len(revs) != 1 {
			t.Fatalf("revisions = %d (%v), want 1", len(revs), err)
		}
		if revs[0].ChangeKind != "create" || revs[0].Version != 1 {
			t.Errorf("revision = %+v", revs[0])
		}
		if got := eventTypes(events(t)); len(got) != 1 || got[0] != document.EventCreated {
			t.Errorf("events = %v, want [document.created]", got)
		}
	})
}

func TestCreateRejections(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	t.Run("nobody hand-writes raw evidence", func(t *testing.T) {
		for _, a := range []domain.Actor{author, domain.Management(domain.AuthCLI, uuid.Nil)} {
			_, err := svc.Create(ctx(), a, document.CreateInput{
				Space: domain.SpaceRaw, Title: "Forged", Content: "x",
			})
			if !errors.Is(err, domain.ErrForbidden) {
				t.Errorf("%s creating raw: %v, want forbidden", a.Name, err)
			}
		}
	})

	t.Run("duplicate address is a conflict", func(t *testing.T) {
		in := document.CreateInput{Space: domain.SpaceWiki, Title: "Notes", Content: "x"}
		if _, err := svc.Create(ctx(), author, in); err != nil {
			t.Fatal(err)
		}
		_, err := svc.Create(ctx(), author, in)
		if !errors.Is(err, domain.ErrConflict) {
			t.Errorf("duplicate create: %v, want conflict", err)
		}
	})

	t.Run("a title that slugifies to nothing is rejected", func(t *testing.T) {
		_, err := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Title: "!!!", Content: "x",
		})
		if !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("got %v, want invalid", err)
		}
	})
}

func TestUpdateVersioningAndNoOps(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Runbook", Content: "v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	events(t) // drain

	t.Run("an edit bumps the version and writes a revision", func(t *testing.T) {
		updated, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content: ptr("v2"), ChangeSummary: "second draft",
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		if updated.Version != 2 {
			t.Errorf("version = %d, want 2", updated.Version)
		}
		if got := eventTypes(events(t)); len(got) != 1 || got[0] != document.EventUpdated {
			t.Errorf("events = %v", got)
		}
	})

	t.Run("rewriting identical content is a no-op", func(t *testing.T) {
		before, _ := svc.Get(ctx(), author, doc.ID.String())
		after, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content: ptr(before.Content), Title: ptr(before.Title),
		})
		if err != nil {
			t.Fatalf("update: %v", err)
		}
		if after.Version != before.Version {
			t.Errorf("version moved from %d to %d on an identical write",
				before.Version, after.Version)
		}
		if got := events(t); len(got) != 0 {
			t.Errorf("a no-op write emitted %v", eventTypes(got))
		}
	})

	t.Run("a stale expected version is rejected", func(t *testing.T) {
		_, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content: ptr("conflicting"), ExpectedVersion: ptr(int32(1)),
		})
		if !errors.Is(err, domain.ErrVersionConflict) {
			t.Errorf("got %v, want version conflict", err)
		}
		current, _ := svc.Get(ctx(), author, doc.ID.String())
		if current.Content == "conflicting" {
			t.Error("the stale write landed anyway")
		}
	})

	t.Run("raw content cannot be edited", func(t *testing.T) {
		// Created directly, since the service refuses to create raw documents.
		raw, err := testStore.CreateDocument(ctx(), sqlcgen.CreateDocumentParams{
			ID: domain.NewID(), Space: sqlcgen.SpaceRaw, Path: "2026/09", Slug: "handbook",
			Title: "Handbook", Content: "evidence", FrontmatterExtra: []byte(`{}`),
			Tags: []string{}, Status: sqlcgen.DocumentStatusActive,
			ContentHash: []byte{1}, CreatedBy: author.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = svc.Update(ctx(), author, raw.ID.String(), document.UpdateInput{
			Content: ptr("tampered"),
		})
		if !errors.Is(err, domain.ErrForbidden) {
			t.Errorf("editing raw: %v, want forbidden", err)
		}
	})
}

func TestMoveRecordsHistory(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	doc, _ := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "runbooks", Title: "Deploy", Content: "x",
	})
	events(t)

	target := domain.Address{Space: domain.SpaceWiki, Path: "ops", Slug: "deploy"}
	moved, err := svc.Move(ctx(), author, doc.ID.String(), target)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if moved.Address != target {
		t.Errorf("address = %s, want %s", moved.Address, target)
	}

	t.Run("the vacated address is still resolvable", func(t *testing.T) {
		old, err := testStore.GetDocumentByHistoricAddress(ctx(),
			sqlcgen.GetDocumentByHistoricAddressParams{
				Space: sqlcgen.SpaceWiki, Path: "runbooks", Slug: "deploy",
			})
		if err != nil {
			t.Fatalf("historic lookup: %v", err)
		}
		if old.ID != doc.ID {
			t.Error("historic address resolved to the wrong document")
		}
	})

	t.Run("the move is a labelled revision", func(t *testing.T) {
		revs, _ := testStore.ListRevisions(ctx(), sqlcgen.ListRevisionsParams{
			DocumentID: doc.ID, RowLimit: 10,
		})
		if len(revs) != 2 || revs[0].ChangeKind != "move" {
			t.Errorf("revisions = %+v, want a move on top", revs)
		}
	})

	t.Run("a move event carries from and to", func(t *testing.T) {
		got := events(t)
		if len(got) != 1 || got[0].EventType != document.EventMoved {
			t.Fatalf("events = %v", eventTypes(got))
		}
		payload := string(got[0].Payload)
		if !contains(payload, "wiki:runbooks/deploy") || !contains(payload, "wiki:ops/deploy") {
			t.Errorf("payload = %s", payload)
		}
	})

	t.Run("each version says the space it was saved in", func(t *testing.T) {
		draft, _ := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceOutput, Path: "drafts", Title: "Rollout", Content: "x",
		})
		if _, err := svc.Move(ctx(), author, draft.ID.String(), domain.Address{Space: domain.SpaceWiki, Path: "ops", Slug: "rollout"}); err != nil {
			t.Fatalf("move: %v", err)
		}
		hist, err := svc.History(ctx(), author, draft.ID.String(), 10, 0)
		if err != nil || len(hist) != 2 {
			t.Fatalf("history = %+v, %v", hist, err)
		}
		if hist[0].Address.String() != "wiki:ops/rollout" || hist[1].Address.String() != "output:drafts/rollout" {
			t.Errorf("versions' addresses = %s, %s", hist[0].Address, hist[1].Address)
		}
		events(t) // its own create and move, before the next check reads the move above
	})

	t.Run("moving onto an occupied address conflicts", func(t *testing.T) {
		other, _ := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Path: "ops", Title: "Rollback", Content: "x",
		})
		_, err := svc.Move(ctx(), author, other.ID.String(), target)
		if !errors.Is(err, domain.ErrConflict) {
			t.Errorf("got %v, want conflict", err)
		}
	})

	t.Run("a move with no relative links leaves the body alone", func(t *testing.T) {
		rev, err := svc.Revision(ctx(), author, doc.ID.String(), moved.Version)
		if err != nil {
			t.Fatal(err)
		}
		if rev.Content != "x" || rev.ChangeSummary != "" {
			t.Errorf("move revision = %q, summary %q", rev.Content, rev.ChangeSummary)
		}
	})
}

func TestMoveRebasesLinksInItsOwnRevision(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "a", Title: "Page",
		Content: "[y](../notes/y.md) and [z](../notes/z.md#top)\n",
	})
	if err != nil {
		t.Fatal(err)
	}

	moved, err := svc.Move(ctx(), author, doc.ID.String(),
		domain.Address{Space: domain.SpaceWiki, Path: "b/c", Slug: "page"})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if want := "[y](../../notes/y.md) and [z](../../notes/z.md#top)\n"; moved.Content != want {
		t.Errorf("body = %q, want %q", moved.Content, want)
	}

	t.Run("in one revision, which says so", func(t *testing.T) {
		if moved.Version != doc.Version+1 {
			t.Errorf("version %d → %d, want one step", doc.Version, moved.Version)
		}
		history, err := svc.History(ctx(), author, doc.ID.String(), 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		rev, err := svc.Revision(ctx(), author, doc.ID.String(), moved.Version)
		if err != nil {
			t.Fatal(err)
		}
		want := "Rebased 2 relative links after the move from wiki:a/page to wiki:b/c/page"
		if len(history) != 2 || rev.ChangeKind != "move" || rev.ChangeSummary != want || rev.Content != moved.Content {
			t.Errorf("%d revisions, top %s %q %q; want a move saying %q", len(history),
				rev.ChangeKind, rev.ChangeSummary, rev.Content, want)
		}
	})

	t.Run("its content hash is the body's", func(t *testing.T) {
		// Saving the rebased body unchanged must be the no-op it looks like.
		same, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{Content: &moved.Content})
		if err != nil {
			t.Fatal(err)
		}
		if same.Version != moved.Version {
			t.Errorf("an unchanged save made version %d", same.Version)
		}
	})
}

// A link to a page that has since moved is rewritten to where it is now, for
// someone who may read it. For someone who may not, where it went is not
// theirs to learn: its new folder and name can say what it is about. Their
// link is rebased to the address they wrote, which still opens the page for
// whoever may read it.
func TestMoveTellsWhereAPageWentOnlyToItsReaders(t *testing.T) {
	reset(t)
	author, other := newActor(t, "author"), newActor(t, "other")
	private, err := svc.Create(ctx(), other, document.CreateInput{
		Space: domain.SpaceWiki, Path: "notes", Title: "Plan", Content: "Private.\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Move(ctx(), other, private.ID.String(),
		domain.Address{Space: domain.SpaceWiki, Path: "hr/layoffs-2027", Slug: "list"}); err != nil {
		t.Fatal(err)
	}
	mine, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "notes", Title: "Mine", Content: "Was here.\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Move(ctx(), author, mine.ID.String(),
		domain.Address{Space: domain.SpaceWiki, Path: "kept", Slug: "mine"}); err != nil {
		t.Fatal(err)
	}

	for who, actor := range map[string]domain.Actor{"a stranger to the page": author, "its owner": other} {
		doc, err := svc.Create(ctx(), actor, document.CreateInput{
			Space: domain.SpaceWiki, Path: "a", Title: "Links of " + who,
			Content: "[plan](../notes/plan.md) and [mine](../notes/mine.md)\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		moved, err := svc.Move(ctx(), actor, doc.ID.String(),
			domain.Address{Space: domain.SpaceWiki, Path: "b/c", Slug: doc.Address.Slug})
		if err != nil {
			t.Fatalf("%s: move: %v", who, err)
		}
		told := strings.Contains(moved.Content, "layoffs-2027")
		if readsIt := actor.ID == other.ID; told != readsIt {
			t.Errorf("%s: body = %q; told where the private page went: %v, want %v", who, moved.Content, told, readsIt)
		}
		if !told && !strings.Contains(moved.Content, "[plan](../../notes/plan.md)") {
			t.Errorf("%s: body = %q, want the link rebased to the address as written", who, moved.Content)
		}
		// Their own moved page is followed for the one who reads it.
		if followed := strings.Contains(moved.Content, "kept/mine.md"); followed != (actor.ID == author.ID) {
			t.Errorf("%s: body = %q; followed the author's own page: %v", who, moved.Content, followed)
		}
	}
}

// A page's own images follow it to a new slug, in the move's revision, and
// another page's are reached from the new folder (docs/adr/0015).
func TestMoveTakesItsFilesLinksWithIt(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	if _, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Deploy", Content: "Deploy.\n",
	}); err != nil {
		t.Fatal(err)
	}
	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "a", Title: "Onboarding",
		Content: "![d](onboarding.files/diagram.png) [contract](onboarding.files/c.pdf) ![f](../ops/deploy.files/flow.png)\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := svc.Move(ctx(), author, doc.ID.String(),
		domain.Address{Space: domain.SpaceWiki, Path: "b/c", Slug: "setup"})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	want := "![d](setup.files/diagram.png) [contract](setup.files/c.pdf) ![f](../../ops/deploy.files/flow.png)\n"
	if moved.Content != want {
		t.Errorf("body = %q, want %q", moved.Content, want)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestDeleteAndRestore(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	reader := newActor(t, "reader")
	stranger := newActor(t, "stranger")

	doc, _ := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Payroll", Content: "x",
	})
	if _, err := testStore.GrantAccess(ctx(), sqlcgen.GrantAccessParams{
		ID: domain.NewID(), DocumentID: doc.ID,
		PrincipalType: sqlcgen.PrincipalTypeUser, PrincipalID: reader.ID,
		Permission: sqlcgen.PermissionRead, GrantedBy: &author.ID, GrantReason: "direct",
	}); err != nil {
		t.Fatal(err)
	}
	events(t)

	if err := svc.Delete(ctx(), author, doc.ID.String()); err != nil {
		t.Fatalf("delete: %v", err)
	}

	t.Run("a tombstone is unreadable by everyone", func(t *testing.T) {
		for _, a := range []domain.Actor{author, reader, stranger} {
			if _, err := svc.Get(ctx(), a, doc.ID.String()); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("%s reading a tombstone: %v, want not found", a.Name, err)
			}
		}
	})

	t.Run("history survives", func(t *testing.T) {
		revs, _ := testStore.ListRevisions(ctx(), sqlcgen.ListRevisionsParams{
			DocumentID: doc.ID, RowLimit: 10,
		})
		if len(revs) != 2 || revs[0].ChangeKind != "delete" {
			t.Errorf("revisions = %+v", revs)
		}
	})

	t.Run("a stranger cannot restore, and is not told it exists", func(t *testing.T) {
		_, err := svc.Restore(ctx(), stranger, doc.ID.String())
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("got %v, want not found (never forbidden)", err)
		}
	})

	t.Run("someone who had read access can restore", func(t *testing.T) {
		restored, err := svc.Restore(ctx(), reader, doc.ID.String())
		if err != nil {
			t.Fatalf("restore: %v", err)
		}
		if restored.DeletedAt != nil {
			t.Error("still tombstoned after restore")
		}
		if _, err := svc.Get(ctx(), author, doc.ID.String()); err != nil {
			t.Errorf("readable again: %v", err)
		}
	})

	t.Run("restore is blocked if the address was taken meanwhile", func(t *testing.T) {
		if err := svc.Delete(ctx(), author, doc.ID.String()); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Title: "Payroll", Content: "replacement",
		}); err != nil {
			t.Fatal(err)
		}
		_, err := svc.Restore(ctx(), author, doc.ID.String())
		if !errors.Is(err, domain.ErrConflict) {
			t.Errorf("got %v, want conflict", err)
		}
	})
}

func TestGetHidesRatherThanForbids(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	stranger := newActor(t, "stranger")

	doc, _ := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "legal", Title: "Acquisition 2027", Content: "secret",
	})

	// Both by id and by address: neither may confirm the document exists.
	for _, ref := range []string{doc.ID.String(), "wiki:legal/acquisition-2027"} {
		_, err := svc.Get(ctx(), stranger, ref)
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("get %q: %v, want not found", ref, err)
		}
		if errors.Is(err, domain.ErrForbidden) {
			t.Errorf("get %q reported forbidden, confirming the document exists", ref)
		}
	}
}

func TestListAppliesVisibility(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	other := newActor(t, "other")

	for _, title := range []string{"One", "Two"} {
		if _, err := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Title: title, Content: "x",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Create(ctx(), other, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Theirs", Content: "x",
	}); err != nil {
		t.Fatal(err)
	}

	count := func(a domain.Actor) int {
		t.Helper()
		docs, err := svc.List(ctx(), a, document.ListFilter{})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		return len(docs)
	}
	if got := count(author); got != 2 {
		t.Errorf("author sees %d, want 2", got)
	}
	if got := count(other); got != 1 {
		t.Errorf("other sees %d, want 1", got)
	}
	// Nobody sees everything: management lists nothing, and is not refused
	// with an error that would say how much there is.
	if got := count(domain.Management(domain.AuthToken, uuid.New())); got != 0 {
		t.Errorf("management sees %d, want 0", got)
	}
}

// The host's reads -- `codna export --all` and nothing else -- take management
// acting through the command line. A token is management too, and is refused.
func TestOnlyTheHostReadsEverything(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	if _, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Private", Content: "x",
	}); err != nil {
		t.Fatal(err)
	}

	host := domain.Management(domain.AuthCLI, uuid.Nil)
	all, err := svc.AllInSpace(ctx(), host, domain.SpaceWiki, false, uuid.Nil, 10)
	if err != nil || len(all) != 1 {
		t.Fatalf("the host read %d documents (err %v), want 1", len(all), err)
	}
	for _, other := range []domain.Actor{author, domain.Management(domain.AuthToken, uuid.New())} {
		if _, err := svc.AllInSpace(ctx(), other, domain.SpaceWiki, false, uuid.Nil, 10); !errors.Is(err, domain.ErrForbidden) {
			t.Errorf("%s via %s read everything: err = %v", other.Kind, other.Via, err)
		}
		if _, err := svc.AllRevisions(ctx(), other, all[0].ID, 10); !errors.Is(err, domain.ErrForbidden) {
			t.Errorf("%s via %s read every revision: err = %v", other.Kind, other.Via, err)
		}
	}
}

func TestEveryMutationEmitsExactlyOneEvent(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	doc, _ := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Lifecycle", Content: "v1",
	})
	_, _ = svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{Content: ptr("v2")})
	_, _ = svc.Move(ctx(), author, doc.ID.String(), domain.Address{
		Space: domain.SpaceWiki, Path: "moved", Slug: "lifecycle",
	})
	_ = svc.Delete(ctx(), author, doc.ID.String())
	_, _ = svc.Restore(ctx(), author, doc.ID.String())

	got := eventTypes(events(t))
	want := []string{
		document.EventCreated, document.EventUpdated, document.EventMoved,
		document.EventDeleted, document.EventRestored,
	}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event[%d] = %s, want %s", i, got[i], want[i])
		}
	}
}

func pgInterval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}

// Restoring answers a stranger as reading does: no page, whether a private
// one lives at the address, lies in the trash there, or none ever did.
func TestRestoreSaysNothingOfAPageToAStranger(t *testing.T) {
	reset(t)
	owner, stranger := newActor(t, "owner"), newActor(t, "stranger")
	live, err := svc.Create(ctx(), owner, document.CreateInput{Space: domain.SpaceWiki, Path: "p", Title: "Live", Content: "x\n"})
	if err != nil {
		t.Fatal(err)
	}
	trashed, err := svc.Create(ctx(), owner, document.CreateInput{Space: domain.SpaceWiki, Path: "p", Title: "Trashed", Content: "x\n"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx(), owner, trashed.ID.String()); err != nil {
		t.Fatal(err)
	}
	for what, ref := range map[string]string{
		"a live private page, by address": "wiki:p/live", "a live private page, by id": live.ID.String(),
		"a trashed private page": trashed.ID.String(), "no page": "wiki:p/none",
	} {
		if _, err := svc.Restore(ctx(), stranger, ref); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("a stranger restoring %s: %v, want not found", what, err)
		}
	}
	// Its owner is still told why a live page is not restored, and restores
	// the trashed one.
	if _, err := svc.Restore(ctx(), owner, live.ID.String()); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("the owner restoring a live page: %v, want refused with why", err)
	}
	if _, err := svc.Restore(ctx(), owner, trashed.ID.String()); err != nil {
		t.Errorf("the owner restoring their trashed page: %v", err)
	}
}
