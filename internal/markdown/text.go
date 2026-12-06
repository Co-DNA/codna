package markdown

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// prose parses a body for its words, with GitHub's tables, as the reading
// view renders them. The shared parser has none, so a table was one paragraph
// of pipes, and an excerpt of a page opening with one read "| | |---|---|
// | Status | ...". Links, edits and rebasing keep the shared parser: what
// they find in a table cell is the same either way.
var prose = goldmark.New(goldmark.WithExtensions(extension.Table))

// PlainText renders a body as prose, for excerpts and for the search index.
//
// Derived from the AST rather than by stripping markdown with regexes: fenced
// code blocks are dropped wholesale, which matters because a runbook can be
// mostly shell, and an excerpt of shell tells a reader nothing. A diagram --
// a ```mermaid block, which the web UI draws as a picture (docs/adr/0019) --
// reads as the word Diagram, as a reader of the page sees one there, never as
// its code.
func PlainText(body string) string {
	src := []byte(body)
	doc := prose.Parser().Parse(text.NewReader(src))
	return plainText(doc.FirstChild(), src)
}

// plainText is the prose of the block from and of every block after it.
func plainText(from ast.Node, src []byte) string {
	var l line
	for block := from; block != nil; block = block.NextSibling() {
		writeProse(&l, block, src)
	}
	return l.String()
}

// writeProse adds the prose of one block to l.
func writeProse(l *line, block ast.Node, src []byte) {
	_ = ast.Walk(block, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if isDiagram(n, src) {
			l.add(DiagramWord, word)
			return ast.WalkSkipChildren, nil
		}
		switch n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.HTMLBlock:
			return ast.WalkSkipChildren, nil
		case *ast.Heading:
			l.add(proseText(n, src), heading)
			return ast.WalkSkipChildren, nil
		case *ast.Paragraph, *ast.TextBlock:
			// A TextBlock is a tight list item's text. A list item or a
			// quote is walked into, not read whole: it can hold several
			// blocks (two paragraphs, an item and the items under it), and
			// each is set apart as the page's own blocks are.
			l.add(proseText(n, src), sentence)
			return ast.WalkSkipChildren, nil
		case *extast.TableHeader, *extast.TableRow:
			// A row reads as its cells, apart; an empty one (the blank
			// header of a key-value table) as nothing.
			var cells []string
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t := strings.TrimSpace(proseText(c, src)); t != "" {
					cells = append(cells, t)
				}
			}
			l.add(strings.Join(cells, " · "), sentence)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
}

// line is blocks' prose run into one line, as an excerpt shows it. A block
// that does not end as a sentence does is closed before the next one starts,
// so a preview reads "Steps: Sign in with your work account. Turn on disk
// encryption", not "Steps Sign in with your work account Turn on disk
// encryption", which runs a heading and a list into one sentence. Only
// between blocks: the last one is left as its author wrote it.
type line struct {
	b    strings.Builder
	last piece
}

// piece is what kind of block a line's last prose came from, which decides
// how the next is set apart from it.
type piece int

const (
	sentence piece = iota // a paragraph, list item, quote or table row: closed with a full stop
	heading               // closed with a colon, as a label over what follows
	word                  // a diagram's word, which stands as it is
)

func (l *line) add(said string, kind piece) {
	said = strings.Join(strings.Fields(said), " ")
	if said == "" {
		return
	}
	if l.b.Len() > 0 {
		if l.last != word && !endsSentence(l.b.String()) {
			if l.last == heading {
				l.b.WriteByte(':')
			} else {
				l.b.WriteByte('.')
			}
		}
		l.b.WriteByte(' ')
	}
	l.b.WriteString(said)
	l.last = kind
}

func (l *line) String() string { return l.b.String() }

// endsSentence reports whether prose ends as a sentence does: "Done.",
// "Why?", "Steps:" and "(see below.)" do, "Steps" does not.
func endsSentence(s string) bool {
	s = strings.TrimRight(s, `)]"'”’»`)
	r, _ := utf8.DecodeLastRuneInString(s)
	return strings.ContainsRune(".!?:;…", r)
}

// DiagramWord is what an excerpt or the search index says in a diagram's
// place.
const DiagramWord = "[Diagram]"

// isDiagram reports whether a block is a diagram: a fenced code block whose
// info string's first word is mermaid, as the web UI reads it.
func isDiagram(n ast.Node, src []byte) bool {
	f, ok := n.(*ast.FencedCodeBlock)
	return ok && strings.EqualFold(string(f.Language(src)), "mermaid")
}

// proseText is inlineText without images: alt text is a caption, not prose,
// and a page that opens with a screenshot should not have its excerpt open
// with the screenshot's name.
func proseText(n ast.Node, src []byte) string {
	var b strings.Builder
	var walk func(ast.Node)
	walk = func(node ast.Node) {
		for c := node.FirstChild(); c != nil; c = c.NextSibling() {
			switch t := c.(type) {
			case *ast.Image:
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

// Captions is the alt text of every image in a body, for the search index:
// a screenshot is found by what its caption says, never by its bytes
// (docs/adr/0015). Images in code are examples, not images.
func Captions(body string) string {
	src := []byte(body)
	doc := prose.Parser().Parse(text.NewReader(src))
	var out []string
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if img, ok := n.(*ast.Image); ok {
			if alt := inlineText(img, src); alt != "" {
				out = append(out, alt)
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return strings.Join(strings.Fields(strings.Join(out, " ")), " ")
}

// FileWords is a file's name as words, for the search index:
// "deploy-pipeline-v2.png" is found by "deploy", "pipeline" and "png".
func FileWords(name string) string {
	return strings.Join(strings.FieldsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// Excerpt is a short plain-text preview, cut on a word boundary.
func Excerpt(body string, maxRunes int) string {
	return shorten(PlainText(body), maxRunes)
}

// Lede is an excerpt of what a body says, for a list row that shows the
// document's title beside it: the preview starts after whatever every row
// would otherwise open with alike.
//
// A heading that opens the body goes, since most documents start with their
// own title. So does what opens what is left, as long as some prose follows:
// a blockquote -- the callout so many pages lead with, "> Status: built." --
// or a table, the status card others lead with ("| Status | Production:
// ... |"), or a diagram, or a run of them. When that is all there is, it is
// the preview.
func Lede(body string, maxRunes int) string {
	src := []byte(body)
	doc := prose.Parser().Parse(text.NewReader(src))
	return shorten(plainText(ledeStart(doc, src), src), maxRunes)
}

// Opening is Lede cut at its first paragraph: what a body opens with, past
// its title, any callout and any heading over it, without running on into
// what follows. A skill says when to use it in its first paragraph, and the
// steps after that are not part of it (docs/adr/0022).
func Opening(body string, maxRunes int) string {
	src := []byte(body)
	doc := prose.Parser().Parse(text.NewReader(src))
	for block := ledeStart(doc, src); block != nil; block = block.NextSibling() {
		if block.Kind() == ast.KindHeading {
			continue
		}
		var l line
		writeProse(&l, block, src)
		if said := l.String(); said != "" {
			return shorten(said, maxRunes)
		}
	}
	return ""
}

// ledeStart is the block a Lede starts from.
func ledeStart(doc ast.Node, src []byte) ast.Node {
	start := doc.FirstChild()
	if _, ok := start.(*ast.Heading); ok {
		start = start.NextSibling()
	}
	after := start
	for after != nil && (after.Kind() == ast.KindBlockquote || after.Kind() == extast.KindTable || isDiagram(after, src)) {
		after = after.NextSibling()
	}
	if after != start && plainText(after, src) != "" {
		return after
	}
	return start
}

// shorten cuts plain text to at most maxRunes, on a word boundary, marking
// the cut with an ellipsis.
func shorten(plain string, maxRunes int) string {
	runes := []rune(plain)
	if len(runes) <= maxRunes {
		return plain
	}

	cut := string(runes[:maxRunes])
	// Prefer a word boundary, but not one so early that the excerpt loses most
	// of its length to a single long token.
	if idx := strings.LastIndexFunc(cut, unicode.IsSpace); idx > maxRunes*3/5 {
		cut = cut[:idx]
	}
	return strings.TrimRight(cut, " \t\n") + "…"
}

// InferTitle derives a title from a body, preferring a leading H1.
func InferTitle(body, fallback string) string {
	if title := FirstHeading(body); title != "" {
		return title
	}
	if plain := PlainText(body); plain != "" {
		return truncateRunes(plain, 80)
	}
	return fallback
}

// FirstHeading is the text of the body's first top-level heading, or "" when
// it has none.
func FirstHeading(body string) string {
	src := []byte(body)
	doc := prose.Parser().Parse(text.NewReader(src))
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*ast.Heading); ok && h.Level == 1 {
			if title := inlineText(h, src); title != "" {
				return truncateRunes(title, 200)
			}
		}
	}
	return ""
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return strings.TrimSpace(string(runes[:max]))
}
