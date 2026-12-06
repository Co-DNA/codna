package meaning_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/indexer"
	"github.com/Co-DNA/codna/internal/meaning"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

// Search by meaning end to end (docs/adr/0064), against real Postgres and a
// real search engine, with a stand-in for Gemini that knows three subjects by
// their words in English and Georgian.

var (
	st      *store.Store
	authSvc *auth.Service
	mgmt    = domain.Management(domain.AuthCLI, uuid.Nil)
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "meaning")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping meaning tests: %v\n", err)
		os.Exit(m.Run())
	}
	st = s
	authSvc = auth.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

// gemini stands in for the embedding model: a text about money is near any
// other about money, whatever its language.
type gemini struct {
	mu     sync.Mutex
	calls  int
	texts  []string
	refuse string // a text containing this is refused
}

func (g *gemini) subject(text string) int {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "refund") || strings.Contains(lower, "reimburse") || strings.Contains(lower, "დაბრუნება"):
		return 0
	case strings.Contains(lower, "canteen") || strings.Contains(lower, "soup") || strings.Contains(lower, "სადილი"):
		return 1
	}
	return 9
}

func (g *gemini) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Requests []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"requests"`
		}
		_ = json.Unmarshal(raw, &body)
		g.mu.Lock()
		g.calls++
		type embedding struct {
			Values []float32 `json:"values"`
		}
		out := struct {
			Embeddings []embedding `json:"embeddings"`
		}{}
		refused := false
		for _, req := range body.Requests {
			text := req.Content.Parts[0].Text
			g.texts = append(g.texts, text)
			if g.refuse != "" && strings.Contains(text, g.refuse) {
				refused = true
			}
			v := make([]float32, model.EmbeddingDims)
			v[g.subject(text)] = 1
			out.Embeddings = append(out.Embeddings, embedding{Values: v})
		}
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if refused {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"this text cannot be embedded"}}`)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv
}

type harness struct {
	svc      *meaning.Service
	models   *model.Service
	docs     *document.Service
	searcher *search.Searcher
	client   *search.Client
	indexer  *indexer.Indexer
	gemini   *gemini
	ana, ben domain.Actor
}

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(ctx(), mgmt, name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := authSvc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.Via = domain.AuthSession
	return a
}

// setup is an instance with a Gemini key and a model budget, Ana and Ben,
// and search by meaning off, as every instance starts.
func setup(t *testing.T) *harness {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	url := os.Getenv("TYPESENSE_URL")
	if url == "" {
		url = "http://127.0.0.1:8108"
	}
	key := os.Getenv("TYPESENSE_API_KEY")
	if key == "" {
		key = "codna_dev_typesense_key"
	}
	client := search.New(search.Config{URL: url, APIKey: key, Alias: fmt.Sprintf("codna_meaning_%d", time.Now().UnixNano())})
	if err := client.Ensure(ctx()); err != nil {
		t.Skipf("no search engine available: %v", err)
	}
	t.Cleanup(func() {
		_ = client.DropPassages(context.Background())
		_ = client.Drop(context.Background())
	})

	box, err := secrets.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	g := &gemini{}
	models := model.New(st, box, model.WithBaseURLs(map[string]string{model.Gemini: g.serve(t).URL}))
	if err := models.SetKey(ctx(), mgmt, model.Gemini, "g-key"); err != nil {
		t.Fatal(err)
	}
	budget := int64(1000)
	if _, err := models.Set(ctx(), mgmt, model.Change{BudgetCents: &budget}); err != nil {
		t.Fatal(err)
	}
	docs := document.New(st)
	ix := indexer.New(st, client)
	svc := meaning.New(st, models, client, ix, nil)
	searcher := search.NewSearcher(client, docs, nil)
	searcher.SetMeaning(svc)
	// Settings outlive a reset of the test database: start as a new
	// instance does, off, with the default model and distance.
	off, standard, within := false, "", meaning.DefaultWithin
	if _, err := svc.Set(ctx(), mgmt, &off, &standard, &within); err != nil {
		t.Fatal(err)
	}
	return &harness{svc: svc, models: models, docs: docs, searcher: searcher, client: client, indexer: ix, gemini: g,
		ana: person(t, "ana"), ben: person(t, "ben")}
}

// page writes a wiki page of Ana's and indexes it, as the outbox would.
func (h *harness) page(t *testing.T, path, title, content string) document.Document {
	t.Helper()
	d, err := h.docs.Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceWiki, Path: path, Title: title, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.indexer.Reindex(ctx(), d.ID); err != nil {
		t.Fatal(err)
	}
	return d
}

func (h *harness) find(t *testing.T, as domain.Actor, text string) []search.Hit {
	t.Helper()
	res, err := h.searcher.Search(ctx(), as, search.Query{Text: text, Status: domain.StatusActive})
	if err != nil {
		t.Fatalf("search %q: %v", text, err)
	}
	return res.Hits
}

const georgian = "თანხის დაბრუნება გაუქმებული გეგმისთვის" // "money back for a cancelled plan"

func TestMeaningIsSwitchedOnByManagementAndPagesAreEmbeddedInTheBackground(t *testing.T) {
	h := setup(t)
	refunds := h.page(t, "billing", "Pro rata reimbursement", "How it works.\n\n## Annual plans\n\nA refund for the unused months.\n")
	h.page(t, "office", "Canteen", "Soup on Mondays.\n")

	// Off, as every instance starts: nothing is embedded, nothing is sent,
	// and a Georgian question finds nothing in English pages.
	if n, err := h.svc.EmbedDue(ctx()); err != nil || n != 0 || h.gemini.calls != 0 {
		t.Fatalf("embedding ran while off: %d, %v, %d calls", n, err, h.gemini.calls)
	}
	if hits := h.find(t, h.ana, georgian); len(hits) != 0 || h.gemini.calls != 0 {
		t.Fatalf("while off: %d hits, %d calls to the model", len(hits), h.gemini.calls)
	}
	status, err := h.svc.Status(ctx())
	if err != nil || status.On || status.Pages != 2 || status.Embedded != 0 || status.Model != model.DefaultEmbeddingModel || status.Cannot != "" {
		t.Fatalf("status while off = %+v, %v", status, err)
	}

	// Only management switches it.
	on := true
	if _, err := h.svc.Set(ctx(), h.ana, &on, nil, nil); err == nil {
		t.Fatal("a person switched search by meaning on")
	}
	if status, err = h.svc.Set(ctx(), mgmt, &on, nil, nil); err != nil || !status.On {
		t.Fatalf("management switches it on: %+v, %v", status, err)
	}

	// The worker embeds what is there: each page's passages, with its title.
	if n, err := h.svc.EmbedDue(ctx()); err != nil || n != 2 {
		t.Fatalf("the first pass embedded %d pages, %v", n, err)
	}
	sent := strings.Join(h.gemini.texts, "\n---\n")
	for _, want := range []string{"title: Pro rata reimbursement | text: How it works.", "title: Pro rata reimbursement | text: Annual plans\n\nA refund for the unused months.", "title: Canteen | text: Soup on Mondays."} {
		if !strings.Contains(sent, want) {
			t.Errorf("the model was not sent %q:\n%s", want, sent)
		}
	}
	if n, err := h.svc.EmbedDue(ctx()); err != nil || n != 0 {
		t.Errorf("a second pass, with nothing changed, embedded %d pages, %v", n, err)
	}
	status, err = h.svc.Status(ctx())
	if err != nil || status.Embedded != 2 || status.Failed != 0 || len(status.Uses) != 1 || status.Uses[0].Purpose != model.EmbedPages || status.Uses[0].CostMicros <= 0 {
		t.Fatalf("status after embedding = %+v, %v", status, err)
	}

	// Now the Georgian question finds the English page, by its meaning, and
	// shows the passage that matched. Ben, who cannot read it, finds nothing.
	hits := h.find(t, h.ana, georgian)
	if len(hits) != 1 || hits[0].Document.ID != refunds.ID.String() || !hits[0].ByMeaning || !strings.Contains(hits[0].Snippet, "refund for the unused months") {
		t.Fatalf("ana's search by meaning = %+v", hits)
	}
	if hits := h.find(t, h.ben, georgian); len(hits) != 0 {
		t.Errorf("ben found a page he cannot read: %+v", hits)
	}
	// The same query asked again is remembered, and costs nothing more.
	calls := h.gemini.calls
	h.find(t, h.ana, georgian)
	if h.gemini.calls != calls {
		t.Errorf("the same query was embedded twice")
	}
	if spent, _ := h.models.Settings(ctx()); spent.SpentMicros <= 0 {
		t.Errorf("embedding was not counted against the month's budget: %d", spent.SpentMicros)
	}

	// A page whose text or title changes waits to be embedded again, and
	// only it: each passage is embedded with its page's title.
	if _, err := h.docs.Update(ctx(), h.ana, refunds.ID.String(), document.UpdateInput{
		Title: ptr("Lunch"), Content: ptr("Everything about the canteen now: soup.\n"), ExpectedVersion: &refunds.Version,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.indexer.Reindex(ctx(), refunds.ID); err != nil {
		t.Fatal(err)
	}
	if status, _ := h.svc.Status(ctx()); status.Embedded != 1 {
		t.Errorf("after one page changed, %d of 2 count as embedded", status.Embedded)
	}
	if n, err := h.svc.EmbedDue(ctx()); err != nil || n != 1 {
		t.Fatalf("the changed page was embedded again: %d, %v", n, err)
	}
	if hits := h.find(t, h.ana, georgian); len(hits) != 0 {
		t.Errorf("the page no longer about refunds is still found by that meaning: %+v", hits)
	}

	// Switched off, searches go by words alone and nothing is sent.
	off := false
	if _, err := h.svc.Set(ctx(), mgmt, &off, nil, nil); err != nil {
		t.Fatal(err)
	}
	calls = h.gemini.calls
	if hits := h.find(t, h.ana, "სადილი"); len(hits) != 0 || h.gemini.calls != calls {
		t.Errorf("while off again: %d hits, %d more calls", len(hits), h.gemini.calls-calls)
	}
}

func ptr[T any](v T) *T { return &v }

// Without a budget it cannot be switched on; a page the model refuses keeps
// why and does not stop the rest; and how close counts is management's.
func TestMeaningNeedsABudgetAndKeepsWhyAPageFailed(t *testing.T) {
	h := setup(t)
	h.page(t, "billing", "Refund policy", "A refund in full within 30 days.\n")
	h.page(t, "legal", "Forbidden", "This page holds FORBIDDEN-TEXT the model refuses.\n")

	on, none, some := true, int64(0), int64(1000)
	if _, err := h.models.Set(ctx(), mgmt, model.Change{BudgetCents: &none}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Set(ctx(), mgmt, &on, nil, nil); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("switched on with no budget: %v", err)
	}
	if _, err := h.models.Set(ctx(), mgmt, model.Change{BudgetCents: &some}); err != nil {
		t.Fatal(err)
	}
	other := "openai/text-embedding-3-small"
	if _, err := h.svc.Set(ctx(), mgmt, &on, &other, nil); err == nil {
		t.Fatal("switched on with a model that is not Gemini's")
	}
	if _, err := h.svc.Set(ctx(), mgmt, &on, nil, nil); err != nil {
		t.Fatal(err)
	}

	h.gemini.refuse = "FORBIDDEN-TEXT"
	// The refused page stops this pass; the next goes on to the others, and
	// the refused one waits an hour.
	for range 3 {
		if _, err := h.svc.EmbedDue(ctx()); err != nil {
			t.Fatal(err)
		}
	}
	status, err := h.svc.Status(ctx())
	if err != nil || status.Embedded != 1 || status.Failed != 1 || !strings.Contains(status.LastError, "cannot be embedded") {
		t.Fatalf("status with one page refused = %+v, %v", status, err)
	}
	if hits := h.find(t, h.ana, georgian); len(hits) != 1 || hits[0].Document.Title != "Refund policy" {
		t.Errorf("the page that was embedded is found: %+v", hits)
	}

	// How close counts is a setting: at a distance of almost nothing, only
	// the same vector is close, which a query about refunds still is here.
	tight, loose := 0.0001, 2.0
	if _, err := h.svc.Set(ctx(), mgmt, nil, nil, &loose); err == nil {
		t.Error("a distance of 2 was accepted")
	}
	if status, err := h.svc.Set(ctx(), mgmt, nil, nil, &tight); err != nil || status.Within != tight {
		t.Fatalf("set within: %+v, %v", status, err)
	}
}
