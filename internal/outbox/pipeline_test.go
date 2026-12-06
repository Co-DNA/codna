package outbox_test

import (
	"context"
	"fmt"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/indexer"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/linkgraph"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

// End-to-end through the spine: a write goes to Postgres with an event, the
// worker drains it, and the index and link graph catch up. This is the test
// that would notice the pieces having drifted apart.

var (
	st       *store.Store
	sc       *search.Client
	svc      *document.Service
	shareSvc *sharing.Service
	worker   *outbox.Worker
	enabled  bool
)

func TestMain(m *testing.M) {
	tsURL := os.Getenv("TYPESENSE_URL")
	if tsURL == "" {
		tsURL = "http://127.0.0.1:8108"
	}
	tsKey := os.Getenv("TYPESENSE_API_KEY")
	if tsKey == "" {
		tsKey = "codna_dev_typesense_key"
	}

	ctx := context.Background()
	var err error
	if st, err = testdb.Open(ctx, "outbox"); err != nil {
		fmt.Fprintf(os.Stderr, "skipping pipeline tests: postgres: %v\n", err)
		os.Exit(0)
	}

	sc = search.New(search.Config{
		URL: tsURL, APIKey: tsKey,
		Alias: fmt.Sprintf("codna_pipe_%d", time.Now().UnixNano()),
	})
	ensureCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	if err := sc.Ensure(ensureCtx); err != nil {
		cancel()
		fmt.Fprintf(os.Stderr, "skipping pipeline tests: typesense: %v\n", err)
		os.Exit(0)
	}
	cancel()

	enabled = true
	svc = document.New(st)
	shareSvc = sharing.New(st)
	worker = outbox.New(st,
		[]outbox.Consumer{indexer.New(st, sc), linkgraph.New(st)},
		// Silent: the tests deliberately provoke failures.
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)

	code := m.Run()

	dropCtx, cancel2 := context.WithTimeout(context.Background(), 15*time.Second)
	_ = sc.Drop(dropCtx)
	cancel2()
	st.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if !enabled {
		t.Skip("postgres or typesense unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	// Typesense has no truncate; drop and recreate the collection.
	if err := sc.Drop(ctx()); err != nil {
		t.Fatalf("drop index: %v", err)
	}
	if err := sc.Ensure(ctx()); err != nil {
		t.Fatalf("recreate index: %v", err)
	}
}

// drain processes the outbox until it is empty.
func drain(t *testing.T) {
	t.Helper()
	for range 20 {
		n, err := worker.DrainOnce(ctx())
		if err != nil {
			t.Fatalf("drain: %v", err)
		}
		if n == 0 {
			break
		}
	}
	backlog, err := worker.Backlog(ctx())
	if err != nil {
		t.Fatalf("backlog: %v", err)
	}
	if backlog != 0 {
		t.Fatalf("%d events left unprocessed after draining", backlog)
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

func searchAs(t *testing.T, a domain.Actor, text string) []string {
	t.Helper()
	res, err := sc.Search(ctx(), search.ViewerFor(a), search.Query{
		Text: text, Status: domain.StatusActive, PerPage: 50,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	out := make([]string, 0, len(res.Hits))
	for _, h := range res.Hits {
		out = append(out, h.Document.Slug)
	}
	return out
}

func has(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func TestWriteBecomesSearchable(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	stranger := newActor(t, "stranger")

	if _, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Deploy Runbook",
		Content: "# Deploy Runbook\n\nRolling restart procedure.\n", Tags: []string{"runbook"},
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("not indexed until the outbox is drained", func(t *testing.T) {
		if got := searchAs(t, author, "*"); len(got) != 0 {
			t.Errorf("indexed before draining: %v", got)
		}
	})

	drain(t)

	t.Run("the creator can find it without any ACL row", func(t *testing.T) {
		if got := searchAs(t, author, "rolling restart"); !has(got, "deploy-runbook") {
			t.Errorf("author search = %v", got)
		}
	})

	t.Run("nobody else can", func(t *testing.T) {
		if got := searchAs(t, stranger, "*"); len(got) != 0 {
			t.Errorf("stranger sees %v", got)
		}
	})
}

// A grant and a revoke must both reindex. A revoked grant that stays
// searchable is a disclosure, not a staleness bug.
func TestVisibilityChangesReindex(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	colleague := newActor(t, "colleague")

	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Shared Notes", Content: "secret plans",
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(t)

	if got := searchAs(t, colleague, "*"); len(got) != 0 {
		t.Fatalf("colleague sees %v before any grant", got)
	}

	share := func() {
		t.Helper()
		if _, err := shareSvc.Share(ctx(), author, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String()}, Recipient: colleague.Email,
			Permission: domain.PermissionRead,
		}); err != nil {
			t.Fatalf("share: %v", err)
		}
		drain(t)
	}
	revoke := func() {
		t.Helper()
		if err := shareSvc.Revoke(ctx(), author, doc.ID.String(), colleague.Email); err != nil {
			t.Fatalf("revoke: %v", err)
		}
		drain(t)
	}

	share()
	if got := searchAs(t, colleague, "secret"); !has(got, "shared-notes") {
		t.Errorf("after grant colleague sees %v", got)
	}

	revoke()
	if got := searchAs(t, colleague, "*"); len(got) != 0 {
		t.Errorf("after revoke colleague still sees %v -- a revoked grant stayed searchable", got)
	}
}

// The index can lag Postgres -- a retry after a Typesense restart, a dead
// letter, a rebuild in progress -- and in that window it still lists a reader
// whose share was revoked, or a document that was deleted. Search must not
// show either: the hit is confirmed against Postgres, whatever the index says.
func TestSearchWithholdsWhatTheIndexHasNotCaughtUpWith(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	colleague := newActor(t, "colleague")
	searcher := search.NewSearcher(sc, svc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	confirmed := func(a domain.Actor) []string {
		t.Helper()
		res, err := searcher.Search(ctx(), a, search.Query{Text: "*", Status: domain.StatusActive, PerPage: 50})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		out := make([]string, 0, len(res.Hits))
		for _, h := range res.Hits {
			out = append(out, h.Document.Slug)
		}
		return out
	}

	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Salary Bands", Content: "compensation details",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shareSvc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{doc.ID.String()}, Recipient: colleague.Email,
		Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatalf("share: %v", err)
	}
	drain(t)
	if got := confirmed(colleague); !has(got, "salary-bands") {
		t.Fatalf("after the share the colleague finds %v", got)
	}

	// Revoked, and the event left undrained: the index is now behind.
	if err := shareSvc.Revoke(ctx(), author, doc.ID.String(), colleague.Email); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if got := searchAs(t, colleague, "*"); !has(got, "salary-bands") {
		t.Fatalf("the index caught up on its own (%v); this test needs it behind", got)
	}
	if got := confirmed(colleague); len(got) != 0 {
		t.Errorf("a revoked reader still finds %v while the index is behind", got)
	}

	// Deleted, also undrained: not even its creator gets the hit.
	if err := svc.Delete(ctx(), author, doc.ID.String()); err != nil {
		t.Fatal(err)
	}
	if got := confirmed(author); len(got) != 0 {
		t.Errorf("a deleted document is still found by its creator: %v", got)
	}
}

// A full rebuild copies documents into a new collection while the worker keeps
// indexing into the old one. A share revoked, or a document deleted, after its
// page was copied must not come back when the new collection takes over.
func TestARebuildKeepsWhatChangedWhileItRan(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	colleague := newActor(t, "colleague")

	shared, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Board Minutes", Content: "quarterly minutes",
	})
	if err != nil {
		t.Fatal(err)
	}
	doomed, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Draft Layoffs", Content: "draft plan",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shareSvc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{shared.ID.String()}, Recipient: colleague.Email,
		Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatalf("share: %v", err)
	}
	drain(t)

	report, err := indexer.New(st, sc).Rebuild(ctx(), indexer.RebuildOptions{
		AfterCopy: func() {
			if err := shareSvc.Revoke(ctx(), author, shared.ID.String(), colleague.Email); err != nil {
				t.Errorf("revoke: %v", err)
			}
			if err := svc.Delete(ctx(), author, doomed.ID.String()); err != nil {
				t.Errorf("delete: %v", err)
			}
			drain(t) // the worker indexes both -- into the collection being replaced
		},
	})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Indexed != 2 || report.CaughtUp < 2 {
		t.Errorf("report = %+v, want 2 indexed and both changes caught up", report)
	}

	if got := searchAs(t, colleague, "*"); len(got) != 0 {
		t.Errorf("after the rebuild a revoked reader finds %v in the index", got)
	}
	if got := searchAs(t, author, "*"); has(got, "draft-layoffs") || !has(got, "board-minutes") {
		t.Errorf("after the rebuild the author finds %v, want only board-minutes", got)
	}
}

// A transfer gives a document a new owner, and the owner's key is on the
// document in the index: the new owner finds it, and the one who left does
// not.
func TestATransferReachesTheIndex(t *testing.T) {
	reset(t)
	leaver := newActor(t, "leaver")
	stayer := newActor(t, "stayer")
	if _, err := svc.Create(ctx(), leaver, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Handover Notes", Content: "handover details",
	}); err != nil {
		t.Fatal(err)
	}
	drain(t)
	if got := searchAs(t, stayer, "handover"); len(got) != 0 {
		t.Fatalf("the stayer sees %v before the transfer", got)
	}

	if _, err := st.SetUserActive(ctx(), sqlcgen.SetUserActiveParams{ID: leaver.ID, IsActive: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := people.New(st).Transfer(ctx(), domain.Management(domain.AuthCLI, uuid.Nil), leaver.ID,
		stayer.Email, people.TransferOptions{Documents: true, Automations: true}); err != nil {
		t.Fatalf("transfer: %v", err)
	}
	drain(t)

	if got := searchAs(t, stayer, "handover"); !has(got, "handover-notes") {
		t.Errorf("after the transfer the new owner finds %v", got)
	}
	if got := searchAs(t, leaver, "handover"); len(got) != 0 {
		t.Errorf("after the transfer the one who left still finds %v", got)
	}
}

func TestDeleteAndRestoreMoveThroughTheIndex(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Temporary", Content: "ephemeral content",
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(t)
	if got := searchAs(t, author, "ephemeral"); !has(got, "temporary") {
		t.Fatalf("not indexed: %v", got)
	}

	if err := svc.Delete(ctx(), author, doc.ID.String()); err != nil {
		t.Fatal(err)
	}
	drain(t)
	if got := searchAs(t, author, "*"); len(got) != 0 {
		t.Errorf("a tombstoned document is still in the index: %v", got)
	}

	if _, err := svc.Restore(ctx(), author, doc.ID.String()); err != nil {
		t.Fatal(err)
	}
	drain(t)
	if got := searchAs(t, author, "ephemeral"); !has(got, "temporary") {
		t.Errorf("not reindexed after restore: %v", got)
	}
}

func TestLinkGraphFollowsTheOutbox(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	// A link written before its target exists.
	source, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "eng", Title: "Onboarding",
		Content: "Start with the [laptop setup](./laptop-setup.md).\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(t)

	linkState := func() sqlcgen.LinkState {
		t.Helper()
		links, err := st.LinksFromDocument(ctx(), source.ID)
		if err != nil || len(links) != 1 {
			t.Fatalf("links = %d (%v), want 1", len(links), err)
		}
		return links[0].State
	}

	t.Run("a link to a missing document is pending", func(t *testing.T) {
		if got := linkState(); got != sqlcgen.LinkStatePending {
			t.Errorf("state = %s, want pending", got)
		}
	})

	target, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "eng", Title: "Laptop Setup", Content: "steps",
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(t)

	t.Run("creating the target resolves it without touching the source", func(t *testing.T) {
		if got := linkState(); got != sqlcgen.LinkStateResolved {
			t.Errorf("state = %s, want resolved", got)
		}
		back, err := st.BacklinksTo(ctx(), sqlcgen.BacklinksToParams{
			TargetID: &target.ID, ActorID: author.ID,
		})
		if err != nil || len(back) != 1 {
			t.Fatalf("backlinks = %d (%v), want 1", len(back), err)
		}
	})

	t.Run("moving the target makes the written href stale but keeps the edge", func(t *testing.T) {
		if _, err := svc.Move(ctx(), author, target.ID.String(), domain.Address{
			Space: domain.SpaceWiki, Path: "ops", Slug: "laptop-setup",
		}); err != nil {
			t.Fatal(err)
		}
		drain(t)

		links, _ := st.LinksFromDocument(ctx(), source.ID)
		if links[0].State != sqlcgen.LinkStateStaleText {
			t.Errorf("state = %s, want stale_text", links[0].State)
		}
		if links[0].TargetID == nil || *links[0].TargetID != target.ID {
			t.Error("the edge lost its target; a rename must not break the graph")
		}
	})

	t.Run("deleting the target breaks the edge, restoring mends it", func(t *testing.T) {
		if err := svc.Delete(ctx(), author, target.ID.String()); err != nil {
			t.Fatal(err)
		}
		drain(t)
		links, _ := st.LinksFromDocument(ctx(), source.ID)
		if links[0].State != sqlcgen.LinkStateBroken {
			t.Errorf("state = %s, want broken", links[0].State)
		}

		if _, err := svc.Restore(ctx(), author, target.ID.String()); err != nil {
			t.Fatal(err)
		}
		drain(t)
		links, _ = st.LinksFromDocument(ctx(), source.ID)
		if links[0].State != sqlcgen.LinkStateResolved {
			t.Errorf("state = %s after restore, want resolved", links[0].State)
		}
	})
}

// A link that was in its page while its target lived is broken once the
// target is deleted, whichever the outbox reaches first. Reading the link
// after the target is gone, or again on the page's next edit, must not make it
// look like one written to an empty address: that is `pending`, which asks
// its author nothing.
func TestALinkToADeletedPageIsBrokenWhateverTheOrder(t *testing.T) {
	type pair struct {
		author         domain.Actor
		source, target document.Document
	}
	// written leaves the target at wiki:eng/target and the source linking to
	// it, with the source's event still in the outbox.
	written := func(t *testing.T) pair {
		t.Helper()
		reset(t)
		author := newActor(t, "author")
		target, err := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Path: "eng", Title: "Target", Content: "steps",
		})
		if err != nil {
			t.Fatal(err)
		}
		drain(t)
		source, err := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Path: "eng", Title: "Source",
			Content: "See [the target](./target.md).\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		return pair{author, source, target}
	}
	deleteTarget := func(t *testing.T, p pair) {
		t.Helper()
		if err := svc.Delete(ctx(), p.author, p.target.ID.String()); err != nil {
			t.Fatal(err)
		}
	}
	// brokenToTarget checks the edge and that its author is asked about it,
	// with exactly one link.became_broken for automations.
	brokenToTarget := func(t *testing.T, p pair) {
		t.Helper()
		links, err := st.LinksFromDocument(ctx(), p.source.ID)
		if err != nil || len(links) != 1 {
			t.Fatalf("links = %d (%v), want 1", len(links), err)
		}
		if links[0].State != sqlcgen.LinkStateBroken {
			t.Errorf("state = %s, want broken", links[0].State)
		}
		if links[0].TargetID == nil || *links[0].TargetID != p.target.ID {
			t.Errorf("target = %v, want the deleted page %s", links[0].TargetID, p.target.ID)
		}
		decisions, err := st.LinksNeedingDecision(ctx(), sqlcgen.LinksNeedingDecisionParams{
			AuthorID: p.author.ID, GroupIds: p.author.GroupIDs,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(decisions) != 1 || !decisions[0].TargetDeleted {
			t.Errorf("decisions = %+v, want one about the deleted target", decisions)
		}
		if n := brokenEvents(t, p.source.ID); n != 1 {
			t.Errorf("%d link.became_broken events, want 1", n)
		}
	}

	t.Run("the outbox reads the link after the target is deleted", func(t *testing.T) {
		p := written(t)
		deleteTarget(t, p)
		drain(t)
		brokenToTarget(t, p)

		if _, err := svc.Restore(ctx(), p.author, p.target.ID.String()); err != nil {
			t.Fatal(err)
		}
		drain(t)
		links, _ := st.LinksFromDocument(ctx(), p.source.ID)
		if links[0].State != sqlcgen.LinkStateResolved {
			t.Errorf("state = %s after restore, want resolved", links[0].State)
		}
	})

	// A retry can put the delete ahead of the write that came before it.
	t.Run("the resolver sees the delete before the link", func(t *testing.T) {
		p := written(t)
		deleteTarget(t, p)
		resolver := linkgraph.New(st)
		for _, ev := range []outbox.Event{
			queuedEvent(t, p.target.ID, document.EventDeleted),
			queuedEvent(t, p.source.ID, document.EventCreated),
		} {
			if err := resolver.Handle(ctx(), ev); err != nil {
				t.Fatal(err)
			}
		}
		brokenToTarget(t, p)

		// The worker then delivers both again in their own order, and
		// neither says it a second time.
		drain(t)
		brokenToTarget(t, p)
	})

	t.Run("a link written to a page already deleted is pending", func(t *testing.T) {
		reset(t)
		author := newActor(t, "author")
		target, err := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Path: "eng", Title: "Target", Content: "steps",
		})
		if err != nil {
			t.Fatal(err)
		}
		drain(t)
		if err := svc.Delete(ctx(), author, target.ID.String()); err != nil {
			t.Fatal(err)
		}
		drain(t)
		source, err := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Path: "eng", Title: "Source",
			Content: "See [the target](./target.md).\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		drain(t)

		links, _ := st.LinksFromDocument(ctx(), source.ID)
		if links[0].State != sqlcgen.LinkStatePending || links[0].TargetID != nil {
			t.Errorf("state = %s, target = %v; want pending with no target",
				links[0].State, links[0].TargetID)
		}
		if n := brokenEvents(t, source.ID); n != 0 {
			t.Errorf("%d link.became_broken events, want none", n)
		}
	})

	edit := func(t *testing.T, p pair) {
		t.Helper()
		body := "See [the target](./target.md).\n\nAnd a second paragraph.\n"
		if _, err := svc.Update(ctx(), p.author, p.source.ID.String(), document.UpdateInput{
			Content: &body,
		}); err != nil {
			t.Fatal(err)
		}
		drain(t)
	}

	t.Run("an edit to the page keeps a broken link broken", func(t *testing.T) {
		p := written(t)
		drain(t)
		deleteTarget(t, p)
		drain(t)
		brokenToTarget(t, p)

		edit(t, p)
		brokenToTarget(t, p)
	})

	t.Run("and so does an edit to a page whose link had gone stale", func(t *testing.T) {
		p := written(t)
		drain(t)
		if _, err := svc.Move(ctx(), p.author, p.target.ID.String(), domain.Address{
			Space: domain.SpaceWiki, Path: "ops", Slug: "target",
		}); err != nil {
			t.Fatal(err)
		}
		drain(t)
		deleteTarget(t, p)
		drain(t)
		brokenToTarget(t, p)

		edit(t, p)
		brokenToTarget(t, p)
	})
}

// brokenEvents counts the link.became_broken events raised for a linking page.
func brokenEvents(t *testing.T, source uuid.UUID) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(ctx(),
		`SELECT count(*) FROM events WHERE event_type = $1 AND document_id = $2`,
		linkgraph.EventLinkBecameBroken, source).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// queuedEvent reads back the event a write left in the outbox, so a test can
// hand it to a consumer in an order the worker would not.
func queuedEvent(t *testing.T, doc uuid.UUID, eventType string) outbox.Event {
	t.Helper()
	ev := outbox.Event{Type: eventType}
	if err := st.Pool().QueryRow(ctx(),
		`SELECT id, document_id, actor_id, created_at FROM events
		 WHERE document_id = $1 AND event_type = $2`, doc, eventType,
	).Scan(&ev.ID, &ev.DocumentID, &ev.ActorID, &ev.CreatedAt); err != nil {
		t.Fatalf("read %s event: %v", eventType, err)
	}
	return ev
}

// Two documents share a name in different folders, so a relative href that is
// merely re-read from the new folder lands on the wrong one. Moving the
// document rewrites the href instead, and it keeps pointing where it did.
func TestMovingASourceKeepsItsOwnLinks(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	engGuide, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "eng", Title: "Guide", Content: "engineering guide",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Guide", Content: "ops guide",
	}); err != nil {
		t.Fatal(err)
	}

	// A document in eng/ linking to "./guide.md" -- meaning eng/guide.
	note, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Path: "eng", Title: "Note",
		Content: "See the [guide](./guide.md).\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(t)

	moved, err := svc.Move(ctx(), author, note.ID.String(), domain.Address{
		Space: domain.SpaceWiki, Path: "ops", Slug: "note",
	})
	if err != nil {
		t.Fatal(err)
	}
	drain(t)

	if want := "See the [guide](../eng/guide.md).\n"; moved.Content != want {
		t.Errorf("body = %q, want %q", moved.Content, want)
	}
	links, _ := st.LinksFromDocument(ctx(), note.ID)
	if len(links) != 1 || links[0].TargetID == nil || *links[0].TargetID != engGuide.ID {
		t.Errorf("after the move the link points at %+v, want the engineering guide", links)
	}
}

// linkSnapshot is what a document links to, as the graph has it: the document
// behind each edge, or the address of one nothing answers yet.
func linkSnapshot(t *testing.T, id uuid.UUID) []string {
	t.Helper()
	links, err := st.LinksFromDocument(ctx(), id)
	if err != nil {
		t.Fatalf("links: %v", err)
	}
	out := make([]string, 0, len(links))
	for _, l := range links {
		switch {
		case l.TargetID != nil:
			out = append(out, "document "+l.TargetID.String())
		case l.ResolvedAddress != nil:
			out = append(out, string(l.State)+" "+*l.ResolvedAddress)
		}
	}
	sort.Strings(out)
	return out
}

func TestMovingADocumentKeepsWhatItLinksTo(t *testing.T) {
	cases := []struct {
		name     string
		from, to domain.Address
	}{
		{"one level deeper",
			domain.Address{Space: domain.SpaceWiki, Path: "a", Slug: "page"},
			domain.Address{Space: domain.SpaceWiki, Path: "b/c", Slug: "page"}},
		{"one level shallower",
			domain.Address{Space: domain.SpaceWiki, Path: "b/c", Slug: "page"},
			domain.Address{Space: domain.SpaceWiki, Path: "a", Slug: "page"}},
		{"another parent at the same depth",
			domain.Address{Space: domain.SpaceWiki, Path: "a", Slug: "page"},
			domain.Address{Space: domain.SpaceWiki, Path: "b", Slug: "page"}},
		{"to the root",
			domain.Address{Space: domain.SpaceWiki, Path: "a", Slug: "page"},
			domain.Address{Space: domain.SpaceWiki, Path: "", Slug: "page"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reset(t)
			author := newActor(t, "author")

			notes := domain.Address{Space: domain.SpaceWiki, Path: "notes", Slug: "y"}
			y, err := svc.Create(ctx(), author, document.CreateInput{
				Space: notes.Space, Path: notes.Path, Slug: notes.Slug, Title: "Y", Content: "y",
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Create(ctx(), author, document.CreateInput{
				Space: tc.from.Space, Path: tc.from.Path, Title: "Sibling", Content: "next door",
			}); err != nil {
				t.Fatal(err)
			}

			untouched := "[the same y from anywhere](/wiki/notes/y.md), " +
				"[a site](https://example.com/notes/y.md), [a heading](#install), " +
				"![a picture](../img/diagram.png), `[an example](../notes/y.md)`"
			page, err := svc.Create(ctx(), author, document.CreateInput{
				Space: tc.from.Space, Path: tc.from.Path, Slug: tc.from.Slug, Title: "Page",
				Content: fmt.Sprintf("[y](%s), [y's setup](%s#setup), [next door](./sibling.md), "+
					"[a plan](./planned.md)\n\n%s\n",
					domain.RelativeHref(tc.from, notes), domain.RelativeHref(tc.from, notes), untouched),
			})
			if err != nil {
				t.Fatal(err)
			}
			drain(t)

			before := linkSnapshot(t, page.ID)
			if len(before) != 5 {
				t.Fatalf("before the move the page links to %v, want y three ways, its sibling and a plan", before)
			}
			// The links to y are an edge per href; backlinks collapse them.
			if back, err := svc.Backlinks(ctx(), author, y.ID.String()); err != nil || len(back) != 1 {
				t.Fatalf("y's backlinks = %d (%v), want the page", len(back), err)
			}

			moved, err := svc.Move(ctx(), author, page.ID.String(), tc.to)
			if err != nil {
				t.Fatal(err)
			}
			drain(t)

			if after := linkSnapshot(t, page.ID); strings.Join(after, "\n") != strings.Join(before, "\n") {
				t.Errorf("the move changed what the page links to:\nbefore %v\nafter  %v", before, after)
			}
			back, err := svc.Backlinks(ctx(), author, y.ID.String())
			if err != nil || len(back) != 1 || back[0].Document.ID != page.ID {
				t.Errorf("y's backlinks after the move = %+v (%v), want the page", back, err)
			}
			if !strings.Contains(moved.Content, untouched) {
				t.Errorf("rewrote what the move does not affect:\n%s", moved.Content)
			}

			history, err := svc.History(ctx(), author, page.ID.String(), 10, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(history) != 2 || history[0].ChangeKind != "move" ||
				!strings.HasPrefix(history[0].ChangeSummary, "Rebased ") {
				t.Errorf("history = %+v, want one move revision that says it rebased links", history)
			}
		})
	}
}

// Reorganising is moving documents one at a time. Whichever goes first, the
// links between them must still reach each other once both have arrived --
// whether they arrive in one folder, where "./y.md" would have lined up again
// by itself, or in two, where only a rewritten href can.
func TestDocumentsMovedTogetherStillReachEachOther(t *testing.T) {
	destinations := map[string]map[string]string{
		"into one folder":  {"x": "ops/hosts", "y": "ops/hosts"},
		"into two folders": {"x": "ops/hosts", "y": "ops/apps"},
	}
	for name, dest := range destinations {
		for _, first := range []string{"x", "y"} {
			t.Run(name+", "+first+" first", func(t *testing.T) {
				reset(t)
				author := newActor(t, "author")
				docs := map[string]document.Document{}
				for slug, other := range map[string]string{"x": "y", "y": "x"} {
					d, err := svc.Create(ctx(), author, document.CreateInput{
						Space: domain.SpaceWiki, Path: "infrastructure", Slug: slug, Title: slug,
						Content: fmt.Sprintf("See [%s](./%s.md).\n", other, other),
					})
					if err != nil {
						t.Fatal(err)
					}
					docs[slug] = d
				}
				drain(t)

				order := []string{"x", "y"}
				if first == "y" {
					order = []string{"y", "x"}
				}
				arrived := map[string]domain.Address{}
				for _, slug := range order {
					arrived[slug] = domain.Address{Space: domain.SpaceWiki, Path: dest[slug], Slug: slug}
					if _, err := svc.Move(ctx(), author, docs[slug].ID.String(), arrived[slug]); err != nil {
						t.Fatal(err)
					}
					drain(t)
				}

				for slug, other := range map[string]string{"x": "y", "y": "x"} {
					links, _ := st.LinksFromDocument(ctx(), docs[slug].ID)
					if len(links) != 1 || links[0].TargetID == nil || *links[0].TargetID != docs[other].ID {
						t.Errorf("%s links to %+v, want %s", slug, links, other)
					}
				}

				// The second to move found the first already at its new
				// address and wrote that. The first could not know where the
				// second would go: its link reaches it by the address it
				// left, stale, and its author is asked about it like anyone's.
				links, _ := st.LinksFromDocument(ctx(), docs[order[1]].ID)
				if len(links) != 1 || links[0].State != sqlcgen.LinkStateResolved ||
					links[0].ResolvedAddress == nil || *links[0].ResolvedAddress != arrived[order[0]].String() {
					t.Errorf("the second to move links %+v, want resolved at %s", links, arrived[order[0]])
				}
			})
		}
	}
}

// Raw is evidence: moving it files it somewhere else, and its body stays as
// it was ingested, links and all.
func TestMovingARawDocumentLeavesItsBodyAlone(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}
	body := "From the old docs: see [setup](../setup.md).\n"
	raw, err := ingest.New(st, blobs).Text(ctx(), dana, ingest.TextInput{
		Title: "Old Docs Export", Content: body, Source: "https://docs.example.com/export",
	})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	drain(t)
	filed, err := svc.Get(ctx(), dana, raw.DocumentID.String())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filed.Content, "](../setup.md)") {
		t.Fatalf("the ingested body lost its link before any move:\n%s", filed.Content)
	}

	moved, err := svc.Move(ctx(), dana, raw.DocumentID.String(), domain.Address{
		Space: domain.SpaceRaw, Path: "archive/docs", Slug: raw.Address.Slug,
	})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Content != filed.Content {
		t.Errorf("a raw body was rewritten by a move:\n%s", moved.Content)
	}
}

// A consumer that fails must not mark the event processed, and the event must
// come back.
func TestFailedConsumerRetries(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	failing := &flakyConsumer{failUntil: 2}
	w := outbox.New(st, []outbox.Consumer{failing},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		outbox.WithLease(time.Millisecond), outbox.WithRetryDelay(0, 0))

	if _, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Retry Me", Content: "x",
	}); err != nil {
		t.Fatal(err)
	}

	for range 3 {
		if _, err := w.DrainOnce(ctx()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // let the short lease expire
	}

	if failing.calls < 3 {
		t.Errorf("consumer called %d times, want at least 3 (it failed twice)", failing.calls)
	}
	backlog, _ := w.Backlog(ctx())
	if backlog != 0 {
		t.Errorf("backlog = %d after the consumer recovered, want 0", backlog)
	}
}

// A consumer's error text can carry document addresses and link targets, and
// the dead-letter list is read by people who must not see those. The event
// row keeps only which consumer failed; the detail goes to the log.
func TestFailureRecordsOnlyTheConsumersName(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	failing := &flakyConsumer{failUntil: 1, message: "resolve wiki:legal/acquisition-2027"}
	w := outbox.New(st, []outbox.Consumer{failing},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		outbox.WithLease(time.Millisecond))

	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Retry Me", Content: "x",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.DrainOnce(ctx()); err != nil {
		t.Fatal(err)
	}

	var recorded *string
	if err := st.Pool().QueryRow(ctx(),
		`SELECT last_error FROM events WHERE document_id = $1 AND last_error IS NOT NULL`, doc.ID,
	).Scan(&recorded); err != nil {
		t.Fatalf("no failure recorded: %v", err)
	}
	if recorded == nil || *recorded != "flaky" {
		t.Errorf("last_error = %v, want only the consumer's name", recorded)
	}
}

type flakyConsumer struct {
	calls     int
	failUntil int
	message   string
}

func (f *flakyConsumer) Name() string          { return "flaky" }
func (f *flakyConsumer) Handles(_ string) bool { return true }
func (f *flakyConsumer) Handle(context.Context, outbox.Event) error {
	f.calls++
	if f.calls <= f.failUntil {
		if f.message != "" {
			return fmt.Errorf("%s: deliberate failure %d", f.message, f.calls)
		}
		return fmt.Errorf("deliberate failure %d", f.calls)
	}
	return nil
}

// countingConsumer succeeds every time and counts how often it ran.
type countingConsumer struct{ calls int }

func (c *countingConsumer) Name() string          { return "counting" }
func (c *countingConsumer) Handles(_ string) bool { return true }
func (c *countingConsumer) Handle(context.Context, outbox.Event) error {
	c.calls++
	return nil
}

type panickingConsumer struct{}

func (panickingConsumer) Name() string          { return "panicking" }
func (panickingConsumer) Handles(_ string) bool { return true }
func (panickingConsumer) Handle(context.Context, outbox.Event) error {
	var m map[string]int
	m["boom"]++ // a nil map: the kind of bug that panics in production
	return nil
}

// A failed event waits before it is tried again. Coming straight back, its
// attempts were spent in seconds, and a Typesense restart dead-lettered every
// event in the window -- a revoked share's among them.
func TestAFailedEventWaitsBeforeItsNextAttempt(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	failing := &flakyConsumer{failUntil: 100}
	w := outbox.New(st, []outbox.Consumer{failing},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	if _, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Patience", Content: "x",
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := w.DrainOnce(ctx()); err != nil || n != 1 {
		t.Fatalf("first drain handled %d (%v), want 1", n, err)
	}
	if n, err := w.DrainOnce(ctx()); err != nil || n != 0 {
		t.Fatalf("the failed event came straight back (%d claimed, %v)", n, err)
	}

	var wait time.Duration
	if err := st.Pool().QueryRow(ctx(),
		`SELECT EXTRACT(EPOCH FROM retry_at - now()) * 1e9 FROM events WHERE last_error IS NOT NULL`,
	).Scan(&wait); err != nil {
		t.Fatal(err)
	}
	if wait < 20*time.Second || wait > time.Minute {
		t.Errorf("next attempt in %v, want about half a minute", wait)
	}
}

// When one consumer fails, a retry runs that one again and leaves the others
// alone: the notifier must not tell somebody twice because the indexer was
// down, and an automation must not act twice.
func TestARetryRunsOnlyTheConsumersThatFailed(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	steady := &countingConsumer{}
	failing := &flakyConsumer{failUntil: 1}
	w := outbox.New(st, []outbox.Consumer{steady, failing},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		outbox.WithRetryDelay(0, 0))

	if _, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Once Only", Content: "x",
	}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := w.DrainOnce(ctx()); err != nil {
			t.Fatal(err)
		}
	}

	if failing.calls != 2 {
		t.Errorf("the failing consumer ran %d times, want 2", failing.calls)
	}
	if steady.calls != 1 {
		t.Errorf("the consumer that succeeded ran %d times, want 1", steady.calls)
	}
	if backlog, _ := w.Backlog(ctx()); backlog != 0 {
		t.Errorf("backlog = %d, want 0", backlog)
	}
}

// A consumer that panics fails its event, like any other error. It must not
// take the process -- and with it the web UI and MCP -- down.
func TestAPanickingConsumerFailsOnlyItsEvent(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	steady := &countingConsumer{}
	w := outbox.New(st, []outbox.Consumer{panickingConsumer{}, steady},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	if _, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Boom", Content: "x",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.DrainOnce(ctx()); err != nil {
		t.Fatal(err)
	}

	if steady.calls != 1 {
		t.Errorf("the consumer after the panic ran %d times, want 1", steady.calls)
	}
	var recorded *string
	if err := st.Pool().QueryRow(ctx(),
		`SELECT last_error FROM events WHERE processed_at IS NULL`).Scan(&recorded); err != nil {
		t.Fatalf("the event was not left for a retry: %v", err)
	}
	if recorded == nil || *recorded != "panicking" {
		t.Errorf("last_error = %v, want the panicking consumer's name", recorded)
	}
}

// Ingestion writes its document directly rather than through document.Service,
// so it is the one creation path that could silently stop producing the event
// every consumer routes on. This is the test that notices.
func TestIngestedDocumentsReachTheIndexAndTheLinkGraph(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}
	ingester := ingest.New(st, blobs)

	// The raw material, and a wiki page citing it -- the shape the whole
	// system is built around.
	raw, err := ingester.Text(ctx(), dana, ingest.TextInput{
		Title:   "Acme Support Transcript",
		Content: "The customer reports the CSV export truncates at 1000 rows.\n",
		Source:  "https://support.example.com/t/4471",
	})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}

	// The href is built the way the UI and MCP build one, rather than written
	// by hand: a citation from wiki into raw has to climb out of its own
	// space, and getting that wrong is the whole point of having the helper.
	note := domain.Address{Space: domain.SpaceWiki, Path: "support", Slug: "export-truncation"}
	created, err := svc.Create(ctx(), dana, document.CreateInput{
		Space: note.Space, Path: note.Path, Title: "Export Truncation",
		Content: fmt.Sprintf("Confirmed in [the transcript](%s).\n",
			domain.RelativeHref(note, raw.Address)),
	})
	if err != nil {
		t.Fatalf("create wiki note: %v", err)
	}

	drain(t)

	// Indexed: a raw document that is readable at its address but missing from
	// search is, to everyone using the system, a lost upload.
	if found := searchAs(t, dana, "truncates"); !has(found, raw.Address.Slug) {
		t.Errorf("the ingested document is not searchable; found %v", found)
	}

	// And linked: the citation from wiki resolved to it, which is what makes
	// provenance a normal graph edge rather than a special case.
	backlinks, err := svc.Backlinks(ctx(), dana, raw.DocumentID.String())
	if err != nil {
		t.Fatalf("backlinks: %v", err)
	}
	var linked bool
	for _, b := range backlinks {
		if b.Document.ID == created.ID {
			linked = true
		}
	}
	if !linked {
		t.Errorf("the wiki note's citation did not resolve to the ingested document: %+v", backlinks)
	}
}

// A page that links here twice -- to the page, and to one of its headings --
// is two edges with different hrefs. A backlinks list is about documents, so
// it should name that page once.
func TestBacklinksNameEachLinkingDocumentOnce(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	target, err := svc.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "codna", Title: "Permissions",
		Content: "# Permissions\n\n## The policy\n\nRules.\n",
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	if _, err := svc.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "codna", Title: "Linking",
		Content: "# Linking\n\nSee [permissions](permissions.md) and " +
			"[the policy](permissions.md#the-policy).\n",
	}); err != nil {
		t.Fatalf("create source: %v", err)
	}

	drain(t)

	backlinks, err := svc.Backlinks(ctx(), dana, target.ID.String())
	if err != nil {
		t.Fatalf("backlinks: %v", err)
	}
	if len(backlinks) != 1 {
		var addresses []string
		for _, b := range backlinks {
			addresses = append(addresses, b.Document.Address.String())
		}
		t.Errorf("got %d backlinks %v, want the linking page once", len(backlinks), addresses)
	}
}
