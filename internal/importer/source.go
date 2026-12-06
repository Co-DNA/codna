package importer

import (
	"path"
	"sort"
	"strings"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
)

// Node is a page, a folder, or a page with a folder of pages beneath it,
// which is how Notion, Confluence and a folder of markdown all arrange
// things. The tree is the source's; the addresses come from it.
type Node struct {
	// Name is what the source calls it, cleaned of export decorations. The
	// slug comes from it.
	Name string
	// Page is nil for a folder with no page of its own.
	Page     *Page
	Parent   *Node
	Children []*Node

	byKey map[string]*Node
	slug  string
}

func newRoot() *Node { return &Node{byKey: map[string]*Node{}} }

// child finds or makes the child known by key. A page and the folder of its
// subpages share a key -- Notion's "Plans 1a2b….md" and "Plans 1a2b…/" -- so
// they become one node, and the subpages sit beneath the page.
func (n *Node) child(key, name string) *Node {
	if c, ok := n.byKey[key]; ok {
		return c
	}
	c := &Node{Name: name, Parent: n, byKey: map[string]*Node{}}
	n.byKey[key] = c
	n.Children = append(n.Children, c)
	return c
}

// Page is one document an import files.
type Page struct {
	// Key is the page's identity in its source, the same in every export of
	// it: a Notion page id, a Confluence page id, a path in a folder. A
	// re-import matches pages by it.
	Key string
	// Entry holds the page's content.
	Entry *Entry
	// Title is what the source calls the page. A format may refine it from
	// the content as it reads it.
	Title string
	// IDs are what links into the source call this page, beside its path:
	// the ids in a notion.so or Confluence URL.
	IDs []string
	// Aliases are other files in the archive that stand for this page: the
	// view of a Notion database, whose whole table is the page.
	Aliases []*Entry

	Node *Node
	// Address is where it lands, once planned.
	Address domain.Address
	// existing is the document an earlier import made of it.
	existing *existingDoc
	// extra is whatever the format learned while laying the page out.
	extra any
}

// Format reads one kind of export. Formats differ in how they name pages,
// arrange them, and link between them; everything after that -- addresses,
// links, writing, re-imports, the report -- is the same for all of them.
//
// A connector that reads a live source, Google Drive kept in sync, is the
// same shape with a different start: it lays its files out as a tree of
// pages keyed by the source's own ids, and hands each one over as bytes. The
// archive is only where these formats happen to read from.
type Format interface {
	// Name is how the report and the UI call it: notion, confluence,
	// markdown or files.
	Name() string
	// Build lays the archive's pages out as a tree, and says what it passed
	// over and why.
	Build(a *Archive, r *Report) (*Node, error)
	// Convert reads one page as markdown, before its links are rewritten.
	Convert(a *Archive, p *Page, data []byte) (ingest.Converted, error)
	// PageID names the page a link into the source system points at -- a
	// notion.so URL, a Confluence page URL -- or "" when it names none. A
	// Confluence link by title answers "title:" and the title.
	PageID(href string) string
	// DefaultFolder is the name the import's folder gets when the person
	// does not choose one.
	DefaultFolder(a *Archive) string
	// KeyFor is the key a page at this path in the archive would have. A
	// link to a page an earlier import brought, and this export no longer
	// holds, still finds it by this.
	KeyFor(path string) string
}

// Detect picks the format an archive is in.
func Detect(a *Archive) Format {
	if isNotion(a) {
		return notion{}
	}
	if isConfluence(a) {
		return &confluence{}
	}
	md := false
	for _, e := range a.Entries {
		if isMarkdown(e) {
			md = true
			break
		}
	}
	return &plainFiles{markdown: md, obsidian: a.obsidian || hasWikilinks(a)}
}

// fileKind is what an entry that is not a page in its own right is.
type fileKind int

const (
	kindReadable fileKind = iota // a converter reads it, so it becomes a page
	kindImage
	kindOther // a file CoDNA cannot read yet
)

var imageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true,
	".bmp": true, ".tif": true, ".tiff": true, ".heic": true, ".ico": true, ".avif": true,
}

// readableExts are the files a converter reads, so a file of one of these
// kinds anywhere in an export becomes a page of its own: a PDF attached to a
// Notion page is as much evidence as the page.
var readableExts = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".html": true, ".htm": true,
	".docx": true, ".pdf": true, ".csv": true, ".tsv": true, ".json": true,
}

func kindOf(e *Entry) fileKind {
	switch {
	case imageExts[e.Ext()]:
		return kindImage
	case readableExts[e.Ext()]:
		return kindReadable
	}
	return kindOther
}

func isMarkdown(e *Entry) bool { return e.Ext() == ".md" || e.Ext() == ".markdown" }

// skipReason says why a file that is not a page was not brought over, when
// no page refused it for a reason of its own: an image no page showed, or a
// kind of file that is neither a page nor a page's file.
func skipReason(e *Entry) string {
	if kindOf(e) == kindImage {
		return "an image no page shows"
	}
	ext := e.Ext()
	if ext == "" {
		return "a file CoDNA cannot read or keep"
	}
	return "a " + ext + " file, which CoDNA cannot read or keep yet"
}

func stem(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

// sortTree orders every folder's children by name, then by how the source
// told them apart, so the same export always plans the same addresses.
func sortTree(n *Node) {
	sort.SliceStable(n.Children, func(i, j int) bool {
		a, b := n.Children[i], n.Children[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return keyOf(a) < keyOf(b)
	})
	for _, c := range n.Children {
		sortTree(c)
	}
}

func keyOf(n *Node) string {
	if n.Page != nil {
		return n.Page.Key
	}
	return ""
}

// pages lists every page in the tree, parents before their children.
func pages(n *Node) []*Page {
	var out []*Page
	var walk func(*Node)
	walk = func(n *Node) {
		if n.Page != nil {
			out = append(out, n.Page)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(n)
	return out
}

// convertFile reads a file through ingestion's converters, titled by its
// name: a file from Drive is called what its name says, while the title a
// PDF carries inside is often "Microsoft Word - final2.docx".
func convertFile(e *Entry, data []byte, title string) (ingest.Converted, error) {
	converted, err := ingest.Convert(data, e.Name())
	if err != nil {
		return converted, err
	}
	if e.Ext() == ".html" || e.Ext() == ".htm" {
		if converted.Title == "" {
			converted.Title = title
		}
		return converted, nil
	}
	converted.Title = title
	return converted, nil
}
