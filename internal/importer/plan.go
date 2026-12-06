package importer

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
)

// existingDoc is the document an earlier import into the same folder made of
// a page.
type existingDoc struct {
	id      uuid.UUID
	addr    domain.Address
	deleted bool
}

// maxDepth is how deep a folder goes, as domain.NormalizePath has it.
const maxDepth = 12

// plan gives every page its address beneath folder, before any is written,
// so a link can point at a page that has not been written yet.
//
// A page an earlier import already made keeps the address its document has
// now, wherever it was moved. A new page gets the address the source's tree
// gives it: the same tree always plans the same addresses, so a re-import
// lays new pages out beside the old ones. An address another document holds
// -- anyone's, since addresses are unique across everyone -- is not reused:
// the new page takes a numbered one beside it.
func plan(root *Node, space domain.Space, folder string, existing map[string]existingDoc, taken map[string]uuid.UUID) []*Page {
	collapse(root)
	assignSlugs(root)
	all := pages(root)

	claimed := map[string]bool{}
	for _, p := range all {
		if ex, ok := existing[p.Key]; ok {
			p.existing = &ex
			p.Address = ex.addr
			claimed[ex.addr.String()] = true
		}
	}
	for _, p := range all {
		if p.existing != nil {
			continue
		}
		base := domain.Address{Space: space, Path: folderOf(p.Node, folder), Slug: p.Node.slug}
		addr := base
		for n := 2; claimed[addr.String()] || taken[addr.String()] != uuid.Nil; n++ {
			addr.Slug = fmt.Sprintf("%s-%d", base.Slug, n)
		}
		claimed[addr.String()] = true
		p.Address = addr
	}
	return all
}

// collapse opens an export that is one page with everything beneath it -- a
// Notion workspace's top page, a Confluence space's home -- into the import's
// folder. The folder is that page, so the page becomes the folder's
// introduction, its index, and what was beneath it sits directly in the
// folder rather than one more level down.
func collapse(root *Node) {
	if len(root.Children) != 1 || len(root.Children[0].Children) == 0 {
		return
	}
	top := root.Children[0]
	root.Children = nil
	if top.Page != nil {
		intro := &Node{Name: "index", Page: top.Page, Parent: root, byKey: map[string]*Node{}}
		top.Page.Node = intro
		root.Children = append(root.Children, intro)
	}
	for _, c := range top.Children {
		c.Parent = root
		root.Children = append(root.Children, c)
	}
}

// assignSlugs names every node from its name, numbering the ones that would
// share a name with a sibling. A page and the folder of its subpages are one
// node, so they share the slug: wiki:plans and wiki:plans/q3.
func assignSlugs(n *Node) {
	used := map[string]bool{}
	for _, c := range n.Children {
		base := domain.Slugify(c.Name)
		if base == "" {
			base = "untitled"
		}
		slug := base
		for i := 2; used[slug]; i++ {
			slug = fmt.Sprintf("%s-%d", base, i)
		}
		used[slug] = true
		c.slug = slug
		assignSlugs(c)
	}
}

// folderOf is the folder a node's page sits in: the import's folder, then the
// slugs of every node above it.
func folderOf(n *Node, folder string) string {
	var segs []string
	for p := n.Parent; p != nil && p.Parent != nil; p = p.Parent {
		segs = append([]string{p.slug}, segs...)
	}
	all := append(strings.Split(folder, "/"), segs...)
	if len(all) > maxDepth {
		all = all[:maxDepth]
	}
	return strings.Join(all, "/")
}
