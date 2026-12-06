package store_test

import (
	"github.com/Co-DNA/codna/internal/domain"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The address unique index is partial on deleted_at IS NULL. Two live
// documents cannot share an address, but a tombstone must not block a new
// document from taking the address it vacated.
func TestAddressUniquenessAndTombstones(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	first := newDoc(t, author.ID, "wiki:engineering/onboarding")

	_, err := testStore.CreateDocument(ctx(), sqlcgen.CreateDocumentParams{
		ID: uuid.New(), Space: sqlcgen.SpaceWiki, Path: "engineering", Slug: "onboarding",
		Title: "duplicate", FrontmatterExtra: []byte(`{}`), Tags: []string{},
		Status: sqlcgen.DocumentStatusActive, ContentHash: []byte{1}, CreatedBy: author.ID,
	})
	if err == nil {
		t.Fatal("two live documents were allowed at the same address")
	}
	if !store.IsUniqueViolation(err) {
		t.Fatalf("expected a unique violation, got %v", err)
	}

	if _, err := testStore.SoftDeleteDocument(ctx(), sqlcgen.SoftDeleteDocumentParams{
		ID: first.ID, UpdatedBy: &author.ID, Retention: interval(720 * time.Hour),
	}); err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	// The address is now free.
	replacement := newDoc(t, author.ID, "wiki:engineering/onboarding")
	if replacement.ID == first.ID {
		t.Fatal("expected a distinct document")
	}

	// And the tombstone still exists with its history intact.
	old, err := testStore.GetDocument(ctx(), first.ID)
	if err != nil {
		t.Fatalf("tombstoned document was hard-deleted: %v", err)
	}
	if old.DeletedAt == nil {
		t.Error("deleted_at was not set")
	}
	if old.PurgeAfter == nil {
		t.Error("purge_after was not set")
	}
}

// Optimistic concurrency: an update carrying a stale version must not silently
// overwrite. It updates no rows, which surfaces as ErrNoRows.
func TestOptimisticConcurrency(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	doc := newDoc(t, author.ID, "wiki:notes")

	update := func(expected *int32, content string) (sqlcgen.Document, error) {
		return testStore.UpdateDocumentContent(ctx(), sqlcgen.UpdateDocumentContentParams{
			ID: doc.ID, Title: doc.Title, Content: content,
			FrontmatterExtra: []byte(`{}`), Tags: []string{},
			Status: sqlcgen.DocumentStatusActive, ContentHash: []byte{9},
			UpdatedBy: &author.ID, ExpectedVersion: expected,
		})
	}

	updated, err := update(ptr(int32(1)), "first edit")
	if err != nil {
		t.Fatalf("update with correct version: %v", err)
	}
	if updated.Version != 2 {
		t.Errorf("version = %d, want 2", updated.Version)
	}

	// Someone else read version 1 and is now writing against it.
	if _, err := update(ptr(int32(1)), "conflicting edit"); !store.IsNotFound(err) {
		t.Fatalf("stale write should have matched no rows, got %v", err)
	}

	current, _ := testStore.GetDocument(ctx(), doc.ID)
	if current.Content != "first edit" {
		t.Errorf("content = %q; the stale write overwrote a newer edit", current.Content)
	}

	// A nil expected version opts out of the check.
	if _, err := update(nil, "unchecked edit"); err != nil {
		t.Fatalf("unchecked update: %v", err)
	}
}

// ListVisibleDocuments must apply exactly the rules in docs/permissions.md.
// This is the query a permission bug would hide in.
func TestVisibility(t *testing.T) {
	reset(t)
	// Someone who was an admin before there was management: a person like
	// any other, who sees what is theirs and what is shared with them.
	formerAdmin := newUser(t, "former-admin")
	author := newUser(t, "author")
	colleague := newUser(t, "colleague")
	stranger := newUser(t, "stranger")

	group, err := testStore.CreateGroup(ctx(), sqlcgen.CreateGroupParams{
		ID: uuid.New(), Slug: "ops", Name: "Ops",
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if err := testStore.AddGroupMember(ctx(), sqlcgen.AddGroupMemberParams{
		GroupID: group.ID, UserID: colleague.ID,
	}); err != nil {
		t.Fatalf("add group member: %v", err)
	}

	own := newDoc(t, author.ID, "wiki:own")
	shared := newDoc(t, author.ID, "wiki:shared")
	viaGroup := newDoc(t, author.ID, "wiki:via-group")
	private := newDoc(t, author.ID, "wiki:private")
	othersDoc := newDoc(t, stranger.ID, "wiki:strangers")

	grantTo(t, shared, sqlcgen.PrincipalTypeUser, colleague.ID, sqlcgen.PermissionRead, author.ID)
	grantTo(t, viaGroup, sqlcgen.PrincipalTypeGroup, group.ID, sqlcgen.PermissionRead, author.ID)
	_ = private
	_ = own

	list := func(u sqlcgen.User, groups []uuid.UUID) []string {
		t.Helper()
		rows, err := testStore.ListVisibleDocuments(ctx(), sqlcgen.ListVisibleDocumentsParams{
			ActorID: u.ID, GroupIds: groups,
			Tags: []string{}, RowLimit: 100,
		})
		if err != nil {
			t.Fatalf("list for %s: %v", u.Name, err)
		}
		return slugsOf(rows, func(d sqlcgen.Document) string { return d.Slug })
	}

	t.Run("nobody sees everything", func(t *testing.T) {
		assertSlugs(t, list(formerAdmin, nil), []string{})
	})
	t.Run("author sees only their own", func(t *testing.T) {
		assertSlugs(t, list(author, nil),
			[]string{"own", "shared", "via-group", "private"})
	})
	t.Run("colleague sees direct and group grants", func(t *testing.T) {
		assertSlugs(t, list(colleague, []uuid.UUID{group.ID}), []string{"shared", "via-group"})
	})
	t.Run("group grant does not apply without membership", func(t *testing.T) {
		// Same user, but the caller did not pass their group membership.
		assertSlugs(t, list(colleague, nil), []string{"shared"})
	})
	t.Run("stranger sees only their own", func(t *testing.T) {
		assertSlugs(t, list(stranger, nil), []string{"strangers"})
	})
	t.Run("tombstoned documents disappear for everyone", func(t *testing.T) {
		if _, err := testStore.SoftDeleteDocument(ctx(), sqlcgen.SoftDeleteDocumentParams{
			ID: othersDoc.ID, UpdatedBy: &stranger.ID, Retention: interval(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		assertSlugs(t, list(stranger, nil), []string{})
		assertSlugs(t, list(author, nil), []string{"own", "shared", "via-group", "private"})
	})
}

func TestVisibilityFilters(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	newDoc(t, author.ID, "wiki:engineering/onboarding", "hr", "onboarding")
	newDoc(t, author.ID, "wiki:engineering/runbooks/deploy", "runbook")
	newDoc(t, author.ID, "wiki:legal/policy", "hr")
	newDoc(t, author.ID, "output:q3-summary")
	// A sibling folder sharing a prefix: "engineering" must never match it.
	newDoc(t, author.ID, "wiki:engineering-old/legacy")

	list := func(p sqlcgen.ListVisibleDocumentsParams) []string {
		t.Helper()
		p.ActorID, p.RowLimit = author.ID, 100
		if p.Tags == nil {
			p.Tags = []string{}
		}
		rows, err := testStore.ListVisibleDocuments(ctx(), p)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		return slugsOf(rows, func(d sqlcgen.Document) string { return d.Slug })
	}

	t.Run("by space", func(t *testing.T) {
		assertSlugs(t, list(sqlcgen.ListVisibleDocumentsParams{Space: ptr(sqlcgen.SpaceOutput)}),
			[]string{"q3-summary"})
	})
	t.Run("path names a folder and descends into it", func(t *testing.T) {
		assertSlugs(t, list(sqlcgen.ListVisibleDocumentsParams{PathPrefix: ptr("engineering")}),
			[]string{"onboarding", "deploy"})
	})
	t.Run("path exact stays in the folder", func(t *testing.T) {
		assertSlugs(t, list(sqlcgen.ListVisibleDocumentsParams{PathPrefix: ptr("engineering"), PathExact: true}),
			[]string{"onboarding"})
	})
	t.Run("only deleted lists tombstones alone", func(t *testing.T) {
		if _, err := testStore.SoftDeleteDocument(ctx(), sqlcgen.SoftDeleteDocumentParams{
			ID: newDoc(t, author.ID, "wiki:gone").ID, Retention: interval(24 * time.Hour), UpdatedBy: &author.ID,
		}); err != nil {
			t.Fatal(err)
		}
		assertSlugs(t, list(sqlcgen.ListVisibleDocumentsParams{IncludeDeleted: true, OnlyDeleted: true}),
			[]string{"gone"})
		assertSlugs(t, list(sqlcgen.ListVisibleDocumentsParams{Space: ptr(sqlcgen.SpaceWiki)}),
			[]string{"onboarding", "deploy", "policy", "legacy"})
	})
	t.Run("tags require all, not any", func(t *testing.T) {
		assertSlugs(t, list(sqlcgen.ListVisibleDocumentsParams{Tags: []string{"hr"}}),
			[]string{"onboarding", "policy"})
		assertSlugs(t, list(sqlcgen.ListVisibleDocumentsParams{Tags: []string{"hr", "onboarding"}}),
			[]string{"onboarding"})
	})
	t.Run("no filters returns everything visible", func(t *testing.T) {
		assertSlugs(t, list(sqlcgen.ListVisibleDocumentsParams{}),
			[]string{"onboarding", "deploy", "policy", "q3-summary", "legacy"})
	})
}

// A failing transaction must leave nothing behind -- this is what the outbox
// invariant rests on.
func TestTransactionRollback(t *testing.T) {
	reset(t)
	author := newUser(t, "author")

	sentinel := "wiki:rolled-back"
	err := testStore.Tx(ctx(), func(q *sqlcgen.Queries) error {
		if _, err := q.CreateDocument(ctx(), sqlcgen.CreateDocumentParams{
			ID: uuid.New(), Space: sqlcgen.SpaceWiki, Slug: "rolled-back",
			Title: "x", FrontmatterExtra: []byte(`{}`), Tags: []string{},
			Status: sqlcgen.DocumentStatusActive, ContentHash: []byte{1}, CreatedBy: author.ID,
		}); err != nil {
			return err
		}
		return errTest
	})
	if err == nil {
		t.Fatal("expected the transaction to fail")
	}

	if _, err := testStore.GetDocumentByAddress(ctx(), sqlcgen.GetDocumentByAddressParams{
		Space: sqlcgen.SpaceWiki, Path: "", Slug: "rolled-back",
	}); !store.IsNotFound(err) {
		t.Errorf("%s survived a rolled-back transaction", sentinel)
	}
}

var errTest = errTestType{}

type errTestType struct{}

func (errTestType) Error() string { return "deliberate test failure" }

// Everyone is a group with no member rows: every person's group ids carry it,
// management's never do, and a document shared with it is visible to anyone
// who presents it.
func TestEveryoneIsInEveryPersonsGroups(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	newcomer := newUser(t, "newcomer")

	groups, err := testStore.GroupIDsForUser(ctx(), newcomer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0] != domain.EveryoneGroupID {
		t.Fatalf("a person's groups = %v, want only Everyone", groups)
	}
	if mine, err := testStore.GroupsForUser(ctx(), newcomer.ID); err != nil || len(mine) != 1 || mine[0].Kind != "everyone" {
		t.Errorf("a person's own groups = %+v (%v), want Everyone", mine, err)
	}
	if groups, err := testStore.GroupIDsForUser(ctx(), domain.ManagementID); err != nil || len(groups) != 0 {
		t.Errorf("management's groups = %v (%v), want none", groups, err)
	}

	handbook := newDoc(t, author.ID, "wiki:handbook")
	grantTo(t, handbook, sqlcgen.PrincipalTypeGroup, domain.EveryoneGroupID, sqlcgen.PermissionRead, author.ID)
	rows, err := testStore.ListVisibleDocuments(ctx(), sqlcgen.ListVisibleDocumentsParams{
		ActorID: newcomer.ID, GroupIds: groups, Tags: []string{}, RowLimit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertSlugs(t, slugsOf(rows, func(d sqlcgen.Document) string { return d.Slug }), []string{"handbook"})

	// Its size is the number of people who can sign in.
	list, err := testStore.ListGroups(ctx())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 || list[0].Kind != "everyone" || list[0].MemberCount != 2 {
		t.Errorf("groups = %+v, want Everyone first with 2 people", list)
	}
}
