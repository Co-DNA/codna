package importer

import (
	"bytes"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	htmltomd "github.com/JohannesKaufmann/html-to-markdown/v2"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/Co-DNA/codna/internal/ingest"
)

// confluence reads Confluence's HTML space export.
//
// The pages sit side by side in one folder, named "Page-Title_65538.html" or
// just "65538.html", and the tree they form is in each page's breadcrumbs:
// the space, then every page above this one. Each page wraps its content in
// Confluence's own header, title and footer; the content proper is
// #main-content. Attachments are kept as attachments/<page id>/<attachment
// id>, under numbers, and their names are only in the page's list of them.
// images/ and styles/ hold Confluence's own icons and stylesheet.
type confluence struct {
	// space is the space's name, which every page's title starts with.
	space string
	// names are attachments' names, by path: the files are named by number.
	names map[string]string
	// scaffolding are the export's own files.
	scaffolding map[string]bool
}

type confluencePage struct {
	crumbs []string
	byline string
}

var (
	confluenceFileID = regexp.MustCompile(`(?:^|_)(\d+)\.html$`)
	confluenceURLID  = regexp.MustCompile(`(?:pageId=|/pages/)(\d+)`)
	confluenceTitle  = regexp.MustCompile(`/display/[^/]+/([^/?#]+)`)
)

func isConfluence(a *Archive) bool {
	checked := 0
	for _, e := range a.Entries {
		if e.Ext() != ".html" || checked == 5 {
			continue
		}
		checked++
		head, err := a.Peek(e, 64<<10)
		if err != nil {
			continue
		}
		if bytes.Contains(head, []byte(`id="main-content"`)) || bytes.Contains(head, []byte(`id="breadcrumbs"`)) ||
			bytes.Contains(head, []byte(`wiki-content`)) {
			return true
		}
	}
	return false
}

func (c *confluence) Name() string { return "confluence" }

func (c *confluence) Build(a *Archive, r *Report) (*Node, error) {
	c.names = map[string]string{}
	c.scaffolding = map[string]bool{}

	byPath := map[string]*Page{}
	byID := map[string]*Page{}
	var order []*Page
	scaffold := map[string]int{}

	for _, e := range a.Entries {
		top, _, nested := strings.Cut(e.Path, "/")
		switch {
		case nested && (top == "images" || top == "styles"):
			c.scaffolding[e.Path] = true
			scaffold[top]++
			continue
		case nested && top == "attachments":
			continue // placed below, once their pages are known
		case e.Path == "index.html":
			c.scaffolding[e.Path] = true
			c.readSpace(a, e)
			r.add(&r.Ignored, "ignored", Issue{Path: e.Path, Reason: "the export's list of pages"})
			continue
		case e.Ext() != ".html" && e.Ext() != ".htm":
			continue // listed as an attachment if anything uses it
		}

		data, err := a.Read(e)
		if err != nil {
			r.add(&r.Failed, "failed", Issue{Path: e.Path, Reason: err.Error()})
			continue
		}
		doc, err := html.Parse(bytes.NewReader(data))
		if err != nil {
			r.add(&r.Failed, "failed", Issue{Path: e.Path, Reason: "not readable as HTML"})
			continue
		}

		info := &confluencePage{}
		title := textOf(elementByID(doc, "title-text"))
		if title == "" {
			title = textOf(find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Title }))
		}
		if crumbs := elementByID(doc, "breadcrumbs"); crumbs != nil {
			for _, link := range findAll(crumbs, isElement(atom.A)) {
				href := attr(link, "href")
				if href == "index.html" || href == "" {
					if c.space == "" {
						c.space = textOf(link)
					}
					continue
				}
				info.crumbs = append(info.crumbs, cleanHref(path.Join(e.Dir(), href)))
			}
		}
		if meta := find(doc, hasClass("page-metadata")); meta != nil {
			info.byline = textOf(meta)
		}
		for _, link := range findAll(doc, isElement(atom.A)) {
			if href := attr(link, "href"); strings.HasPrefix(href, "attachments/") {
				if name := textOf(link); name != "" {
					c.names[cleanHref(href)] = name
				}
			}
		}

		id := ""
		if m := confluenceFileID.FindStringSubmatch(e.Name()); m != nil {
			id = m[1]
		} else if meta := find(doc, func(n *html.Node) bool {
			return n.DataAtom == atom.Meta && attr(n, "name") == "ajs-page-id"
		}); meta != nil {
			id = attr(meta, "content")
		}
		p := &Page{Key: keyOr(id, e.Path), Entry: e, Title: title, IDs: nonEmpty(id), extra: info}
		byPath[e.Path] = p
		if id != "" {
			byID[id] = p
		}
		order = append(order, p)
	}

	for _, p := range order {
		p.Title = c.cleanTitle(p.Title, stem(p.Entry.Name()))
	}

	// The tree is in the breadcrumbs: a page sits beneath the nearest page
	// above it that the export holds.
	root := newRoot()
	placed := map[*Page]*Node{}
	var place func(p *Page, depth int) *Node
	place = func(p *Page, depth int) *Node {
		if n, ok := placed[p]; ok {
			return n
		}
		parent := root
		crumbs := p.extra.(*confluencePage).crumbs
		for i := len(crumbs) - 1; i >= 0 && depth < 64; i-- {
			if above, ok := byPath[crumbs[i]]; ok && above != p {
				parent = place(above, depth+1)
				break
			}
		}
		n := parent.child(p.Entry.Path, p.Title)
		n.Page, p.Node = p, n
		placed[p] = n
		return n
	}
	for _, p := range order {
		place(p, 0)
	}

	// An attachment a converter can read becomes a page beneath the page it
	// was attached to, called by its name rather than its number.
	for _, e := range a.Entries {
		if !strings.HasPrefix(e.Path, "attachments/") || kindOf(e) != kindReadable {
			continue
		}
		parent := root
		if segs := strings.Split(e.Path, "/"); len(segs) >= 3 {
			if owner, ok := byID[segs[1]]; ok && owner.Node != nil {
				parent = owner.Node
			}
		}
		name, _ := c.FileName(e.Path)
		n := parent.child(e.Path, stem(name))
		n.Page = &Page{Key: e.Path, Entry: e, Title: stem(name), Node: n}
	}

	for _, top := range []string{"images", "styles"} {
		if count := scaffold[top]; count > 0 {
			r.add(&r.Ignored, "ignored", Issue{Path: top + "/",
				Reason: fmt.Sprintf("Confluence's own icons and styles (%d files)", count)})
		}
	}
	sortTree(root)
	return root, nil
}

// readSpace takes the space's name from the export's index.
func (c *confluence) readSpace(a *Archive, e *Entry) {
	head, err := a.Peek(e, 64<<10)
	if err != nil {
		return
	}
	doc, err := html.Parse(bytes.NewReader(head))
	if err != nil {
		return
	}
	if t := textOf(find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Title })); t != "" && c.space == "" {
		c.space = t
	}
}

// cleanTitle drops the space's name, which Confluence puts before every
// page's title: "Engineering : Deploying".
func (c *confluence) cleanTitle(title, fallback string) string {
	title = strings.TrimSpace(title)
	if c.space != "" {
		title = strings.TrimSpace(strings.TrimPrefix(title, c.space+" : "))
	}
	if title == "" {
		title = strings.ReplaceAll(confluenceFileID.ReplaceAllString(fallback+".html", ""), "-", " ")
	}
	if title == "" {
		title = "Untitled"
	}
	return title
}

func (c *confluence) Convert(a *Archive, p *Page, data []byte) (ingest.Converted, error) {
	if p.Entry.Ext() != ".html" && p.Entry.Ext() != ".htm" {
		return convertFile(p.Entry, data, p.Title)
	}
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return ingest.Converted{}, fmt.Errorf("parse html: %w", err)
	}
	content := elementByID(doc, "main-content")
	if content == nil {
		content = find(doc, isElement(atom.Body))
	}
	var buf bytes.Buffer
	if content != nil {
		for ch := content.FirstChild; ch != nil; ch = ch.NextSibling {
			if err := html.Render(&buf, ch); err != nil {
				return ingest.Converted{}, fmt.Errorf("render html: %w", err)
			}
		}
	}
	md, err := htmltomd.ConvertString(buf.String())
	if err != nil {
		return ingest.Converted{}, fmt.Errorf("convert html: %w", err)
	}
	meta := map[string]any{}
	if info, ok := p.extra.(*confluencePage); ok && info.byline != "" {
		meta["confluence_byline"] = info.byline
	}
	return ingest.Converted{Title: p.Title, Markdown: md, Meta: meta}, nil
}

func (c *confluence) PageID(href string) string {
	if m := confluenceURLID.FindStringSubmatch(href); m != nil {
		return m[1]
	}
	if m := confluenceTitle.FindStringSubmatch(href); m != nil {
		title, err := url.QueryUnescape(m[1])
		if err != nil {
			title = m[1]
		}
		return "title:" + title
	}
	return ""
}

// FileName is what the export called a file: an attachment's own name, which
// its path has replaced with a number. The export's own icons and styles are
// scaffolding, which a page's reference to quietly drops.
func (c *confluence) FileName(p string) (string, bool) {
	if c.scaffolding[p] {
		return path.Base(p), true
	}
	if name, ok := c.names[p]; ok {
		return name, false
	}
	return path.Base(p), false
}

func (c *confluence) DefaultFolder(a *Archive) string {
	switch {
	case c.space != "":
		return c.space
	case a.Root != "":
		return a.Root
	}
	return "Confluence"
}

func (c *confluence) KeyFor(p string) string {
	if strings.HasPrefix(p, "attachments/") {
		return p
	}
	if m := confluenceFileID.FindStringSubmatch(path.Base(p)); m != nil {
		return m[1]
	}
	return p
}

/* ------------------------------------------------------------ html bits -- */

func cleanHref(href string) string {
	if i := strings.IndexAny(href, "#?"); i >= 0 {
		href = href[:i]
	}
	if u, err := url.PathUnescape(href); err == nil {
		href = u
	}
	return path.Clean(href)
}

func find(n *html.Node, match func(*html.Node) bool) *html.Node {
	if n == nil {
		return nil
	}
	if n.Type == html.ElementNode && match(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := find(c, match); found != nil {
			return found
		}
	}
	return nil
}

func findAll(n *html.Node, match func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && match(n) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	if n != nil {
		walk(n)
	}
	return out
}

func elementByID(n *html.Node, id string) *html.Node {
	return find(n, func(n *html.Node) bool { return attr(n, "id") == id })
}

func isElement(a atom.Atom) func(*html.Node) bool {
	return func(n *html.Node) bool { return n.DataAtom == a }
}

func hasClass(class string) func(*html.Node) bool {
	return func(n *html.Node) bool {
		for _, c := range strings.Fields(attr(n, "class")) {
			if c == class {
				return true
			}
		}
		return false
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// textOf is an element's text, its whitespace collapsed.
func textOf(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}
