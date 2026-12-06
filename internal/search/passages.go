package search

import (
	"strings"
)

// A page is embedded in passages (docs/adr/0064): one vector over a long
// page averages every topic in it into something that matches nothing well.
// A passage is a stretch of text under one heading, with the headings above
// it written first, so it says what it is about on its own.

const (
	// passageSize is about how long a passage is, in bytes: some four
	// hundred tokens of English.
	passageSize = 1600
	// maxPassages bounds what one page is cut into; past it, the rest of a
	// very long page is not embedded, and is still found by its words.
	maxPassages = 200
)

// Passages cuts a page's markdown into passages for embedding, in order. A
// page with no text to speak of is one passage: its title is embedded with
// each, so it can still be found.
func Passages(content string) []string {
	var (
		out      []string
		headings []string // the headings above the text being gathered
		body     strings.Builder
		fenced   bool
	)
	flush := func() {
		text := strings.TrimSpace(body.String())
		body.Reset()
		if text == "" || len(out) >= maxPassages {
			return
		}
		if path := strings.Join(headings, " > "); path != "" {
			text = path + "\n\n" + text
		}
		out = append(out, text)
	}
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
		}
		if level, title := heading(line); level > 0 && !fenced {
			flush()
			if level-1 < len(headings) {
				headings = headings[:level-1]
			}
			headings = append(headings, title)
			continue
		}
		// A passage ends at a blank line once it is long enough, so it is
		// cut between paragraphs and never through one. A paragraph longer
		// than a passage is cut where it stands.
		if (trimmed == "" && body.Len() >= passageSize) || body.Len() >= 2*passageSize {
			flush()
		}
		body.WriteString(line)
		body.WriteByte('\n')
	}
	flush()

	if len(out) == 0 {
		return []string{strings.TrimSpace(content)}
	}
	return out
}

// heading reads an ATX heading: its level, 1 to 6, and its text; 0 when the
// line is none.
func heading(line string) (int, string) {
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level >= len(line) || line[level] != ' ' {
		return 0, ""
	}
	return level, strings.TrimSpace(strings.TrimRight(strings.TrimSpace(line[level:]), "#"))
}
