package markdown

import (
	"fmt"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Source is a data page a dashboard draws from (docs/adr/0042): a link on a
// line of its own under the page's Data heading. Its text is the name the
// drawing reads the page's datasets by.
type Source struct {
	Name string
	Href string
}

// Sources are the data pages a page names, in order: under its Data
// heading, each paragraph that is nothing but links to other pages, one to a
// line, whose text can name a dataset. A name written twice is its first
// link. A link anywhere else in the page is an ordinary link.
func Sources(body string) []Source {
	src := []byte(body)
	doc := parser.Parser().Parse(text.NewReader(src))
	var out []Source
	seen := map[string]bool{}
	inData := false
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*ast.Heading); ok {
			// Its section runs to the next heading of its level or above.
			if h.Level <= 2 {
				inData = h.Level == 2 && normalizeHeading(inlineText(h, src)) == normalizeHeading(DataHeading)
			}
			continue
		}
		p, ok := n.(*ast.Paragraph)
		if !inData || !ok {
			continue
		}
		// All of the paragraph, or none of it: a sentence with a link in it
		// names no data page.
		for _, s := range onlySources(p, src) {
			if !seen[s.Name] {
				seen[s.Name] = true
				out = append(out, s)
			}
		}
	}
	return out
}

// onlySources are the links of a paragraph that holds nothing but links to
// pages, each named as a dataset can be; nil for any other paragraph.
func onlySources(p *ast.Paragraph, src []byte) []Source {
	var found []Source
	for c := p.FirstChild(); c != nil; c = c.NextSibling() {
		switch t := c.(type) {
		case *ast.Link:
			name, href := strings.TrimSpace(inlineText(t, src)), strings.TrimSpace(string(t.Destination))
			if !ValidDatasetName(name) || href == "" || strings.HasPrefix(href, "//") ||
				strings.HasPrefix(href, "#") || scheme.MatchString(href) {
				return nil
			}
			found = append(found, Source{Name: name, Href: href})
		case *ast.Text:
			// Between two links there is only the end of a line.
			if strings.TrimSpace(string(t.Segment.Value(src))) != "" {
				return nil
			}
		default:
			return nil
		}
	}
	return found
}

// HasDataHeading says whether the page has the heading its datasets and data
// pages go under.
func HasDataHeading(body string) bool { return hasDataHeading(body) }

// SourceChange names a data page for a page to draw from, or, with an empty
// Href, takes the one of that name out.
type SourceChange struct {
	Name string
	Href string
}

// SetSources writes the data pages a page names: each change replaces the
// link of its name, in place, or is added under the Data heading, before the
// datasets, with the heading itself when the page has none. An empty Href
// takes the link out. Everything else in the page stays as it is.
func SetSources(body string, changes []SourceChange) (string, error) {
	if len(changes) == 0 {
		return body, nil
	}
	have := map[string]bool{}
	for _, s := range Sources(body) {
		have[s.Name] = true
	}
	done := map[string]bool{}
	for _, c := range changes {
		if !ValidDatasetName(c.Name) {
			return "", fmt.Errorf("%q cannot name a data page: letters, digits, - and _, up to 64", c.Name)
		}
		if done[c.Name] {
			return "", fmt.Errorf("the data page %s is given twice", c.Name)
		}
		done[c.Name] = true
		if strings.ContainsAny(c.Href, "()<> \n") {
			return "", fmt.Errorf("the data page %s has an address that cannot be linked", c.Name)
		}
	}

	lines := strings.Split(body, "\n")
	// The Data section: from its heading to the next heading of its level or
	// above, by line, outside code blocks.
	heading, end := -1, len(lines)
	fenced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		if heading < 0 {
			if strings.HasPrefix(trimmed, "## ") && normalizeHeading(trimmed) == normalizeHeading(DataHeading) {
				heading = i
			}
			continue
		}
		if strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "## ") {
			end = i
			break
		}
	}

	var add []string
	drop := map[int]bool{}
	last := -1 // the last line that names a data page
	for _, c := range changes {
		at := -1
		if have[c.Name] && heading >= 0 {
			prefix := "[" + c.Name + "]("
			for i := heading + 1; i < end; i++ {
				t := strings.TrimSpace(lines[i])
				if strings.HasPrefix(t, prefix) && strings.HasSuffix(t, ")") && !strings.Contains(t[len(prefix):len(t)-1], ")") {
					at = i
					break
				}
			}
		}
		switch {
		case at >= 0 && c.Href == "":
			drop[at] = true
		case at >= 0:
			lines[at] = "[" + c.Name + "](" + c.Href + ")"
		case c.Href != "":
			add = append(add, "["+c.Name+"]("+c.Href+")")
		}
	}
	if heading >= 0 {
		for i := heading + 1; i < end; i++ {
			t := strings.TrimSpace(lines[i])
			if !drop[i] && strings.HasPrefix(t, "[") && strings.HasSuffix(t, ")") && len(onlySourceLine(t)) > 0 {
				last = i
			}
		}
	}

	var out []string
	for i, line := range lines {
		if drop[i] {
			// The blank line after a link that was alone goes with it.
			alone := (i == 0 || strings.TrimSpace(lines[i-1]) == "" || drop[i-1]) &&
				i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == ""
			if alone {
				drop[i+1] = true
			}
			continue
		}
		out = append(out, line)
		if len(add) == 0 {
			continue
		}
		switch {
		case last >= 0 && i == last:
			out = append(out, add...)
			add = nil
		case last < 0 && heading >= 0 && i == heading:
			out = append(out, "")
			out = append(out, add...)
			add = nil
			// A blank line between them and what follows, or they would be
			// the first lines of its paragraph.
			if i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" {
				out = append(out, "")
			}
		}
	}
	result := strings.Join(out, "\n")
	if len(add) > 0 {
		// No Data heading yet: it goes at the end, with the links under it.
		result = strings.TrimRight(result, "\n")
		if result != "" {
			result += "\n\n"
		}
		result += DataHeading + "\n\n" + strings.Join(add, "\n") + "\n"
	}
	// This writes by line and Sources reads the page as markdown. Where the
	// two disagree -- a Data section written by hand in a way this does not
	// follow -- the page would name something else than was asked, so it is
	// refused, not saved.
	now := map[string]string{}
	for _, s := range Sources(result) {
		now[s.Name] = s.Href
	}
	for _, c := range changes {
		if now[c.Name] != c.Href {
			return "", fmt.Errorf("the page's Data section is written in a way the data page %s cannot be put into: "+
				"under a ## Data heading, give each data page a line of its own, a link whose text is its name, with a blank line before prose", c.Name)
		}
	}
	return result, nil
}

// onlySourceLine is the data page a line names, when the line is nothing but
// one link to a page.
func onlySourceLine(line string) []Source {
	for _, s := range Sources(DataHeading + "\n\n" + line + "\n") {
		return []Source{s}
	}
	return nil
}
