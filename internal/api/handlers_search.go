package api

import (
	"net/http"
	"net/url"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/search"
)

func search_Query(q url.Values, r *http.Request) search.Query {
	query := search.Query{
		Text:    q.Get("q"),
		Path:    q.Get("path"),
		Tags:    splitCSV(q.Get("tags")),
		Page:    int(intParam(r, "page", 1)),
		PerPage: int(intParam(r, "per_page", 20)),
		// By words alone, where search by meaning is on (docs/adr/0064): what
		// a search made as someone types asks for.
		WordsOnly: q.Get("words") == "true",
	}

	// Status defaults to active: draft and archived documents are excluded
	// from search unless asked for, which is what makes archiving useful.
	status := domain.DocumentStatus(q.Get("status"))
	if status == "" {
		status = domain.StatusActive
	}
	if status != "any" {
		query.Status = status
	}

	for _, raw := range splitCSV(q.Get("space")) {
		if space := domain.Space(raw); space.Valid() {
			query.Spaces = append(query.Spaces, space)
		}
	}
	return query
}

func facetViews(facets []search.Facet) []map[string]any {
	out := make([]map[string]any, 0, len(facets))
	for _, f := range facets {
		out = append(out, map[string]any{"value": f.Value, "count": f.Count})
	}
	return out
}
