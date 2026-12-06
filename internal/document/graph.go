package document

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The links between pages, as a graph (docs/adr/0046): the pages one actor
// can read, and the links whose two ends are both among them.

// MaxGraphNodes is the most pages one graph holds. It caps what is sent and
// laid out, not what anyone may see: past it, the graph around a page is the
// way to look at the rest.
const MaxGraphNodes = 2000

// The links away from a page a graph around it goes: two unless asked, and
// never past three, where a well-linked page reaches most of an instance.
const (
	DefaultGraphDepth = 2
	MaxGraphDepth     = 3
)

// GraphNode is a page in a graph.
type GraphNode struct {
	Document Target
	// Depth is how many links it is from the page the graph is around; zero
	// for that page, and for every page of a graph of everything.
	Depth int
	// Reads is how often AI tools and agent accounts opened the page in the
	// last GraphReadsDays days: the number its own Reads tab adds up to
	// (docs/adr/0033), with nobody's name.
	Reads int64
}

// GraphReadsDays is how far back a graph counts reads: the month a page's own
// Reads tab shows.
const GraphReadsDays = 30

// GraphEdge is a link from one page of a graph to another. Several links
// between the same two pages, the same way, are one edge.
type GraphEdge struct {
	Source uuid.UUID
	Target uuid.UUID
	State  domain.LinkState
}

// Graph is what one actor may see of the links between pages.
type Graph struct {
	Nodes []GraphNode
	Edges []GraphEdge
	// Total is how many pages there are to draw: every page the actor can
	// read, or every page within reach of the one the graph is around. More
	// than len(Nodes) when the graph was cut at MaxGraphNodes.
	Total int
}

// GraphFilter says which graph: everything, or the pages around one.
type GraphFilter struct {
	// Around is a page's id or address; empty for everything.
	Around string
	// Depth is how many links away from Around to go; zero for the default.
	Depth int
	// Space keeps a graph of everything to one space's pages, and the links
	// among those; nil for every space. A graph around a page is never cut
	// this way: what a page stands on is the point of it.
	Space *domain.Space
}

// Graph is the pages the actor can read and the links between them, the most
// linked pages first; or, around a page, the pages within a few links of it,
// nearest first.
//
// A link with an end the actor cannot read is left out, and so is anything
// reached only through one: writing [x](../secret.md) makes an edge whether
// or not its author can read the target, so drawing it -- even unnamed --
// would say the page exists.
func (s *Service) Graph(ctx context.Context, actor domain.Actor, f GraphFilter) (Graph, error) {
	var (
		g   Graph
		ids []uuid.UUID
	)

	if f.Around == "" {
		params := sqlcgen.GraphNodesParams{
			ActorID: actor.ID, GroupIds: actor.GroupIDs, RowLimit: MaxGraphNodes,
		}
		if f.Space != nil {
			if !f.Space.Valid() {
				return Graph{}, domain.Invalid("space is raw, wiki, or output")
			}
			space := sqlcgen.Space(*f.Space)
			params.Space = &space
		}
		rows, err := s.store.GraphNodes(ctx, params)
		if err != nil {
			return Graph{}, fmt.Errorf("load graph: %w", err)
		}
		g.Nodes = make([]GraphNode, 0, len(rows))
		for _, r := range rows {
			g.Total = int(r.Total)
			g.Nodes = append(g.Nodes, GraphNode{Document: Target{
				ID:      r.ID,
				Address: domain.Address{Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug},
				Title:   r.Title,
			}})
		}
	} else {
		depth := f.Depth
		switch {
		case depth == 0:
			depth = DefaultGraphDepth
		case depth < 0 || depth > MaxGraphDepth:
			return Graph{}, domain.Invalid("depth is 1 to %d links", MaxGraphDepth)
		}
		row, acc, err := s.load(ctx, f.Around)
		if err != nil {
			return Graph{}, err
		}
		if row.DeletedAt != nil || !domain.CanRead(actor, factsFrom(row, acc)) {
			return Graph{}, domain.DeniedRead("document")
		}
		rows, err := s.store.GraphAround(ctx, sqlcgen.GraphAroundParams{
			ActorID: actor.ID, GroupIds: actor.GroupIDs,
			RootID: row.ID, MaxDepth: int32(depth), RowLimit: MaxGraphNodes,
		})
		if err != nil {
			return Graph{}, fmt.Errorf("load graph around a page: %w", err)
		}
		g.Nodes = make([]GraphNode, 0, len(rows)+1)
		for _, r := range rows {
			g.Total = int(r.Total)
			g.Nodes = append(g.Nodes, GraphNode{
				Document: Target{
					ID:      r.ID,
					Address: domain.Address{Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug},
					Title:   r.Title,
				},
				Depth: int(r.Depth),
			})
		}
		// The walk starts from the page lists' rule, which is narrower than
		// CanRead in places (a page read as an agent's responsible person).
		// The page asked about is still drawn, alone.
		if len(g.Nodes) == 0 {
			g.Total = 1
			g.Nodes = append(g.Nodes, GraphNode{Document: Target{
				ID:      row.ID,
				Address: domain.Address{Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug},
				Title:   row.Title,
			}})
		}
	}

	g.Edges = []GraphEdge{}
	if len(g.Nodes) == 0 {
		return g, nil
	}
	ids = make([]uuid.UUID, len(g.Nodes))
	at := make(map[uuid.UUID]int, len(g.Nodes))
	for i, n := range g.Nodes {
		ids[i] = n.Document.ID
		at[n.Document.ID] = i
	}
	since := time.Now().UTC().AddDate(0, 0, -(GraphReadsDays - 1))
	reads, err := s.store.GraphReads(ctx, sqlcgen.GraphReadsParams{
		Ids:   ids,
		Since: pgtype.Date{Time: time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.UTC), Valid: true},
	})
	if err != nil {
		return Graph{}, fmt.Errorf("load graph reads: %w", err)
	}
	for _, r := range reads {
		g.Nodes[at[r.DocumentID]].Reads = r.Reads
	}
	if len(g.Nodes) < 2 {
		return g, nil
	}
	rows, err := s.store.GraphEdges(ctx, ids)
	if err != nil {
		return Graph{}, fmt.Errorf("load graph links: %w", err)
	}
	// One edge per pair and direction, as a page's backlinks name each
	// linking page once: where two links disagree, the state that needs a
	// person wins.
	type pair struct{ source, target uuid.UUID }
	seen := make(map[pair]int, len(rows))
	for _, r := range rows {
		state := domain.LinkState(r.State)
		k := pair{r.SourceID, r.TargetID}
		if i, ok := seen[k]; ok {
			if urgency(state) > urgency(g.Edges[i].State) {
				g.Edges[i].State = state
			}
			continue
		}
		seen[k] = len(g.Edges)
		g.Edges = append(g.Edges, GraphEdge{Source: r.SourceID, Target: r.TargetID, State: state})
	}
	return g, nil
}
