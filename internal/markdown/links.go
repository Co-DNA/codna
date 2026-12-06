package markdown

import (
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/Co-DNA/codna/internal/domain"
)

// Link is one edge extracted from a document body.
type Link struct {
	// Href is the destination exactly as written, which is what gets stored so
	// a rename can be reported as stale text rather than silently repaired.
	Href string
	// Text is the [display text] of the first occurrence.
	Text string
	// Occurrences counts how many times this href appears.
	Occurrences int
	// Target is the resolved address. Only meaningful when Internal is true.
	Target domain.Address
	// Internal reports whether the href names a document in CoDNA at all.
	// External URLs, images, and non-markdown paths are not edges.
	Internal bool
}

// parser is stateless and safe to share.
var parser = goldmark.New()

// ExtractLinks finds every internal markdown link in a document body.
//
// Parsed from an AST rather than matched with a regex: a regex cannot tell a
// link in a paragraph from one inside a fenced code block, and a knowledge base
// is full of code blocks containing things that look like links.
//
// Images are not links. `![diagram](x.png)` is an illustration, not an
// assertion that two documents are related, and treating it as an edge would
// put noise into share suggestions.
func ExtractLinks(source domain.Address, body string) []Link {
	src := []byte(body)
	doc := parser.Parser().Parse(text.NewReader(src))

	byHref := map[string]*Link{}
	var order []string

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		// *ast.Image is a distinct type from *ast.Link in goldmark, so this
		// type switch excludes images without any extra check.
		link, ok := n.(*ast.Link)
		if !ok {
			return ast.WalkContinue, nil
		}

		href := string(link.Destination)
		if existing, seen := byHref[href]; seen {
			existing.Occurrences++
			return ast.WalkSkipChildren, nil
		}

		entry := &Link{Href: href, Text: inlineText(n, src), Occurrences: 1}
		if target, err := domain.ResolveHref(source, href); err == nil {
			entry.Target, entry.Internal = target, true
		}

		byHref[href] = entry
		order = append(order, href)
		return ast.WalkSkipChildren, nil
	})

	// Sorted rather than document order: the result is diffed against stored
	// edges on every save, and a stable order keeps that diff meaningful when
	// someone merely reorders paragraphs.
	sort.Strings(order)

	out := make([]Link, 0, len(order))
	for _, href := range order {
		out = append(out, *byHref[href])
	}
	return out
}

// InternalLinks filters to the edges that name a document in CoDNA.
func InternalLinks(links []Link) []Link {
	out := make([]Link, 0, len(links))
	for _, l := range links {
		if l.Internal {
			out = append(out, l)
		}
	}
	return out
}

// inlineText collects the visible text of a node's children.
//
// Written out rather than using ast.Node.Text, which is deprecated in current
// goldmark and drops content from nested inline nodes such as emphasis.
//
// Line breaks matter here and are easy to miss. Markdown wraps prose across
// source lines, and goldmark represents each wrapped line as a separate Text
// node carrying a soft break rather than a trailing space. Ignoring that break
// welds the lines together: "the host validates\neach request" indexes as
// "validateseach", which is not a word and which no search for "validates"
// will ever match. It corrupts the search index, not just the display.
func inlineText(n ast.Node, src []byte) string {
	var b strings.Builder
	var walk func(ast.Node)
	walk = func(node ast.Node) {
		for c := node.FirstChild(); c != nil; c = c.NextSibling() {
			switch t := c.(type) {
			case *ast.Text:
				b.Write(t.Segment.Value(src))
				if t.SoftLineBreak() || t.HardLineBreak() {
					b.WriteByte(' ')
				}
			case *ast.String:
				b.Write(t.Value)
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return strings.TrimSpace(b.String())
}
