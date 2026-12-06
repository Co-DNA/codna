package outbox_test

import (
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The graph of links (docs/adr/0046) is each person's own: the pages they can
// read and the links between those, with nothing of a page they cannot read
// -- not as a node, not as an edge, not as a way from one page to another.
func TestTheGraphIsWhatItsReaderCanRead(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	eve := newActor(t, "eve")

	page := func(who domain.Actor, title, content string) document.Document {
		t.Helper()
		d, err := svc.Create(ctx(), who, document.CreateInput{
			Space: domain.SpaceWiki, Path: "g", Title: title, Content: content,
		})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return d
	}
	hub := page(dana, "Hub", "the middle")
	// Two links to the hub, by two hrefs: one edge. And one to a page of
	// eve's that dana cannot read.
	page(dana, "A", "[hub](hub.md), [its start](hub.md#start), [a guess](secret.md)")
	page(dana, "B", "[a](a.md)")
	c := page(dana, "C", "[b](b.md)")
	page(dana, "Far", "reached only through the secret")
	page(dana, "Lonely", "links to nothing")
	secret := page(eve, "Secret", "[hub](hub.md) and [far](far.md)")
	drain(t)

	graph := func(who domain.Actor, f document.GraphFilter) document.Graph {
		t.Helper()
		g, err := svc.Graph(ctx(), who, f)
		if err != nil {
			t.Fatalf("graph %+v: %v", f, err)
		}
		return g
	}
	titles := func(g document.Graph) string {
		out := make([]string, len(g.Nodes))
		for i, n := range g.Nodes {
			out[i] = n.Document.Title
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
	edges := func(g document.Graph) string {
		title := map[string]string{}
		for _, n := range g.Nodes {
			title[n.Document.ID.String()] = n.Document.Title
		}
		out := make([]string, len(g.Edges))
		for i, e := range g.Edges {
			out[i] = title[e.Source.String()] + ">" + title[e.Target.String()]
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}

	t.Run("everything is every readable page and the links among them", func(t *testing.T) {
		g := graph(dana, document.GraphFilter{})
		if got, want := titles(g), "A B C Far Hub Lonely"; got != want {
			t.Errorf("pages = %q, want %q", got, want)
		}
		if got, want := edges(g), "A>Hub B>A C>B"; got != want {
			t.Errorf("links = %q, want %q", got, want)
		}
		if g.Total != 6 {
			t.Errorf("total = %d, want 6", g.Total)
		}
		// The most linked first: A has the hub and B.
		if first := g.Nodes[0].Document.Title; first != "A" && first != "B" {
			t.Errorf("first page = %q, want one with two links", first)
		}
	})

	t.Run("its owner sees a page nobody else does, alone", func(t *testing.T) {
		g := graph(eve, document.GraphFilter{})
		if got := titles(g); got != "Secret" {
			t.Errorf("pages = %q, want Secret", got)
		}
		if len(g.Edges) != 0 {
			t.Errorf("links = %q, want none: both of the secret's lead to pages eve cannot read", edges(g))
		}
	})

	t.Run("around a page goes as far as asked, nearest first", func(t *testing.T) {
		for depth, want := range map[int]string{1: "A Hub", 2: "A B Hub", 3: "A B C Hub"} {
			g := graph(dana, document.GraphFilter{Around: hub.ID.String(), Depth: depth})
			if got := titles(g); got != want {
				t.Errorf("depth %d: pages = %q, want %q", depth, got, want)
			}
			if g.Nodes[0].Document.Title != "Hub" || g.Nodes[0].Depth != 0 {
				t.Errorf("depth %d: first is %q at %d, want the hub at 0", depth, g.Nodes[0].Document.Title, g.Nodes[0].Depth)
			}
		}
		// Two links unless asked, and by address as well as id.
		if got := titles(graph(dana, document.GraphFilter{Around: "wiki:g/hub"})); got != "A B Hub" {
			t.Errorf("default depth: pages = %q, want A B Hub", got)
		}
		if _, err := svc.Graph(ctx(), dana, document.GraphFilter{Around: hub.ID.String(), Depth: 4}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("depth 4: err = %v, want invalid", err)
		}
	})

	t.Run("a hidden page is not a way from one page to another", func(t *testing.T) {
		// Far is two links from the hub, through the secret, and through
		// nothing else.
		g := graph(dana, document.GraphFilter{Around: hub.ID.String(), Depth: 3})
		if strings.Contains(titles(g), "Far") {
			t.Errorf("pages = %q: Far is reached only through a page dana cannot read", titles(g))
		}
		if _, err := svc.Graph(ctx(), dana, document.GraphFilter{Around: secret.ID.String()}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("around a page dana cannot read: err = %v, want not found", err)
		}
	})

	t.Run("sharing the page draws it, its links and what it leads to", func(t *testing.T) {
		if _, err := shareSvc.Share(ctx(), eve, sharing.ShareRequest{
			DocumentRefs: []string{secret.ID.String()}, Recipient: dana.Email,
			Permission: domain.PermissionRead,
		}); err != nil {
			t.Fatalf("share: %v", err)
		}
		drain(t)
		g := graph(dana, document.GraphFilter{})
		if got, want := edges(g), "A>Hub A>Secret B>A C>B Secret>Far Secret>Hub"; got != want {
			t.Errorf("links = %q, want %q", got, want)
		}
		if got := titles(graph(dana, document.GraphFilter{Around: hub.ID.String(), Depth: 2})); got != "A B Far Hub Secret" {
			t.Errorf("around the hub = %q, want A B Far Hub Secret", got)
		}
	})

	t.Run("a deleted page leaves the graph with its links", func(t *testing.T) {
		if err := svc.Delete(ctx(), dana, c.ID.String()); err != nil {
			t.Fatalf("delete: %v", err)
		}
		drain(t)
		g := graph(dana, document.GraphFilter{})
		if strings.Contains(titles(g), "C") || strings.Contains(edges(g), "C>") {
			t.Errorf("pages %q, links %q: C was deleted", titles(g), edges(g))
		}
		if _, err := svc.Graph(ctx(), dana, document.GraphFilter{Around: c.ID.String()}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("around a deleted page: err = %v, want not found", err)
		}
	})

	t.Run("one space alone leaves out the others and the links to them", func(t *testing.T) {
		if _, err := svc.Create(ctx(), dana, document.CreateInput{
			Space: domain.SpaceOutput, Path: "g", Title: "Report", Content: "[the hub](../../wiki/g/hub.md)",
		}); err != nil {
			t.Fatalf("create report: %v", err)
		}
		drain(t)
		if all := graph(dana, document.GraphFilter{}); !strings.Contains(titles(all), "Report") || !strings.Contains(edges(all), "Report>Hub") {
			t.Fatalf("every space: pages %q, links %q, want the report and its link", titles(all), edges(all))
		}
		wiki := domain.SpaceWiki
		g := graph(dana, document.GraphFilter{Space: &wiki})
		if strings.Contains(titles(g), "Report") || strings.Contains(edges(g), "Report") {
			t.Errorf("wiki alone: pages %q, links %q, want no report", titles(g), edges(g))
		}
		if g.Total != len(g.Nodes) {
			t.Errorf("wiki alone: total = %d for %d pages", g.Total, len(g.Nodes))
		}
		nowhere := domain.Space("nowhere")
		if _, err := svc.Graph(ctx(), dana, document.GraphFilter{Space: &nowhere}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("an unknown space: err = %v, want invalid", err)
		}
	})

	t.Run("a page says how often AI tools read it this month, and no more", func(t *testing.T) {
		read := func(who domain.Actor, at time.Time) {
			t.Helper()
			if err := st.RecordDocumentRead(ctx(), sqlcgen.RecordDocumentReadParams{
				DocumentID: hub.ID, UserID: who.ID, Via: "mcp:claude", At: at,
			}); err != nil {
				t.Fatalf("record read: %v", err)
			}
		}
		now := time.Now().UTC()
		read(dana, now)
		read(dana, now)
		read(eve, now.AddDate(0, 0, -3))
		read(dana, now.AddDate(0, 0, -45)) // before the month the graph counts
		for _, n := range graph(dana, document.GraphFilter{}).Nodes {
			want := int64(0)
			if n.Document.ID == hub.ID {
				want = 3
			}
			if n.Reads != want {
				t.Errorf("%s: reads = %d, want %d", n.Document.Title, n.Reads, want)
			}
		}
	})
}
