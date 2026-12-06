package search

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
)

// Gate confirms, against Postgres, which documents an actor may read now.
// The document service is the one implementation; it applies the same policy
// as opening the document.
type Gate interface {
	Readable(ctx context.Context, actor domain.Actor, ids []uuid.UUID) (map[uuid.UUID]bool, error)
	// FoldersUnder names a folder and the folders beneath it, which a search
	// confined to that folder filters on exactly.
	FoldersUnder(ctx context.Context, folder string) ([]string, error)
}

// Searcher is search as the API and the MCP server see it: the index's ACL
// filter, then every hit on the page confirmed by the Gate.
//
// The filter alone is right whenever the index has caught up, and the outbox
// makes sure it does. But it can lag: an event retried after a Typesense
// restart, one given up on as a dead letter, a rebuild in progress. In that
// window the index still lists someone whose share was revoked, and a hit
// hands them the title, the address, the tags and a snippet. Typesense is
// derived, never truth (ADR 0005), so a hit is shown only once Postgres agrees.
//
// The filter stays first, because it is what keeps counts and pages honest
// when the index is current. While it is not, a page can come back shorter
// than asked, and the counts include the stale documents beyond this page.
type Searcher struct {
	client *Client
	gate   Gate
	log    *slog.Logger
	// meaning embeds queries where search by meaning is on (docs/adr/0064);
	// nil searches by words alone.
	meaning Meaning
}

func NewSearcher(client *Client, gate Gate, log *slog.Logger) *Searcher {
	if log == nil {
		log = slog.Default()
	}
	return &Searcher{client: client, gate: gate, log: log}
}

// Search runs q as actor. There is no way to search without an actor, and no
// way to see a hit the actor could not open.
func (s *Searcher) Search(ctx context.Context, actor domain.Actor, q Query) (*Result, error) {
	if q.Path != "" && len(q.Paths) == 0 {
		paths, err := s.gate.FoldersUnder(ctx, q.Path)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			// Nothing lives in that folder. It is searched all the same, so
			// the answer takes as long as one for a folder that holds pages
			// the actor cannot read: how long it took says nothing of whether
			// the folder exists.
			paths = []string{q.Path}
		}
		q.Paths = paths
	}
	viewer := ViewerFor(actor)
	res, blended, err := s.blend(ctx, viewer, q)
	if err != nil {
		return nil, err
	}
	if !blended {
		if res, err = s.client.Search(ctx, viewer, q); err != nil {
			return nil, err
		}
	}
	if len(res.Hits) == 0 {
		return res, nil
	}

	ids := make([]uuid.UUID, 0, len(res.Hits))
	for _, h := range res.Hits {
		if id, err := uuid.Parse(h.Document.ID); err == nil {
			ids = append(ids, id)
		}
	}
	readable, err := s.gate.Readable(ctx, actor, ids)
	if err != nil {
		return nil, fmt.Errorf("confirm search hits: %w", err)
	}

	kept := res.Hits[:0]
	var stale []string
	for _, h := range res.Hits {
		id, err := uuid.Parse(h.Document.ID)
		if err == nil && readable[id] {
			kept = append(kept, h)
			continue
		}
		stale = append(stale, h.Document.ID)
		res.Found--
		res.Facets.Spaces = discount(res.Facets.Spaces, h.Document.Space)
		for _, tag := range h.Document.Tags {
			res.Facets.Tags = discount(res.Facets.Tags, tag)
		}
	}
	res.Hits = kept
	if res.Found < len(kept) {
		res.Found = len(kept)
	}
	if len(stale) > 0 {
		// Not an error for the person searching, but the index is behind
		// Postgres for these documents, and whoever runs the instance should
		// see it: a backlog, dead letters, or a rebuild that missed a change.
		s.log.Warn("search index is behind: hits withheld", "documents", stale)
	}
	return res, nil
}

// discount takes one withheld hit out of a facet count, and the value out of
// the facets once nothing is left of it.
func discount(facets []Facet, value string) []Facet {
	for i := range facets {
		if facets[i].Value != value {
			continue
		}
		facets[i].Count--
		if facets[i].Count <= 0 {
			return append(facets[:i], facets[i+1:]...)
		}
		return facets
	}
	return facets
}
