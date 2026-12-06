package search_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/search"
)

// gate answers as Postgres would, from a fixed set.
type gate struct {
	readable map[uuid.UUID]bool
	err      error
}

func (g gate) FoldersUnder(_ context.Context, folder string) ([]string, error) {
	return []string{folder}, nil
}

func (g gate) Readable(_ context.Context, _ domain.Actor, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	if g.err != nil {
		return nil, g.err
	}
	out := map[uuid.UUID]bool{}
	for _, id := range ids {
		if g.readable[id] {
			out[id] = true
		}
	}
	return out, nil
}

// A hit Postgres no longer agrees with is withheld, and the counts on the page
// are told about it: a tag only the withheld document carried disappears from
// the facets rather than naming it.
func TestTheSearcherWithholdsHitsPostgresDoesNotConfirm(t *testing.T) {
	ctx := requireTypesense(t)
	carol := uuid.New()
	carolKey := domain.NewAclKey(domain.PrincipalUser, carol)
	kept, revoked := uuid.New(), uuid.New()
	for _, d := range []search.IndexedDocument{
		doc(kept.String(), "Gate kept", "wiki", []string{"gate-runbook"}, carolKey),
		doc(revoked.String(), "Gate revoked", "wiki", []string{"gate-runbook", "gate-payroll"}, carolKey),
	} {
		if err := client.Index(ctx, d); err != nil {
			t.Fatalf("index: %v", err)
		}
	}
	t.Cleanup(func() {
		_ = client.Remove(context.Background(), kept.String())
		_ = client.Remove(context.Background(), revoked.String())
	})

	searcher := search.NewSearcher(client, gate{readable: map[uuid.UUID]bool{kept: true}}, nil)
	res, err := searcher.Search(ctx, domain.Actor{ID: carol}, search.Query{Text: "*", PerPage: 50})
	if err != nil {
		t.Fatalf("search: %v", err)
	}

	if got := ids(res); len(got) != 1 || got[0] != kept.String() {
		t.Fatalf("hits = %v, want only %s", got, kept)
	}
	if res.Found != 1 {
		t.Errorf("found = %d, want 1", res.Found)
	}
	tags := map[string]int{}
	for _, f := range res.Facets.Tags {
		tags[f.Value] = f.Count
	}
	if tags["gate-runbook"] != 1 {
		t.Errorf("gate-runbook counts %d, want 1", tags["gate-runbook"])
	}
	if _, ok := tags["gate-payroll"]; ok {
		t.Errorf("a tag only the withheld document carried is still a facet: %v", res.Facets.Tags)
	}
}

// If Postgres cannot be asked, nothing is shown: an unconfirmed hit is exactly
// what the gate exists to stop.
func TestTheSearcherFailsClosedWhenItCannotConfirm(t *testing.T) {
	ctx := requireTypesense(t)
	dave := uuid.New()
	id := uuid.New()
	if err := client.Index(ctx, doc(id.String(), "Unconfirmable", "wiki", nil, domain.NewAclKey(domain.PrincipalUser, dave))); err != nil {
		t.Fatalf("index: %v", err)
	}
	t.Cleanup(func() { _ = client.Remove(context.Background(), id.String()) })

	searcher := search.NewSearcher(client, gate{err: errors.New("database down")}, nil)
	if res, err := searcher.Search(ctx, domain.Actor{ID: dave}, search.Query{Text: "*", PerPage: 50}); err == nil {
		t.Fatalf("search answered %v without confirming", ids(res))
	}
}

// noFolders is a gate for an instance where no folder holds a page.
type noFolders struct{ gate }

func (noFolders) FoldersUnder(context.Context, string) ([]string, error) { return nil, nil }

// A search within a folder that holds nothing still asks the index, as one
// within a folder of pages the actor cannot read does: answering at once
// would say, by how long it took, which folders exist.
func TestASearchInAFolderThatHoldsNothingStillAsksTheIndex(t *testing.T) {
	var asked atomic.Int32
	index := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"found":0,"hits":[],"facet_counts":[]}]}`))
	}))
	t.Cleanup(index.Close)
	c := search.New(search.Config{URL: index.URL, APIKey: "k", Alias: "codna_nofolders"})
	searcher := search.NewSearcher(c, noFolders{}, nil)
	res, _ := searcher.Search(context.Background(), domain.Actor{ID: uuid.New()},
		search.Query{Text: "salaries", Path: "hr/payroll", PerPage: 10})
	if asked.Load() == 0 {
		t.Error("the index was not asked")
	}
	if res != nil && len(res.Hits) != 0 {
		t.Errorf("hits in a folder that holds nothing: %+v", res.Hits)
	}
}
