package search_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/search"
)

// Integration tests against a real Typesense. The property under test --
// that a filter actually excludes documents -- cannot be established by
// inspecting a filter string, only by asking the engine.
//
//	make up && go test ./internal/search/
//
// Without a reachable Typesense these skip rather than fail.

var (
	client  *search.Client
	enabled bool
)

func TestMain(m *testing.M) {
	url := os.Getenv("TYPESENSE_URL")
	if url == "" {
		url = "http://127.0.0.1:8108"
	}
	key := os.Getenv("TYPESENSE_API_KEY")
	if key == "" {
		key = "codna_dev_typesense_key"
	}

	alias := fmt.Sprintf("codna_it_%d", time.Now().UnixNano())
	client = search.New(search.Config{URL: url, APIKey: key, Alias: alias})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	if err := client.Ensure(ctx); err != nil {
		cancel()
		fmt.Fprintf(os.Stderr, "skipping search integration tests: %v\n", err)
		os.Exit(m.Run()) // unit tests in this package still run
	}
	cancel()
	enabled = true

	code := m.Run()

	cleanup, cancel2 := context.WithTimeout(context.Background(), 15*time.Second)
	_ = client.Drop(cleanup)
	cancel2()
	os.Exit(code)
}

func requireTypesense(t *testing.T) context.Context {
	t.Helper()
	if !enabled {
		t.Skip("no Typesense available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

var (
	alice = uuid.MustParse("00000000-0000-0000-0000-00000000a11c")
	bob   = uuid.MustParse("00000000-0000-0000-0000-0000000b0b00")
	ops   = uuid.MustParse("00000000-0000-0000-0000-000000000095")
)

func doc(id, title, space string, tags []string, readers ...domain.AclKey) search.IndexedDocument {
	keys := make([]string, 0, len(readers))
	for _, r := range readers {
		keys = append(keys, r.String())
	}
	return search.IndexedDocument{
		ID: id, Title: title, Content: title + " body text about deployment",
		Excerpt: title, Space: space, Slug: id, Address: space + ":" + id,
		Tags: tags, Status: "active", CreatedBy: alice.String(),
		AclRead: keys, Version: 1,
		CreatedAt: time.Now().Unix(), UpdatedAt: time.Now().Unix(),
	}
}

func seed(t *testing.T, ctx context.Context) {
	t.Helper()
	aliceKey := domain.NewAclKey(domain.PrincipalUser, alice)
	bobKey := domain.NewAclKey(domain.PrincipalUser, bob)
	opsKey := domain.NewAclKey(domain.PrincipalGroup, ops)

	docs := []search.IndexedDocument{
		doc("alice-only", "Alice private notes", "wiki", []string{"notes"}, aliceKey),
		doc("shared-bob", "Shared with Bob", "wiki", []string{"runbook"}, aliceKey, bobKey),
		doc("shared-ops", "Shared with ops group", "wiki", []string{"runbook"}, aliceKey, opsKey),
		doc("raw-import", "Raw imported handbook", "raw", []string{"handbook"}, aliceKey),
	}
	for _, d := range docs {
		if err := client.Index(ctx, d); err != nil {
			t.Fatalf("index %s: %v", d.ID, err)
		}
	}
}

func ids(r *search.Result) []string {
	out := make([]string, 0, len(r.Hits))
	for _, h := range r.Hits {
		out = append(out, h.Document.ID)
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

// The one that matters: a member with no grants must see nothing, and must not
// be able to infer anything from the counts.
func TestSearchEnforcesACL(t *testing.T) {
	ctx := requireTypesense(t)
	seed(t, ctx)

	search4 := func(v search.Viewer) *search.Result {
		t.Helper()
		res, err := client.Search(ctx, v, search.Query{Text: "*", Status: domain.StatusActive, PerPage: 50})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		return res
	}

	t.Run("management sees nothing", func(t *testing.T) {
		res := search4(search.ViewerFor(domain.Management(domain.AuthToken, uuid.New())))
		if res.Found != 0 {
			t.Errorf("management found %d documents %v", res.Found, ids(res))
		}
	})

	t.Run("creator sees their own", func(t *testing.T) {
		res := search4(search.ViewerFor(domain.Actor{ID: alice}))
		if res.Found != 4 {
			t.Errorf("alice found %d, want 4 (%v)", res.Found, ids(res))
		}
	})

	t.Run("member sees only what is granted", func(t *testing.T) {
		res := search4(search.ViewerFor(domain.Actor{ID: bob}))
		got := ids(res)
		if res.Found != 1 || !contains(got, "shared-bob") {
			t.Errorf("bob found %d %v, want exactly shared-bob", res.Found, got)
		}
	})

	t.Run("group grants apply through membership", func(t *testing.T) {
		actor := domain.Actor{ID: bob, GroupIDs: []uuid.UUID{ops}}
		res := search4(search.ViewerFor(actor))
		got := ids(res)
		if res.Found != 2 || !contains(got, "shared-ops") {
			t.Errorf("bob-in-ops found %d %v, want shared-bob and shared-ops", res.Found, got)
		}
	})

	t.Run("a member with no grants sees nothing at all", func(t *testing.T) {
		stranger := domain.Actor{ID: uuid.New()}
		res := search4(search.ViewerFor(stranger))
		if res.Found != 0 || len(res.Hits) != 0 {
			t.Fatalf("stranger found %d documents %v -- the index is fully exposed",
				res.Found, ids(res))
		}
	})

	t.Run("counts and facets describe only visible documents", func(t *testing.T) {
		res := search4(search.ViewerFor(domain.Actor{ID: bob}))
		// Bob can see one wiki document. A facet reporting the true totals
		// would tell him how much he cannot see.
		for _, f := range res.Facets.Spaces {
			if f.Count > 1 {
				t.Errorf("space facet %s=%d leaks documents bob cannot open", f.Value, f.Count)
			}
			if f.Value == "raw" {
				t.Errorf("raw appears in bob's facets; he has no raw documents")
			}
		}
		for _, f := range res.Facets.Tags {
			if f.Value == "notes" || f.Value == "handbook" {
				t.Errorf("tag facet %q leaks a document bob cannot open", f.Value)
			}
		}
	})
}

func TestSearchFiltersAndText(t *testing.T) {
	ctx := requireTypesense(t)
	seed(t, ctx)
	// Alice created everything seeded, so she sees all of it.
	all := search.ViewerFor(domain.Actor{ID: alice})

	run := func(q search.Query) []string {
		t.Helper()
		q.PerPage = 50
		res, err := client.Search(ctx, all, q)
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		return ids(res)
	}

	t.Run("by space", func(t *testing.T) {
		got := run(search.Query{Text: "*", Spaces: []domain.Space{domain.SpaceRaw}})
		if len(got) != 1 || got[0] != "raw-import" {
			t.Errorf("got %v, want [raw-import]", got)
		}
	})

	t.Run("by tag", func(t *testing.T) {
		got := run(search.Query{Text: "*", Tags: []string{"runbook"}})
		if len(got) != 2 {
			t.Errorf("got %v, want 2 runbooks", got)
		}
	})

	t.Run("full text matches the body", func(t *testing.T) {
		if got := run(search.Query{Text: "deployment"}); len(got) != 4 {
			t.Errorf("got %v, want all 4 (every body mentions deployment)", got)
		}
	})

	t.Run("typo tolerance", func(t *testing.T) {
		// This is the reason Typesense is here rather than Postgres FTS.
		if got := run(search.Query{Text: "deploymnet"}); len(got) == 0 {
			t.Error("a one-character typo returned nothing")
		}
	})

	t.Run("acl fields are never returned", func(t *testing.T) {
		res, err := client.Search(ctx, all, search.Query{Text: "*", PerPage: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Hits) == 0 {
			t.Fatal("no hits")
		}
		if len(res.Hits[0].Document.AclRead) != 0 {
			t.Error("acl_read was returned to the caller; that is the sharing graph")
		}
	})
}

func TestIndexRemoveRoundTrip(t *testing.T) {
	ctx := requireTypesense(t)
	d := doc("round-trip", "Round trip", "wiki", []string{"x"},
		domain.NewAclKey(domain.PrincipalUser, alice))

	if err := client.Index(ctx, d); err != nil {
		t.Fatalf("index: %v", err)
	}
	got, err := client.Get(ctx, d.ID)
	if err != nil || got == nil {
		t.Fatalf("get: %v (%v)", err, got)
	}
	if got.Title != d.Title || len(got.AclRead) != 1 {
		t.Errorf("round trip lost fields: %+v", got)
	}

	if err := client.Remove(ctx, d.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got, err := client.Get(ctx, d.ID); err != nil || got != nil {
		t.Errorf("document still present after removal: %v (%v)", got, err)
	}

	t.Run("removing an unindexed id is not an error", func(t *testing.T) {
		// The outbox delivers at-least-once, so this happens in normal operation.
		if err := client.Remove(ctx, "never-existed"); err != nil {
			t.Errorf("remove of a missing document failed: %v", err)
		}
	})
}

// A reindex must never leave a window where searches return nothing.
func TestReindexSwapsAtomically(t *testing.T) {
	ctx := requireTypesense(t)
	seed(t, ctx)
	// Alice created everything seeded, so she sees all of it.
	all := search.ViewerFor(domain.Actor{ID: alice})

	before, err := client.Search(ctx, all, search.Query{Text: "*", PerPage: 50})
	if err != nil {
		t.Fatal(err)
	}
	if before.Found == 0 {
		t.Fatal("nothing indexed to begin with")
	}

	rebuilt, err := client.PrepareReindex(ctx)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}

	// While the rebuild is in progress the alias still serves the old data.
	during, err := client.Search(ctx, all, search.Query{Text: "*", PerPage: 50})
	if err != nil {
		t.Fatal(err)
	}
	if during.Found != before.Found {
		t.Errorf("search changed mid-rebuild: %d then %d", before.Found, during.Found)
	}

	fresh := []search.IndexedDocument{
		doc("rebuilt-1", "Rebuilt one", "wiki", nil, domain.NewAclKey(domain.PrincipalUser, alice)),
		doc("rebuilt-2", "Rebuilt two", "wiki", nil, domain.NewAclKey(domain.PrincipalUser, alice)),
	}
	indexed, failures, err := client.IndexBatch(ctx, rebuilt, fresh)
	if err != nil {
		t.Fatalf("bulk index: %v", err)
	}
	if indexed != 2 || len(failures) != 0 {
		t.Fatalf("indexed %d, failures %v", indexed, failures)
	}

	if err := client.PromoteReindex(ctx, rebuilt); err != nil {
		t.Fatalf("promote: %v", err)
	}

	after, err := client.Search(ctx, all, search.Query{Text: "*", PerPage: 50})
	if err != nil {
		t.Fatal(err)
	}
	if after.Found != 2 {
		t.Errorf("after promotion found %d %v, want the 2 rebuilt documents", after.Found, ids(after))
	}
}

// Shared with Everyone is shared with every person: anyone whose groups carry
// the built-in group finds it, and management, which has no keys, does not.
func TestEveryoneGrantsReachEveryPerson(t *testing.T) {
	ctx := requireTypesense(t)
	seed(t, ctx)
	everyone := doc("everyone-handbook", "Company handbook", "wiki", []string{"handbook"},
		domain.NewAclKey(domain.PrincipalUser, alice),
		domain.NewAclKey(domain.PrincipalGroup, domain.EveryoneGroupID))
	if err := client.Index(ctx, everyone); err != nil {
		t.Fatalf("index: %v", err)
	}

	stranger := domain.Actor{ID: uuid.New(), GroupIDs: []uuid.UUID{domain.EveryoneGroupID}}
	res, err := client.Search(ctx, search.ViewerFor(stranger), search.Query{Text: "*", PerPage: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res); res.Found != 1 || !contains(got, "everyone-handbook") {
		t.Errorf("a person found %d %v, want only what Everyone was given", res.Found, got)
	}

	res, err = client.Search(ctx, search.ViewerFor(domain.Management(domain.AuthToken, uuid.New())),
		search.Query{Text: "*", PerPage: 50})
	if err != nil {
		t.Fatal(err)
	}
	if res.Found != 0 {
		t.Errorf("management found %d", res.Found)
	}
}
