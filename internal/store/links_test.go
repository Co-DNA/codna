package store_test

import (
	"github.com/Co-DNA/codna/internal/domain"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The four link states and the transitions between them. See docs/linking.md.
func TestLinkStateTransitions(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	source := newDoc(t, author.ID, "wiki:guide")
	target := newDoc(t, author.ID, "wiki:deploy")
	linkDocs(t, source, target)

	stateOf := func() sqlcgen.LinkState {
		t.Helper()
		links, err := testStore.LinksFromDocument(ctx(), source.ID)
		if err != nil || len(links) != 1 {
			t.Fatalf("expected exactly one link, got %d (%v)", len(links), err)
		}
		return links[0].State
	}

	if got := stateOf(); got != sqlcgen.LinkStateResolved {
		t.Fatalf("initial state = %s, want resolved", got)
	}

	t.Run("move marks inbound links stale but keeps the edge", func(t *testing.T) {
		changed, err := testStore.MarkInboundLinksStale(ctx(), &target.ID)
		if err != nil || len(changed) != 1 {
			t.Fatalf("marked %d links stale (%v), want 1", len(changed), err)
		}
		if changed[0].SourceID != source.ID {
			t.Error("the changed edge does not name the document that links")
		}
		if got := stateOf(); got != sqlcgen.LinkStateStaleText {
			t.Errorf("state = %s, want stale_text", got)
		}
		links, _ := testStore.LinksFromDocument(ctx(), source.ID)
		if links[0].TargetID == nil || *links[0].TargetID != target.ID {
			t.Error("target_id was lost on a move; the graph must survive renames")
		}
	})

	t.Run("delete marks inbound links broken", func(t *testing.T) {
		changed, err := testStore.MarkInboundLinksBroken(ctx(), &target.ID)
		if err != nil || len(changed) != 1 {
			t.Fatalf("marked %d links broken (%v), want 1", len(changed), err)
		}
		if got := stateOf(); got != sqlcgen.LinkStateBroken {
			t.Errorf("state = %s, want broken", got)
		}
	})

	t.Run("restore returns broken links to resolved", func(t *testing.T) {
		n, err := testStore.RestoreInboundLinks(ctx(), &target.ID)
		if err != nil || n != 1 {
			t.Fatalf("restored %d links (%v), want 1", n, err)
		}
		if got := stateOf(); got != sqlcgen.LinkStateResolved {
			t.Errorf("state = %s, want resolved", got)
		}
	})
}

// A person may keep a moved link as written. That answer holds while the link
// stays what it was -- including through edits, which re-extract every link --
// and lapses the moment its state changes, when it is a new question.
func TestAKeptLinkStaysKeptUntilItChanges(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	source := newDoc(t, author.ID, "wiki:guide")
	target := newDoc(t, author.ID, "wiki:deploy")
	linkDocs(t, source, target)

	link := func() sqlcgen.DocumentLink {
		t.Helper()
		links, err := testStore.LinksFromDocument(ctx(), source.ID)
		if err != nil || len(links) != 1 {
			t.Fatalf("expected exactly one link, got %d (%v)", len(links), err)
		}
		return links[0]
	}
	keep := func() int64 {
		t.Helper()
		n, err := testStore.KeepLink(ctx(), link().ID)
		if err != nil {
			t.Fatalf("keep: %v", err)
		}
		return n
	}
	// What re-extraction does on every save of the source.
	reextract := func(state sqlcgen.LinkState) {
		t.Helper()
		l := link()
		if _, err := testStore.UpsertLink(ctx(), sqlcgen.UpsertLinkParams{
			ID: domain.NewID(), SourceID: source.ID, TargetID: l.TargetID,
			HrefAsWritten: l.HrefAsWritten, ResolvedAddress: l.ResolvedAddress,
			LinkText: l.LinkText, OccurrenceCount: 1, State: state,
		}); err != nil {
			t.Fatalf("re-extract: %v", err)
		}
	}

	if n := keep(); n != 0 {
		t.Errorf("kept a resolved link (%d rows): only a stale one is a question", n)
	}
	if _, err := testStore.MarkInboundLinksStale(ctx(), &target.ID); err != nil {
		t.Fatal(err)
	}
	if n := keep(); n != 1 || link().KeptAt == nil {
		t.Fatalf("keeping a stale link changed %d rows, kept_at = %v", n, link().KeptAt)
	}

	t.Run("an edit that leaves the link as it was keeps it kept", func(t *testing.T) {
		reextract(sqlcgen.LinkStateStaleText)
		if link().KeptAt == nil {
			t.Error("re-extracting the same stale link forgot that it was kept")
		}
	})

	t.Run("a link that changes state is a new question", func(t *testing.T) {
		reextract(sqlcgen.LinkStateResolved)
		if l := link(); l.KeptAt != nil {
			t.Errorf("kept_at survived a change to %s", l.State)
		}
	})

	t.Run("a deletion clears it, and a broken link cannot be kept", func(t *testing.T) {
		if _, err := testStore.MarkInboundLinksStale(ctx(), &target.ID); err != nil {
			t.Fatal(err)
		}
		keep()
		if _, err := testStore.MarkInboundLinksBroken(ctx(), &target.ID); err != nil {
			t.Fatal(err)
		}
		if l := link(); l.State != sqlcgen.LinkStateBroken || l.KeptAt != nil {
			t.Errorf("after a deletion: state %s, kept_at %v; want broken and not kept", l.State, l.KeptAt)
		}
		if n := keep(); n != 0 {
			t.Errorf("kept a broken link (%d rows)", n)
		}
	})

	t.Run("a restore leaves nothing kept", func(t *testing.T) {
		if _, err := testStore.RestoreInboundLinks(ctx(), &target.ID); err != nil {
			t.Fatal(err)
		}
		if l := link(); l.State != sqlcgen.LinkStateResolved || l.KeptAt != nil {
			t.Errorf("after a restore: state %s, kept_at %v", l.State, l.KeptAt)
		}
	})
}

// A link written before its target exists is pending, and resolves itself when
// a document appears at that address -- so backlinks light up on their own.
func TestPendingLinkResolvesOnCreate(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	source := newDoc(t, author.ID, "wiki:plans")

	const futureAddr = "wiki:payroll-2027"
	if _, err := testStore.UpsertLink(ctx(), sqlcgen.UpsertLinkParams{
		ID: uuid.New(), SourceID: source.ID, TargetID: nil,
		HrefAsWritten: "./payroll-2027.md", ResolvedAddress: ptr(futureAddr),
		OccurrenceCount: 1, State: sqlcgen.LinkStatePending,
	}); err != nil {
		t.Fatalf("create pending link: %v", err)
	}

	target := newDoc(t, author.ID, futureAddr)
	n, err := testStore.ResolvePendingLinks(ctx(), sqlcgen.ResolvePendingLinksParams{
		TargetID: &target.ID, Address: ptr(futureAddr),
	})
	if err != nil || n != 1 {
		t.Fatalf("resolved %d pending links (%v), want 1", n, err)
	}

	links, _ := testStore.LinksFromDocument(ctx(), source.ID)
	if links[0].State != sqlcgen.LinkStateResolved {
		t.Errorf("state = %s, want resolved", links[0].State)
	}
	if links[0].TargetID == nil || *links[0].TargetID != target.ID {
		t.Error("pending link did not attach to the new document")
	}

	// Backlinks now work in the other direction.
	back, err := testStore.BacklinksTo(ctx(), sqlcgen.BacklinksToParams{
		TargetID: &target.ID, ActorID: author.ID,
	})
	if err != nil || len(back) != 1 || back[0].SourceID != source.ID {
		t.Errorf("backlinks = %+v (%v), want one from the source", back, err)
	}
}

// The share-suggestion traversal, against a graph with depth, a cycle, and a
// diamond:
//
//	onboarding -> laptop-setup -> vpn-access
//	                           -> security-policy -> onboarding   (cycle)
//	onboarding -> payroll
func TestSuggestShareTargets(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	recipient := newUser(t, "recipient")

	onboarding := newDoc(t, author.ID, "wiki:onboarding")
	laptop := newDoc(t, author.ID, "wiki:laptop-setup")
	vpn := newDoc(t, author.ID, "wiki:vpn-access")
	security := newDoc(t, author.ID, "wiki:security-policy")
	payroll := newDoc(t, author.ID, "wiki:payroll")

	linkDocs(t, onboarding, laptop)
	linkDocs(t, onboarding, payroll)
	linkDocs(t, laptop, vpn)
	linkDocs(t, laptop, security)
	linkDocs(t, security, onboarding) // closes a cycle

	// The groups whose grants the recipient sees through, as the sharing
	// service passes them: every group a person is in, Everyone included.
	recipientGroups := []uuid.UUID{domain.EveryoneGroupID}
	suggest := func(depth int32) []sqlcgen.SuggestShareTargetsRow {
		t.Helper()
		rows, err := testStore.SuggestShareTargets(ctx(), sqlcgen.SuggestShareTargetsParams{
			RootID: onboarding.ID, MaxDepth: depth,
			SharerID:    author.ID,
			RecipientID: recipient.ID, RecipientType: sqlcgen.PrincipalTypeUser,
			RecipientGroupIds: recipientGroups, RowLimit: 50,
		})
		if err != nil {
			t.Fatalf("suggest: %v", err)
		}
		return rows
	}

	t.Run("reaches transitively and reports shallowest depth", func(t *testing.T) {
		rows := suggest(3)
		got := map[string]int32{}
		for _, r := range rows {
			got[r.Slug] = r.Depth
		}
		want := map[string]int32{
			"laptop-setup": 1, "payroll": 1,
			"vpn-access": 2, "security-policy": 2,
		}
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for slug, depth := range want {
			if got[slug] != depth {
				t.Errorf("%s at depth %d, want %d", slug, got[slug], depth)
			}
		}
	})

	t.Run("the root is never suggested to itself despite the cycle", func(t *testing.T) {
		for _, r := range suggest(5) {
			if r.ID == onboarding.ID {
				t.Error("the document being shared appeared in its own suggestions")
			}
		}
	})

	t.Run("via explains the path that reached each candidate", func(t *testing.T) {
		for _, r := range suggest(3) {
			if len(r.Via) < 2 {
				t.Errorf("%s has via=%v, too short to explain the path", r.Slug, r.Via)
			}
			if r.Via[0] != onboarding.ID {
				t.Errorf("%s: via starts at %s, want the root", r.Slug, r.Via[0])
			}
			if r.Via[len(r.Via)-1] != r.ID {
				t.Errorf("%s: via does not end at the candidate", r.Slug)
			}
			if int32(len(r.Via)) != r.Depth+1 {
				t.Errorf("%s: via has %d entries at depth %d", r.Slug, len(r.Via), r.Depth)
			}
		}
	})

	t.Run("depth limit is respected", func(t *testing.T) {
		assertSlugs(t, slugsOf(suggest(1), func(r sqlcgen.SuggestShareTargetsRow) string { return r.Slug }),
			[]string{"laptop-setup", "payroll"})
	})

	t.Run("documents the recipient already has are dropped", func(t *testing.T) {
		grantTo(t, payroll, sqlcgen.PrincipalTypeUser, recipient.ID, sqlcgen.PermissionRead, author.ID)
		for _, r := range suggest(3) {
			if r.Slug == "payroll" {
				t.Error("suggested a document the recipient can already see")
			}
		}
	})

	t.Run("documents a group of theirs can open are dropped", func(t *testing.T) {
		// Shared with Everyone, which the recipient is in: they can open it,
		// so suggesting it is noise.
		grantTo(t, security, sqlcgen.PrincipalTypeGroup, domain.EveryoneGroupID, sqlcgen.PermissionRead, author.ID)
		for _, r := range suggest(3) {
			if r.Slug == "security-policy" {
				t.Error("suggested a document shared with Everyone")
			}
		}
		// A group they are not in is no reason to drop it.
		other := uuid.New()
		if _, err := testStore.CreateGroup(ctx(), sqlcgen.CreateGroupParams{ID: other, Slug: "other", Name: "Other"}); err != nil {
			t.Fatal(err)
		}
		grantTo(t, vpn, sqlcgen.PrincipalTypeGroup, other, sqlcgen.PermissionRead, author.ID)
		found := false
		for _, r := range suggest(3) {
			found = found || r.Slug == "vpn-access"
		}
		if !found {
			t.Error("a grant to a group the recipient is not in dropped the suggestion")
		}
	})

	t.Run("declined suggestions do not come back", func(t *testing.T) {
		if err := testStore.RecordShareDecision(ctx(), sqlcgen.RecordShareDecisionParams{
			ID: uuid.New(), DocumentID: vpn.ID,
			PrincipalType: sqlcgen.PrincipalTypeUser, PrincipalID: recipient.ID,
			DecidedBy: &author.ID, Status: sqlcgen.DecisionStatusRejected,
		}); err != nil {
			t.Fatalf("record decision: %v", err)
		}
		for _, r := range suggest(3) {
			if r.Slug == "vpn-access" {
				t.Error("a declined suggestion was proposed again")
			}
		}
	})

	t.Run("only documents the sharer may share are suggested", func(t *testing.T) {
		// security-policy belongs to somebody else, so author cannot share it
		// and must not even learn it is there.
		stranger := newUser(t, "stranger")
		foreign := newDoc(t, stranger.ID, "wiki:confidential")
		linkDocs(t, onboarding, foreign)

		for _, r := range suggest(3) {
			if r.Slug == "confidential" {
				t.Error("suggested a document the sharer has no right to share")
			}
		}
	})

	t.Run("tombstoned documents are never suggested", func(t *testing.T) {
		if _, err := testStore.SoftDeleteDocument(ctx(), sqlcgen.SoftDeleteDocumentParams{
			ID: laptop.ID, UpdatedBy: &author.ID, Retention: interval(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		for _, r := range suggest(3) {
			if r.Slug == "laptop-setup" {
				t.Error("suggested a deleted document")
			}
		}
	})
}

// Two documents cited together by several others are related even with no
// vocabulary in common.
func TestCoCitation(t *testing.T) {
	reset(t)
	author := newUser(t, "author")

	deploy := newDoc(t, author.ID, "wiki:deploy")
	rollback := newDoc(t, author.ID, "wiki:rollback")
	unrelated := newDoc(t, author.ID, "wiki:unrelated")

	for i, name := range []string{"wiki:runbook-a", "wiki:runbook-b", "wiki:runbook-c"} {
		citing := newDoc(t, author.ID, name)
		linkDocs(t, citing, deploy)
		linkDocs(t, citing, rollback)
		if i == 0 {
			linkDocs(t, citing, unrelated)
		}
	}

	rows, err := testStore.CoCitedDocuments(ctx(), sqlcgen.CoCitedDocumentsParams{
		DocumentID: &deploy.ID, RowLimit: 10,
	})
	if err != nil {
		t.Fatalf("co-citation: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("no co-cited documents found")
	}
	if *rows[0].ID != rollback.ID {
		t.Errorf("top co-citation is not rollback")
	}
	if rows[0].Together != 3 {
		t.Errorf("rollback co-cited %d times, want 3", rows[0].Together)
	}
}

// Purge must not remove a tombstone while someone still has a broken link
// awaiting a decision -- doing so would silently take away their option to
// restore it.
func TestPurgeWaitsForPendingLinkDecisions(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	source := newDoc(t, author.ID, "wiki:guide")
	target := newDoc(t, author.ID, "wiki:deploy")
	linkDocs(t, source, target)

	// Delete with a retention window already elapsed.
	if _, err := testStore.SoftDeleteDocument(ctx(), sqlcgen.SoftDeleteDocumentParams{
		ID: target.ID, UpdatedBy: &author.ID, Retention: interval(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := testStore.MarkInboundLinksBroken(ctx(), &target.ID); err != nil {
		t.Fatal(err)
	}

	ids, err := testStore.PurgeableDocuments(ctx(), 10)
	if err != nil {
		t.Fatalf("purgeable: %v", err)
	}
	for _, id := range ids {
		if id == target.ID {
			t.Fatal("a document with an unresolved broken link was purgeable")
		}
	}

	// Once the author drops the link, it becomes purgeable.
	if _, err := testStore.DeleteRemovedLinks(ctx(), sqlcgen.DeleteRemovedLinksParams{
		SourceID: source.ID, KeepHrefs: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	ids, err = testStore.PurgeableDocuments(ctx(), 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, id := range ids {
		if id == target.ID {
			found = true
		}
	}
	if !found {
		t.Error("document should be purgeable once no link is pending")
	}
}

// Writing a link to an address you cannot read creates a real edge -- the graph
// is a property of content, not of the viewer. What must not happen is the edge
// telling its author anything about the target.
//
// Without this filter, anyone could write [x](../secret-acquisition.md) and
// learn from the resulting stale/broken decisions that the document exists,
// what it is called, and when it changed. That is the same disclosure that
// reporting denied reads as not_found exists to prevent.
func TestLinkDecisionsDoNotLeakUnreadableTargets(t *testing.T) {
	reset(t)
	owner := newUser(t, "owner")
	outsider := newUser(t, "outsider")

	secret := newDoc(t, owner.ID, "wiki:secret-acquisition")
	guess := newDoc(t, outsider.ID, "wiki:my-notes")
	linkDocs(t, guess, secret) // the outsider guessed the address

	decisions := func(u sqlcgen.User) []sqlcgen.LinksNeedingDecisionRow {
		t.Helper()
		rows, err := testStore.LinksNeedingDecision(ctx(), sqlcgen.LinksNeedingDecisionParams{
			AuthorID: u.ID,
		})
		if err != nil {
			t.Fatalf("decisions for %s: %v", u.Name, err)
		}
		return rows
	}

	// The owner moves it, which marks the outsider's edge stale.
	if _, err := testStore.MarkInboundLinksStale(ctx(), &secret.ID); err != nil {
		t.Fatal(err)
	}

	t.Run("a move tells the outsider nothing", func(t *testing.T) {
		if rows := decisions(outsider); len(rows) != 0 {
			t.Errorf("outsider saw %d decisions revealing %q", len(rows), rows[0].TargetTitle)
		}
	})

	// And the owner deletes it, marking the edge broken.
	if _, err := testStore.SoftDeleteDocument(ctx(), sqlcgen.SoftDeleteDocumentParams{
		ID: secret.ID, UpdatedBy: &owner.ID, Retention: interval(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := testStore.MarkInboundLinksBroken(ctx(), &secret.ID); err != nil {
		t.Fatal(err)
	}

	t.Run("a deletion tells the outsider nothing either", func(t *testing.T) {
		if rows := decisions(outsider); len(rows) != 0 {
			t.Errorf("outsider learned the document was deleted: %+v", rows)
		}
	})

	t.Run("once granted access, the decision appears", func(t *testing.T) {
		// Grants survive a tombstone, which is what makes "had access before
		// deletion" answerable afterwards.
		grantTo(t, secret, sqlcgen.PrincipalTypeUser, outsider.ID, sqlcgen.PermissionRead, owner.ID)

		rows := decisions(outsider)
		if len(rows) != 1 {
			t.Fatalf("got %d decisions, want 1", len(rows))
		}
		if rows[0].TargetTitle != secret.Title {
			t.Errorf("target title = %q, want %q", rows[0].TargetTitle, secret.Title)
		}
		if !rows[0].TargetDeleted {
			t.Error("target_deleted should be true for a tombstoned target")
		}
	})
}

// Backlink counts must match what the viewer can open. An unfiltered total
// reveals how many hidden documents cite this one.
func TestBacklinksAreACLFiltered(t *testing.T) {
	reset(t)
	owner := newUser(t, "owner")
	other := newUser(t, "other")

	target := newDoc(t, owner.ID, "wiki:deploy")
	mine := newDoc(t, owner.ID, "wiki:my-runbook")
	theirs := newDoc(t, other.ID, "wiki:their-runbook")
	linkDocs(t, mine, target)
	linkDocs(t, theirs, target)

	count := func(u sqlcgen.User) int {
		t.Helper()
		rows, err := testStore.BacklinksTo(ctx(), sqlcgen.BacklinksToParams{
			TargetID: &target.ID, ActorID: u.ID,
		})
		if err != nil {
			t.Fatalf("backlinks for %s: %v", u.Name, err)
		}
		return len(rows)
	}

	if got := count(owner); got != 1 {
		t.Errorf("owner sees %d backlinks, want 1 (their own)", got)
	}

	// Once the other document is shared with the owner, it becomes visible.
	grantTo(t, theirs, sqlcgen.PrincipalTypeUser, owner.ID, sqlcgen.PermissionRead, other.ID)
	if got := count(owner); got != 2 {
		t.Errorf("owner sees %d backlinks after sharing, want 2", got)
	}
}

// Whoever links to a document shared with Everyone can see it, so they are told
// when it moves -- although Everyone has no member rows to find them through.
func TestInboundAuthorsReachAnEveryoneGrant(t *testing.T) {
	reset(t)
	owner := newUser(t, "owner")
	reader := newUser(t, "reader")

	handbook := newDoc(t, owner.ID, "wiki:handbook")
	notes := newDoc(t, reader.ID, "wiki:notes")
	linkDocs(t, notes, handbook)

	authors := func() []uuid.UUID {
		t.Helper()
		ids, err := testStore.InboundLinkAuthorsWhoCanSeeTarget(ctx(), sqlcgen.InboundLinkAuthorsWhoCanSeeTargetParams{
			TargetID: &handbook.ID, ActorID: owner.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if got := authors(); len(got) != 0 {
		t.Fatalf("before sharing, %v would be told about a document they cannot see", got)
	}
	grantTo(t, handbook, sqlcgen.PrincipalTypeGroup, domain.EveryoneGroupID, sqlcgen.PermissionRead, owner.ID)
	if got := authors(); len(got) != 1 || got[0] != reader.ID {
		t.Errorf("authors = %v, want the reader, through Everyone", got)
	}
}
