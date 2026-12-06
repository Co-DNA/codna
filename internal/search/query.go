package search

import (
	"context"
	"fmt"

	"github.com/typesense/typesense-go/v3/typesense/api"
	"github.com/typesense/typesense-go/v3/typesense/api/pointer"
)

// Hit is one search result.
type Hit struct {
	Document IndexedDocument
	// Snippet is the matching text with the match marked, or the excerpt when
	// the query had no text to highlight.
	Snippet string
	Score   int64
	// Coverage is the share of the query's words the page has, from above 0
	// to 1: the engine drops words from a query no page has all of, and a
	// page found by one word of five has a fifth of it. Zero when the engine
	// did not say, which counts as all of them.
	Coverage float64
	// ByMeaning says the page was found by what it means and not by its
	// words (docs/adr/0064): its snippet is then the passage that matched,
	// with nothing marked in it.
	ByMeaning bool
}

// Facet is one faceted value and its count.
type Facet struct {
	Value string
	Count int
}

// Result is a page of search results.
type Result struct {
	Hits   []Hit
	Found  int
	Page   int
	TookMs int
	Facets struct {
		Spaces []Facet
		Tags   []Facet
	}
}

// Search runs an ACL-filtered query against the index alone.
//
// The filter is applied by Typesense rather than by discarding results
// afterwards. Post-filtering alone would leave `Found`, the page size, and the
// facet counts describing documents the viewer cannot open -- a facet reading
// "security: 47" on a space they have no access to is itself a disclosure.
// The filter is only as current as the index, so nothing serves these results
// directly: Searcher confirms every hit against Postgres first.
func (c *Client) Search(ctx context.Context, v Viewer, q Query) (*Result, error) {
	perPage := q.PerPage
	if perPage <= 0 {
		perPage = 10
	}
	page := q.Page
	if page <= 0 {
		page = 1
	}

	text := q.Text
	if text == "" {
		text = "*"
	}

	params := &api.SearchCollectionParams{
		Q:       pointer.String(text),
		QueryBy: pointer.String("title,tags,content"),
		// Title beats tags beats body.
		QueryByWeights: pointer.String("5,3,1"),
		FacetBy:        pointer.String("space,tags"),
		MaxFacetValues: pointer.Int(20),
		PerPage:        pointer.Int(perPage),
		Page:           pointer.Int(page),
		// acl_read and acl_write are needed to filter and are nobody's
		// business to read: returning them would hand any member the full
		// sharing graph of every document they can see.
		ExcludeFields:           pointer.String("acl_read,acl_write"),
		HighlightFullFields:     pointer.String("title"),
		HighlightAffixNumTokens: pointer.Int(12),
		SnippetThreshold:        pointer.Int(40),
	}

	if filter := BuildFilter(v, q); filter != "" {
		params.FilterBy = pointer.String(filter)
	}
	if q.Text == "" || q.Text == "*" {
		// With no query there is no relevance to rank by, so fall back to
		// recency rather than whatever order the index happens to return.
		params.SortBy = pointer.String("updated_at:desc")
	}

	raw, err := c.ts.Collection(c.alias).Documents().Search(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	return toResult(raw)
}

func toResult(raw *api.SearchResult) (*Result, error) {
	out := &Result{}
	if raw == nil {
		return out, nil
	}
	if raw.Found != nil {
		out.Found = *raw.Found
	}
	if raw.Page != nil {
		out.Page = *raw.Page
	}
	if raw.SearchTimeMs != nil {
		out.TookMs = *raw.SearchTimeMs
	}

	if raw.Hits != nil {
		for _, h := range *raw.Hits {
			if h.Document == nil {
				continue
			}
			doc, err := decodeDocument(*h.Document)
			if err != nil {
				return nil, err
			}
			hit := Hit{Document: *doc, Snippet: doc.Excerpt}
			if h.TextMatch != nil {
				hit.Score = *h.TextMatch
			}
			if info := h.TextMatchInfo; info != nil && info.TokensMatched != nil && *info.TokensMatched > 0 {
				matched, dropped := float64(*info.TokensMatched), 0.0
				if info.NumTokensDropped != nil {
					dropped = float64(*info.NumTokensDropped)
				}
				hit.Coverage = matched / (matched + dropped)
			}
			if s := bestSnippet(h); s != "" {
				hit.Snippet = s
			}
			out.Hits = append(out.Hits, hit)
		}
	}

	if raw.FacetCounts != nil {
		for _, fc := range *raw.FacetCounts {
			if fc.FieldName == nil || fc.Counts == nil {
				continue
			}
			var facets []Facet
			for _, c := range *fc.Counts {
				f := Facet{}
				if c.Value != nil {
					f.Value = *c.Value
				}
				if c.Count != nil {
					f.Count = *c.Count
				}
				facets = append(facets, f)
			}
			switch *fc.FieldName {
			case "space":
				out.Facets.Spaces = facets
			case "tags":
				out.Facets.Tags = facets
			}
		}
	}
	return out, nil
}

// bestSnippet prefers a body match over a title match, since the title is
// already shown next to it.
func bestSnippet(h api.SearchResultHit) string {
	if h.Highlights == nil {
		return ""
	}
	var title string
	for _, hl := range *h.Highlights {
		if hl.Field == nil || hl.Snippet == nil {
			continue
		}
		if *hl.Field == "content" {
			return *hl.Snippet
		}
		if *hl.Field == "title" {
			title = *hl.Snippet
		}
	}
	return title
}
