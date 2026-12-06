package store_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

func ctx() context.Context { return context.Background() }

func ptr[T any](v T) *T { return &v }

func newUser(t *testing.T, name string) sqlcgen.User {
	t.Helper()
	u, err := testStore.CreateUser(ctx(), sqlcgen.CreateUserParams{
		ID:    domain.NewID(),
		Email: name + "@codna.test",
		Name:  name,
	})
	if err != nil {
		t.Fatalf("create user %s: %v", name, err)
	}
	return u
}

// newDoc creates a document at the given canonical address, e.g.
// "wiki:engineering/onboarding".
func newDoc(t *testing.T, creator uuid.UUID, address string, tags ...string) sqlcgen.Document {
	t.Helper()
	addr, err := domain.ParseAddress(address)
	if err != nil {
		t.Fatalf("bad test address %q: %v", address, err)
	}
	if tags == nil {
		tags = []string{}
	}
	sum := sha256.Sum256([]byte(address))

	doc, err := testStore.CreateDocument(ctx(), sqlcgen.CreateDocumentParams{
		ID:               domain.NewID(),
		Space:            sqlcgen.Space(addr.Space),
		Path:             addr.Path,
		Slug:             addr.Slug,
		Title:            addr.Slug,
		Content:          "# " + addr.Slug + "\n",
		FrontmatterExtra: json.RawMessage(`{}`),
		Tags:             tags,
		Status:           sqlcgen.DocumentStatusActive,
		ContentHash:      sum[:],
		CreatedBy:        creator,
	})
	if err != nil {
		t.Fatalf("create document %s: %v", address, err)
	}
	return doc
}

// linkDocs creates a resolved edge from source to target.
func linkDocs(t *testing.T, source, target sqlcgen.Document) {
	t.Helper()
	sourceAddr := domain.Address{Space: domain.Space(source.Space), Path: source.Path, Slug: source.Slug}
	targetAddr := domain.Address{Space: domain.Space(target.Space), Path: target.Path, Slug: target.Slug}

	_, err := testStore.UpsertLink(ctx(), sqlcgen.UpsertLinkParams{
		ID:              domain.NewID(),
		SourceID:        source.ID,
		TargetID:        &target.ID,
		HrefAsWritten:   domain.RelativeHref(sourceAddr, targetAddr),
		ResolvedAddress: ptr(targetAddr.String()),
		LinkText:        ptr(target.Title),
		OccurrenceCount: 1,
		State:           sqlcgen.LinkStateResolved,
	})
	if err != nil {
		t.Fatalf("link %s -> %s: %v", source.Slug, target.Slug, err)
	}
}

func grantTo(t *testing.T, doc sqlcgen.Document, principalType sqlcgen.PrincipalType, principal uuid.UUID, perm sqlcgen.Permission, by uuid.UUID) {
	t.Helper()
	_, err := testStore.GrantAccess(ctx(), sqlcgen.GrantAccessParams{
		ID:            domain.NewID(),
		DocumentID:    doc.ID,
		PrincipalType: principalType,
		PrincipalID:   principal,
		Permission:    perm,
		GrantedBy:     &by,
		GrantReason:   "direct",
	})
	if err != nil {
		t.Fatalf("grant on %s: %v", doc.Slug, err)
	}
	if err := testStore.RecordAccessEvent(ctx(), sqlcgen.RecordAccessEventParams{
		ID:            domain.NewID(),
		DocumentID:    doc.ID,
		PrincipalType: principalType,
		PrincipalID:   principal,
		Permission:    &perm,
		Action:        "granted",
		ActorID:       &by,
		GrantReason:   ptr("direct"),
	}); err != nil {
		t.Fatalf("record access event: %v", err)
	}
}

func interval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}

// slugsOf is a readable way to assert on a result set.
func slugsOf[T any](rows []T, slug func(T) string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = slug(r)
	}
	return out
}

func assertSlugs(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	seen := make(map[string]bool, len(got))
	for _, g := range got {
		seen[g] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Fatalf("got %v, want %v (missing %q)", got, want, w)
		}
	}
}
