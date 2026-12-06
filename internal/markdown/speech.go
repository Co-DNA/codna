package markdown

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// SpeechText renders a body as words to be read aloud (docs/speech.md): what
// PlainText gives the search index, laid out for a voice. Each block is a line
// of its own, closed as a sentence so the voice pauses after it, and the
// page's own blocks are apart by a blank line, so whoever splits it into
// pieces can cut between paragraphs first.
//
//   - A heading reads as itself, then a pause.
//   - A list reads item by item, each its own sentence.
//   - A table row reads as its cells, "cell, cell.", never as pipes.
//   - Code is left out; a diagram is the word Diagram.
//   - A link reads as its text, and an address written out as its site.
func SpeechText(body string) string {
	src := []byte(body)
	doc := prose.Parser().Parse(text.NewReader(src))
	var paragraphs []string
	for block := doc.FirstChild(); block != nil; block = block.NextSibling() {
		if lines := speechLines(block, src); len(lines) > 0 {
			paragraphs = append(paragraphs, strings.Join(lines, "\n"))
		}
	}
	return strings.Join(paragraphs, "\n\n")
}

// speechLines is one block's words, a line to each of its parts.
func speechLines(block ast.Node, src []byte) []string {
	var lines []string
	add := func(said string) {
		if said = spoken(said); said != "" {
			lines = append(lines, closeSentence(said))
		}
	}
	_ = ast.Walk(block, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if isDiagram(n, src) {
			add("Diagram")
			return ast.WalkSkipChildren, nil
		}
		switch n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.HTMLBlock:
			return ast.WalkSkipChildren, nil
		case *ast.Heading, *ast.Paragraph, *ast.TextBlock:
			add(proseText(n, src))
			return ast.WalkSkipChildren, nil
		case *extast.TableHeader, *extast.TableRow:
			var cells []string
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if t := spoken(proseText(c, src)); t != "" {
					cells = append(cells, strings.TrimRight(t, ".;,"))
				}
			}
			add(strings.Join(cells, ", "))
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return lines
}

// bareURL is an address written out in the text, which a voice would spell.
var bareURL = regexp.MustCompile(`\bhttps?://[^\s<>()\[\]]+`)

// spoken is inline prose as a voice should say it: one line, addresses
// written out read as their site, and nothing left that is only marks.
func spoken(s string) string {
	s = bareURL.ReplaceAllStringFunc(s, func(addr string) string {
		u, err := url.Parse(strings.TrimRight(addr, ".,;:!?"))
		if err != nil || u.Host == "" {
			return ""
		}
		return strings.TrimPrefix(u.Hostname(), "www.")
	})
	s = strings.Join(strings.Fields(s), " ")
	if strings.Trim(s, "-*_|=#>`~·•. ") == "" {
		return ""
	}
	return s
}

// closeSentence ends a line as a sentence, so the voice pauses after it.
func closeSentence(s string) string {
	if endsSentence(s) {
		return s
	}
	return s + "."
}
