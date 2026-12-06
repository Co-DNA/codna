package markdown

import (
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// ReplaceLinkHref rewrites every link pointing at oldHref to point at newHref,
// leaving the link text alone.
//
// Used when somebody accepts "this link is out of date, update it".
func ReplaceLinkHref(body, oldHref, newHref string) string {
	return editLinks(body, oldHref, func(label string) string {
		return "[" + label + "](" + newHref + ")"
	})
}

// UnlinkHref removes the link markup around every link to href, keeping the
// text that was linked.
//
// Used for "drop the link": the sentence should still read, just without a
// reference to something that is gone.
func UnlinkHref(body, href string) string {
	return editLinks(body, href, func(label string) string { return label })
}

// editLinks rewrites markdown links to a given href, skipping anything inside
// a code block.
//
// The skip matters more than it sounds. A regex over the whole body would also
// rewrite links inside fenced examples -- and a knowledge base documenting its
// own link format is full of those, so "update my links" would silently
// corrupt the documentation explaining how links work. Code spans are left
// alone for the same reason.
func editLinks(body, href string, replace func(label string) string) string {
	if href == "" {
		return body
	}
	pattern := regexp.MustCompile(`\[([^\]]*)\]\(` + regexp.QuoteMeta(href) + `\)`)
	protected := protectedRanges(body)

	var out strings.Builder
	last := 0
	for _, match := range pattern.FindAllStringSubmatchIndex(body, -1) {
		start, end := match[0], match[1]
		if withinAny(protected, start) {
			continue
		}
		out.WriteString(body[last:start])
		out.WriteString(replace(body[match[2]:match[3]]))
		last = end
	}
	if last == 0 {
		return body
	}
	out.WriteString(body[last:])
	return out.String()
}

type byteRange struct{ start, end int }

// protectedRanges returns the byte ranges of code blocks and code spans, taken
// from the AST rather than guessed at with a fence regex.
func protectedRanges(body string) []byteRange {
	src := []byte(body)
	doc := parser.Parser().Parse(text.NewReader(src))

	var ranges []byteRange
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.HTMLBlock:
			if lines := n.Lines(); lines.Len() > 0 {
				first := lines.At(0)
				last := lines.At(lines.Len() - 1)
				// Widened to the enclosing fence: the Lines segments cover the
				// content only, and a link on the ``` line itself is still
				// inside the example as far as a reader is concerned.
				ranges = append(ranges, byteRange{start: max(0, first.Start-8), end: min(len(src), last.Stop+8)})
			}
			return ast.WalkSkipChildren, nil
		case *ast.CodeSpan:
			// Inline nodes have no Lines() -- calling it panics. Their extent
			// comes from the segments of their child text nodes instead.
			if start, end, ok := inlineSpan(node); ok {
				// Widened by one either side to cover the backticks themselves.
				ranges = append(ranges, byteRange{start: max(0, start-1), end: min(len(src), end+1)})
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return ranges
}

// inlineSpan reports the source extent of an inline node, from its first and
// last text children.
func inlineSpan(n ast.Node) (start, end int, ok bool) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		t, isText := c.(*ast.Text)
		if !isText {
			continue
		}
		if !ok {
			start, ok = t.Segment.Start, true
		}
		end = t.Segment.Stop
	}
	return start, end, ok
}

func withinAny(ranges []byteRange, pos int) bool {
	for _, r := range ranges {
		if pos >= r.start && pos < r.end {
			return true
		}
	}
	return false
}
