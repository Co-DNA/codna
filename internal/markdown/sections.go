package markdown

import (
	"fmt"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Partial edits: adding a line to a page, or rewriting one part of it,
// without sending the whole page back. An agent keeping a log on a people
// page otherwise re-sends every word of it to add one line -- slow, and one
// slip away from losing someone else's edit made in between.

// ErrEdit is what a partial edit that cannot be applied wraps: a heading that
// is not there, or text that does not occur exactly once. The caller is told
// why rather than given a guess.
type ErrEdit struct{ msg string }

func (e ErrEdit) Error() string { return e.msg }

func editErr(format string, args ...any) error { return ErrEdit{fmt.Sprintf(format, args...)} }

// Append adds text at the end of body, on its own line.
//
// No blank line is put in between: appending "- another entry" to a page that
// ends in a list continues the list. Text that wants a paragraph of its own
// says so with a blank line of its own.
func Append(body, addition string) string {
	addition = strings.TrimRight(addition, "\n")
	if addition == "" {
		return body
	}
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return body + addition + "\n"
}

// AppendToSection adds text at the end of the section under heading, after
// its last line and before the blank lines that separate it from the next
// heading.
func AppendToSection(body, heading, addition string) (string, error) {
	sec, err := findSection(body, heading)
	if err != nil {
		return "", err
	}
	addition = strings.TrimRight(addition, "\n")
	if addition == "" {
		return body, nil
	}

	// After the section's last non-blank line, or straight after the
	// heading when the section is empty.
	at := sec.bodyStart
	if content := strings.TrimRight(body[sec.bodyStart:sec.end], " \t\n"); content != "" {
		at = sec.bodyStart + len(content)
		addition = "\n" + addition
	} else {
		addition = "\n" + addition + "\n"
	}
	if at == sec.bodyStart && !strings.HasSuffix(body[:at], "\n") {
		// A heading on the last line of the page, with no newline after it.
		addition = "\n" + addition
	}
	rest := body[at:]
	if rest == "" && !strings.HasSuffix(addition, "\n") {
		addition += "\n" // the page ends with a newline, as it did
	}
	return body[:at] + addition + rest, nil
}

// ReplaceSection rewrites what is under heading, up to the next heading of
// the same or a higher level, keeping the heading itself.
func ReplaceSection(body, heading, content string) (string, error) {
	sec, err := findSection(body, heading)
	if err != nil {
		return "", err
	}
	content = strings.Trim(content, "\n")
	head := body[:sec.bodyStart]
	if !strings.HasSuffix(head, "\n") {
		head += "\n"
	}
	var b strings.Builder
	b.WriteString(head)
	if content != "" {
		b.WriteString("\n")
		b.WriteString(content)
		b.WriteString("\n")
	}
	if sec.end < len(body) {
		b.WriteString("\n") // a blank line before the next heading
		b.WriteString(body[sec.end:])
	}
	return b.String(), nil
}

/* ---------------------------------------------------------------- finding -- */

type section struct {
	// headStart is where the heading's line begins. bodyStart is where the
	// section's content begins: the start of the line after its heading. end
	// is where the next heading of the same or a higher level begins, or the
	// end of the body.
	headStart, bodyStart, end int
}

// findSection locates a section by its heading's text, from the AST, so a
// "## Log" inside a fenced example is not a heading. Only top-level headings
// make sections; one inside a list or a quote is part of what holds it.
//
// The heading may be given with or without its #s, and matches regardless of
// case. Two headings with the same text are refused rather than picked
// between.
func findSection(body, heading string) (section, error) {
	want := normalizeHeading(heading)
	if want == "" {
		return section{}, editErr("no heading given")
	}
	all := headings(body)
	var matches []int
	for i, h := range all {
		if normalizeHeading(h.Text) == want {
			matches = append(matches, i)
		}
	}

	switch len(matches) {
	case 0:
		return section{}, editErr("no heading %q in the document", strings.TrimSpace(heading))
	case 1:
	default:
		lines := make([]string, 0, len(matches))
		for _, i := range matches {
			lines = append(lines, fmt.Sprint(all[i].Line))
		}
		return section{}, editErr("%d headings read %q (lines %s); edit the whole document, or one of them by its text",
			len(matches), strings.TrimSpace(heading), strings.Join(lines, ", "))
	}

	i := matches[0]
	sec := section{headStart: all[i].lineStart, bodyStart: all[i].afterLines, end: len(body)}
	for _, next := range all[i+1:] {
		if next.Level <= all[i].Level {
			sec.end = next.lineStart
			break
		}
	}
	return sec, nil
}

// Heading is one top-level heading of a document: what an outline lists and
// what a section is named by.
type Heading struct {
	Level int
	Text  string
	// Line is where it is, counting from 1.
	Line int
	// lineStart and afterLines bound the heading's own lines in the body.
	lineStart, afterLines int
}

// headings finds the top-level headings, from the AST, so a "## Log" inside a
// fenced example is not one. One inside a list or a quote is part of what
// holds it, and makes no section.
func headings(body string) []Heading {
	src := []byte(body)
	doc := parser.Parser().Parse(text.NewReader(src))
	var out []Heading
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		h, ok := n.(*ast.Heading)
		if !ok || h.Lines().Len() == 0 {
			continue
		}
		first, last := h.Lines().At(0), h.Lines().At(h.Lines().Len()-1)
		lineStart := strings.LastIndexByte(body[:first.Start], '\n') + 1
		after := lineEnd(body, last.Stop)
		// A setext heading's text is followed by its underline, which
		// belongs to the heading rather than to the section.
		if !strings.HasPrefix(strings.TrimLeft(body[lineStart:], " "), "#") && after < len(body) {
			after = lineEnd(body, after)
		}
		out = append(out, Heading{
			Level: h.Level, Text: inlineText(h, src),
			Line:      strings.Count(body[:lineStart], "\n") + 1,
			lineStart: lineStart, afterLines: after,
		})
	}
	return out
}

// lineEnd is the offset just past the newline ending the line holding pos,
// or the end of body.
func lineEnd(body string, pos int) int {
	if pos >= len(body) {
		return len(body)
	}
	if i := strings.IndexByte(body[pos:], '\n'); i >= 0 {
		return pos + i + 1
	}
	return len(body)
}

func normalizeHeading(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#")
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
