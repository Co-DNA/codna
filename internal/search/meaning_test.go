package search_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/search"
)

func TestAPageIsCutIntoPassagesAtItsHeadings(t *testing.T) {
	long := strings.Repeat("A sentence about the first thing, long enough to count. ", 40)
	page := "Opening lines of the page.\n\n# Refunds\n\nIn full within 30 days.\n\n## Annual plans\n\nPro rata after that.\n\n```\n# not a heading\n```\n\n# Long\n\n" +
		long + "\n\n" + long + "\n"
	got := search.Passages(page)
	if len(got) < 5 {
		t.Fatalf("%d passages, want the opening, two short sections and a long one cut in two:\n%q", len(got), got)
	}
	if got[0] != "Opening lines of the page." {
		t.Errorf("the opening passage = %q", got[0])
	}
	if got[1] != "Refunds\n\nIn full within 30 days." {
		t.Errorf("a section's passage = %q, want its heading first", got[1])
	}
	// A passage says what it is about on its own: the headings above it.
	if !strings.HasPrefix(got[2], "Refunds > Annual plans\n\nPro rata after that.") || !strings.Contains(got[2], "# not a heading") {
		t.Errorf("a subsection's passage = %q, want both headings, and a fenced line kept as text", got[2])
	}
	for _, p := range got[3:] {
		if !strings.HasPrefix(p, "Long\n\n") || len(p) > 2*1600+200 {
			t.Errorf("a long section's passage starts %q and is %d bytes", p[:20], len(p))
		}
	}

	// A page with nothing to speak of is one passage, so its title alone can
	// still be found.
	if got := search.Passages("  \n"); len(got) != 1 {
		t.Errorf("an empty page = %q, want one passage", got)
	}
}

// vector is a unit vector with the given weight on each axis: pages on one
// subject share an axis, whatever words they use.
func vector(weights map[int]float32) []float32 {
	v := make([]float32, search.VectorDims)
	var sum float64
	for i, w := range weights {
		v[i] = w
		sum += float64(w) * float64(w)
	}
	norm := float32(math.Sqrt(sum))
	for i := range weights {
		v[i] /= norm
	}
	return v
}

// meanings answers each query with a vector the test chose, as an embedding
// model would; a query it does not know cannot be embedded.
type meanings struct {
	of     map[string][]float32
	within float32
}

func (m meanings) QueryVector(_ context.Context, text string) ([]float32, float32, bool) {
	v, ok := m.of[text]
	return v, m.within, ok
}

// Where search by meaning is on, a query finds a page that says the same in
// other words, or another language; only among what the person can read, and
// only when it is close enough.
func TestSearchFindsAPageByItsMeaning(t *testing.T) {
	ctx := requireTypesense(t)
	if err := client.EnsurePassages(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.DropPassages(context.Background()) })

	carol, dave := uuid.New(), uuid.New()
	carolKey, daveKey := domain.NewAclKey(domain.PrincipalUser, carol), domain.NewAclKey(domain.PrincipalUser, dave)
	refunds, menu, secret := uuid.New(), uuid.New(), uuid.New()
	const money, food = 0, 1 // what a page is about

	pages := []struct {
		doc     search.IndexedDocument
		passage string
		about   map[int]float32
	}{
		{doc(refunds.String(), "Pro rata reimbursement", "wiki", []string{"meaning-billing"}, carolKey), "Pro rata reimbursement\n\nAnnual plans are paid back for the unused months.", map[int]float32{money: 1}},
		{doc(menu.String(), "Canteen menu", "wiki", []string{"meaning-office"}, carolKey), "Canteen menu\n\nSoup on Mondays.", map[int]float32{food: 1}},
		{doc(secret.String(), "Reimbursement exceptions", "wiki", []string{"meaning-billing"}, daveKey), "Reimbursement exceptions\n\nWho gets more back.", map[int]float32{money: 1}},
	}
	for _, p := range pages {
		if err := client.Index(ctx, p.doc); err != nil {
			t.Fatal(err)
		}
		if err := client.ReplacePassages(ctx, p.doc, []string{p.passage}, [][]float32{vector(p.about)}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, p := range pages {
			_ = client.Remove(context.Background(), p.doc.ID)
		}
	})

	all := gate{readable: map[uuid.UUID]bool{refunds: true, menu: true, secret: true}}
	searcher := search.NewSearcher(client, all, nil)
	asCarol := domain.Actor{ID: carol}
	const georgian = "თანხის დაბრუნება გაუქმებული გეგმისთვის" // "money back for a cancelled plan"

	// By words alone, a Georgian question finds nothing in English pages.
	res, err := searcher.Search(ctx, asCarol, search.Query{Text: georgian, Status: domain.StatusActive})
	if err != nil || len(res.Hits) != 0 {
		t.Fatalf("by words alone: %v, %v", ids(res), err)
	}

	searcher.SetMeaning(meanings{within: 0.45, of: map[string][]float32{
		georgian:        vector(map[int]float32{money: 1, food: 0.1}),
		"reimbursement": vector(map[int]float32{money: 1}),
		"weather":       vector(map[int]float32{7: 1}),
	}})

	// By meaning it finds the page about refunds: not the canteen's, which is
	// not close enough, nor Dave's, which Carol cannot read.
	res, err = searcher.Search(ctx, asCarol, search.Query{Text: georgian, Status: domain.StatusActive})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res); len(got) != 1 || got[0] != refunds.String() {
		t.Fatalf("by meaning: %v, want only the refunds page", got)
	}
	hit := res.Hits[0]
	if !hit.ByMeaning || !strings.Contains(hit.Snippet, "paid back for the unused months") || res.Found != 1 {
		t.Errorf("the hit: by meaning %v, snippet %q, found %d", hit.ByMeaning, hit.Snippet, res.Found)
	}

	// A page found by its words and by its meaning is found once, by its
	// words, with the match marked as ever.
	res, err = searcher.Search(ctx, asCarol, search.Query{Text: "reimbursement", Status: domain.StatusActive})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res); len(got) != 1 || got[0] != refunds.String() || res.Hits[0].ByMeaning || !strings.Contains(res.Hits[0].Snippet, "<mark>") {
		t.Errorf("by both: %v, by meaning %v, snippet %q", got, res.Hits[0].ByMeaning, res.Hits[0].Snippet)
	}

	// A query's other filters hold for what meaning finds too.
	res, err = searcher.Search(ctx, asCarol, search.Query{Text: georgian, Status: domain.StatusActive, Tags: []string{"meaning-office"}})
	if err != nil || len(res.Hits) != 0 {
		t.Errorf("by meaning, among pages tagged for the office: %v, %v", ids(res), err)
	}

	// Nothing close, and a query that cannot be embedded, are searches by
	// words: they find nothing here, and do not fail.
	for _, q := range []string{"weather", "a query nobody embedded"} {
		if res, err := searcher.Search(ctx, asCarol, search.Query{Text: q, Status: domain.StatusActive}); err != nil || len(res.Hits) != 0 {
			t.Errorf("%q: %v, %v", q, ids(res), err)
		}
	}

	// Dave finds his own page, and not Carol's.
	res, err = searcher.Search(ctx, domain.Actor{ID: dave}, search.Query{Text: georgian, Status: domain.StatusActive})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res); len(got) != 1 || got[0] != secret.String() {
		t.Errorf("dave, by meaning: %v, want only his page", got)
	}

	// A share taken back reaches the passages with the page's own entry: the
	// page is Dave's alone now, and Carol's search no longer finds it.
	taken := pages[0].doc
	taken.AclRead = []string{daveKey.String()}
	if err := client.Index(ctx, taken); err != nil {
		t.Fatal(err)
	}
	if err := client.SyncPassages(ctx, taken); err != nil {
		t.Fatal(err)
	}
	res, err = searcher.Search(ctx, asCarol, search.Query{Text: georgian, Status: domain.StatusActive})
	if err != nil || len(res.Hits) != 0 {
		t.Errorf("after the share was taken back: %v, %v", ids(res), err)
	}

	// A deleted page's passages go with it.
	if err := client.RemovePassages(ctx, secret.String()); err != nil {
		t.Fatal(err)
	}
	near, err := client.Nearest(ctx, search.ViewerFor(domain.Actor{ID: dave}), search.Query{Status: domain.StatusActive}, vector(map[int]float32{money: 1}), 10, 0.45)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range near {
		if n.DocumentID == secret.String() {
			t.Error("a removed page's passage is still found")
		}
	}
}

// A question in ordinary words shares a common word or two with pages that
// are not about it: where no page has all its words, the word search finds
// those. Such a page is placed by its meaning alone, so it does not pass the
// pages closest to the question, as meeting transcripts with a few scattered
// words of a question once did. Between pages about as close, raw material
// comes after what somebody wrote. A page with every word of a query still
// leads those that are only a little close.
func TestAPageWithSomeWordsOfTheQueryDoesNotPassWhatMeaningFound(t *testing.T) {
	ctx := requireTypesense(t)
	if err := client.EnsurePassages(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.DropPassages(context.Background()) })

	carol := uuid.New()
	carolKey := domain.NewAclKey(domain.PrincipalUser, carol)
	const moving, talk = 3, 4 // what a page is about
	const tag = "meaning-moving"

	type page struct {
		id      uuid.UUID
		title   string
		space   string
		content string
		about   map[int]float32
	}
	pages := []page{
		// What the question is about, in English: closest, with no word of it.
		{uuid.New(), "An instance can run in the customer's cloud", "wiki", "The move, in order: deploy an empty instance, rehearse, then switch the address.", map[int]float32{moving: 1}},
		{uuid.New(), "Move runbook", "output", "Moving the instance from one host to the other, step by step.", map[int]float32{moving: 1, talk: 0.15}},
		{uuid.New(), "IT brief for the move", "output", "What we agreed: you set up the account, we deploy and copy the data in.", map[int]float32{moving: 1, talk: 0.3}},
		// Raw material a hair closer than the brief: it comes after it.
		{uuid.New(), "Call about the move", "raw", "We talked the move through on a call, host by host.", map[int]float32{moving: 1, talk: 0.25}},
		// Meeting transcripts: one common word of the question, and less close.
		{uuid.New(), "Meeting, 2 Nov", "raw", "კაი მოკლედ რას ვფიქრობ და მე როგორ ვიყენებ მოდი იმას გეტყვი", map[int]float32{moving: 1, talk: 0.6}},
		{uuid.New(), "Meeting, 22 Oct", "raw", "როგორ შეიძლება რომ ვიღაცეებს დავუნერგო თან და თან", map[int]float32{moving: 1, talk: 0.7}},
		{uuid.New(), "Meeting", "raw", "და როგორ უნდა გავაზიარო აბა ეს მითინგი", map[int]float32{moving: 1, talk: 0.8}},
	}
	readable := map[uuid.UUID]bool{}
	var order []string
	for _, p := range pages {
		d := doc(p.id.String(), p.title, p.space, []string{tag}, carolKey)
		d.Content = p.content
		if err := client.Index(ctx, d); err != nil {
			t.Fatal(err)
		}
		if err := client.ReplacePassages(ctx, d, []string{p.title + "\n\n" + p.content}, [][]float32{vector(p.about)}); err != nil {
			t.Fatal(err)
		}
		readable[p.id] = true
		order = append(order, p.id.String())
	}
	t.Cleanup(func() {
		for _, p := range pages {
			_ = client.Remove(context.Background(), p.id.String())
		}
	})
	titles := func(r *search.Result) []string {
		var out []string
		for _, h := range r.Hits {
			out = append(out, h.Document.Title)
		}
		return out
	}

	searcher := search.NewSearcher(client, gate{readable: readable}, nil)
	asCarol := domain.Actor{ID: carol}
	const question = "როგორ გადავიტანო ინსტანსი ახალ სერვერზე" // "how do I move the instance to a new server"
	const share = "როგორ გავაზიარო მითინგი"                    // "how do I share the meeting"
	query := func(text string) search.Query {
		return search.Query{Text: text, Status: domain.StatusActive, Tags: []string{tag}}
	}

	// By words alone the question finds only the transcripts, each by the one
	// word of its five they have.
	res, err := searcher.Search(ctx, asCarol, query(question))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 3 {
		t.Fatalf("by words alone: %v, want the three transcripts", titles(res))
	}
	for _, h := range res.Hits {
		if h.Coverage < 0.19 || h.Coverage > 0.21 {
			t.Errorf("%s has %.2f of the question's words, want a fifth", h.Document.Title, h.Coverage)
		}
	}

	searcher.SetMeaning(meanings{within: 0.45, of: map[string][]float32{
		question: vector(map[int]float32{moving: 1}),
		share:    vector(map[int]float32{talk: 1}),
	}})

	// With meaning, the pages come by how close they are: the three written
	// about the move, then the call, a hair closer than the brief but raw,
	// then the transcripts. Each is shown by the passage that matched: a
	// common word of the question is not what found it.
	res, err = searcher.Search(ctx, asCarol, query(question))
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res); strings.Join(got, ",") != strings.Join(order, ",") {
		t.Fatalf("the question found %q, want them as listed, closest and written first", titles(res))
	}
	for _, h := range res.Hits {
		if !h.ByMeaning || strings.Contains(h.Snippet, "<mark>") {
			t.Errorf("%s: by meaning %v, snippet %q", h.Document.Title, h.ByMeaning, h.Snippet)
		}
	}
	if res.Found != len(pages) {
		t.Errorf("found %d, want %d", res.Found, len(pages))
	}

	// A page that has every word of a query leads pages that are only a
	// little close, and is shown by its words: the last transcript has all
	// three of these.
	res, err = searcher.Search(ctx, asCarol, query(share))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) == 0 || res.Hits[0].Document.ID != pages[6].id.String() || res.Hits[0].ByMeaning || !strings.Contains(res.Hits[0].Snippet, "<mark>") {
		t.Errorf("%q found %q, want the transcript with all its words first, by its words", share, titles(res))
	}
}
