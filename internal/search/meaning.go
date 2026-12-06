package search

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"
)

// Search by meaning (docs/adr/0064). Where it is on, a search asks twice:
// the words, as always, and the query's vector against the passages the
// person can read. The two are merged by how close a page's passage is and
// whether the page has the query's words, so a page found both ways comes
// first. A search never fails for want of a vector: when the query cannot be
// embedded, or the passages cannot be asked, it answers by words alone.

// Meaning is what makes a query's vector, where search by meaning is on.
type Meaning interface {
	// QueryVector is the vector of a query and the distance within which a
	// passage counts as close to it; ok is false when search by meaning is
	// off, or the query could not be embedded now.
	QueryVector(ctx context.Context, text string) (vector []float32, within float32, ok bool)
}

const (
	// blendDepth is how many of each list are merged: the best fifty by
	// words and the best fifty by meaning. Past what they make together, a
	// search goes on by words alone.
	blendDepth = 50
	// wordsCount is what having every word of the query adds to a page's
	// score, for the first of the word results. A passage's closeness runs
	// from 1, the same as the query, to 0 at the distance past which it is
	// left out; so the words count as a quarter of that. A page that only
	// has the words comes after one whose passage is plainly about the
	// query, and before one that is barely close enough.
	wordsCount = 0.25
	// wordsFade is how fast the word results count for less down their own
	// list: the eleventh counts half of the first.
	wordsFade = 10
	// rawFarther is how much farther raw material counts than it measures.
	// Raw is the evidence: transcripts, mail, imports. A question in a
	// person's own words lies a little closer to talk in the same words than
	// to the page written from it, and an hour's transcript has many
	// passages to be close with; between two pages about as close, the one
	// somebody wrote comes first.
	rawFarther = 0.03
	// passageSnippet is how much of the passage that matched is shown.
	passageSnippet = 240
)

// SetMeaning gives the searcher what embeds queries. Without it, or while it
// says no, search is by words alone.
func (s *Searcher) SetMeaning(m Meaning) { s.meaning = m }

// blend runs q by words and by meaning and merges the two, or answers ok
// false when there is nothing to merge and the search should go by words
// alone: meaning is off, the query is empty, or no passage is close.
func (s *Searcher) blend(ctx context.Context, v Viewer, q Query) (*Result, bool, error) {
	text := strings.TrimSpace(q.Text)
	if s.meaning == nil || q.WordsOnly || text == "" || text == "*" {
		return nil, false, nil
	}
	perPage, page := q.PerPage, q.Page
	if perPage <= 0 {
		perPage = 10
	}
	if page <= 0 {
		page = 1
	}
	start := (page - 1) * perPage
	if start >= 2*blendDepth {
		return nil, false, nil // past anything the two lists could make
	}
	vector, within, ok := s.meaning.QueryVector(ctx, text)
	if !ok {
		return nil, false, nil
	}
	near, err := s.client.Nearest(ctx, v, q, vector, blendDepth, within)
	if err != nil {
		s.log.Warn("search by meaning failed; answering by words", "error", err)
		return nil, false, nil
	}
	if len(near) == 0 {
		return nil, false, nil
	}

	words := q
	words.Page, words.PerPage = 1, blendDepth
	byWords, err := s.client.Search(ctx, v, words)
	if err != nil {
		return nil, false, err
	}

	// The pages found by meaning that the words did not find are fetched
	// from the pages' collection, through the same filter as any search.
	have := make(map[string]int, len(byWords.Hits))
	for i, h := range byWords.Hits {
		have[h.Document.ID] = i
	}
	var missing []string
	for _, n := range near {
		if _, ok := have[n.DocumentID]; !ok {
			missing = append(missing, n.DocumentID)
		}
	}
	fetched, err := s.client.ByIDs(ctx, v, q, missing)
	if err != nil {
		s.log.Warn("search by meaning failed; answering by words", "error", err)
		return nil, false, nil
	}
	byID := make(map[string]IndexedDocument, len(fetched))
	for _, d := range fetched {
		byID[d.ID] = d
	}

	type scored struct {
		hit   Hit
		score float64
		order int
	}
	merged := make([]scored, 0, len(byWords.Hits)+len(missing))
	at := map[string]int{}
	for i, h := range byWords.Hits {
		at[h.Document.ID] = len(merged)
		merged = append(merged, scored{hit: h, score: wordsScore(h, i), order: len(merged)})
	}
	onlyByMeaning := 0
	for _, n := range near {
		if j, ok := at[n.DocumentID]; ok {
			m := &merged[j]
			m.score += closeness(n.Distance, within, m.hit.Document.Space)
			if !hasAllWords(m.hit) {
				// Found by what it means, with a word or two of the query
				// somewhere in it: the passage says more than the word.
				m.hit.Snippet, m.hit.ByMeaning = passageShown(n.Passage), true
			}
			continue
		}
		doc, ok := byID[n.DocumentID]
		if !ok {
			continue // a filter of the query's left it out, or it is gone
		}
		onlyByMeaning++
		at[n.DocumentID] = len(merged)
		merged = append(merged, scored{
			hit:   Hit{Document: doc, Snippet: passageShown(n.Passage), ByMeaning: true},
			score: closeness(n.Distance, within, doc.Space), order: len(merged),
		})
	}
	if onlyByMeaning == 0 && len(byWords.Hits) > 0 && start+perPage > len(merged) && byWords.Found > len(byWords.Hits) {
		return nil, false, nil // nothing meaning adds, and the words have more pages than were merged
	}
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].score != merged[j].score {
			return merged[i].score > merged[j].score
		}
		return merged[i].order < merged[j].order
	})
	if start >= len(merged) {
		return nil, false, nil // past what was merged: the words go on alone
	}

	out := &Result{Page: page, TookMs: byWords.TookMs, Found: byWords.Found + onlyByMeaning}
	out.Facets = byWords.Facets
	for _, m := range merged[start:min(start+perPage, len(merged))] {
		out.Hits = append(out.Hits, m.hit)
	}
	return out, true, nil
}

// hasAllWords says whether a page found by words has every word of the query.
// Where no page has them all, the engine drops words until some page matches,
// and answers pages with what is left: one common word of a question's five,
// or three of them scattered through an hour's transcript. That is the best a
// search by words can do, and no sign the page is about the query.
func hasAllWords(h Hit) bool { return h.Coverage <= 0 || h.Coverage >= 1 }

// wordsScore is what a page's place among the word results adds to its
// score: wordsCount for the first page that has every word of the query, less
// down the list, and nothing for a page that has only some of them.
func wordsScore(h Hit, place int) float64 {
	if !hasAllWords(h) {
		return 0
	}
	return wordsCount / (1 + float64(place)/wordsFade)
}

// closeness is what a page's nearest passage adds to its score: 1 for a
// passage the same as the query, 0 for one at the distance past which
// passages are left out. Raw material counts as rawFarther farther.
func closeness(distance, within float32, space string) float64 {
	if within <= 0 {
		return 0
	}
	d := float64(distance)
	if space == "raw" {
		d += rawFarther
	}
	return max(0, 1-d/float64(within))
}

// passageShown is a passage as a hit shows it: its text on one line, the
// headings it carried first, cut to a snippet's length.
func passageShown(passage string) string {
	text := strings.Join(strings.Fields(passage), " ")
	if utf8.RuneCountInString(text) <= passageSnippet {
		return text
	}
	r := []rune(text)
	return strings.TrimSpace(string(r[:passageSnippet])) + "…"
}
