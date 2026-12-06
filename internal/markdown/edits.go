package markdown

import (
	"fmt"
	"regexp"
	"strings"
)

// Edits an agent makes to a page, located by the text they touch rather than
// by line numbers or by sending the page back.
//
// Measured on agents keeping a wiki: 39 saves of pages of 5–27 KB changed a
// median of 3% of the page, in 2 to 41 separate places each, and every one
// sent the whole page back. So an edit is a list -- every scattered change in
// one call, applied in order, saved as one revision or not at all -- and each
// change names the exact text it replaces or sits beside. Text anchors mean
// the same thing on a page somebody edited in between, and fail loudly when
// they no longer can; line numbers would quietly hit the wrong line.

// Edit operations.
const (
	OpReplace        = "replace"
	OpInsertAfter    = "insert_after"
	OpInsertBefore   = "insert_before"
	OpAppend         = "append"
	OpReplaceSection = "replace_section"
	OpDeleteSection  = "delete_section"
)

// Edit is one change to a body.
type Edit struct {
	Op string `json:"op"`
	// Old is the exact text replace looks for; New is what it becomes, and
	// may be empty to remove it. Old must occur once, or All replaces every
	// occurrence.
	Old string `json:"old,omitempty"`
	New string `json:"new,omitempty"`
	All bool   `json:"all,omitempty"`
	// Anchor is exact text the insert goes next to: Text becomes new lines
	// after the line Anchor ends on, or before the line it starts on.
	Anchor string `json:"anchor,omitempty"`
	// Text is what insert_*, append and replace_section put in.
	Text string `json:"text,omitempty"`
	// Section is a heading. append, replace_section and delete_section act
	// on it; replace and insert_* look for their text only within it.
	Section string `json:"section,omitempty"`
}

// EditError says which edit of a list could not be applied, and why. Nothing
// of the list was applied.
type EditError struct {
	Index int // from 1
	Op    string
	Err   error
}

func (e EditError) Error() string {
	return fmt.Sprintf("edit %d (%s): %s", e.Index, e.Op, e.Err)
}

func (e EditError) Unwrap() error { return e.Err }

// ApplyEdits applies edits in order, each to the body as the ones before it
// left it. The first that cannot apply stops the rest and is returned as an
// EditError. notes say where an edit matched only by forgiving whitespace or
// quote style, which is worth knowing but not refusing.
func ApplyEdits(body string, edits []Edit) (out string, notes []string, err error) {
	if len(edits) == 0 {
		return "", nil, editErr("no edits given")
	}
	out = body
	for i, e := range edits {
		var note string
		out, note, err = applyEdit(out, e)
		if err != nil {
			return "", nil, EditError{Index: i + 1, Op: e.Op, Err: err}
		}
		if note != "" {
			notes = append(notes, fmt.Sprintf("edit %d (%s): %s", i+1, e.Op, note))
		}
	}
	return out, notes, nil
}

func applyEdit(body string, e Edit) (string, string, error) {
	switch e.Op {
	case OpReplace:
		if e.Old == "" {
			return "", "", editErr("old is empty; say what to replace")
		}
		start, end, err := scope(body, e.Section)
		if err != nil {
			return "", "", err
		}
		spans, note, err := locate(body, e.Old, start, end, e.All)
		if err != nil {
			return "", "", err
		}
		// From the last, so earlier offsets stay true.
		for i := len(spans) - 1; i >= 0; i-- {
			body = body[:spans[i][0]] + e.New + body[spans[i][1]:]
		}
		return body, note, nil

	case OpInsertAfter, OpInsertBefore:
		if e.Anchor == "" {
			return "", "", editErr("anchor is empty; give text the insert goes next to")
		}
		if strings.TrimRight(e.Text, "\n") == "" {
			return "", "", editErr("text is empty; say what to insert")
		}
		start, end, err := scope(body, e.Section)
		if err != nil {
			return "", "", err
		}
		spans, note, err := locate(body, e.Anchor, start, end, false)
		if err != nil {
			return "", "", err
		}
		// As written, on lines of its own: a blank line the text ends with
		// is one its writer wanted between it and what follows.
		lines := e.Text
		if !strings.HasSuffix(lines, "\n") {
			lines += "\n"
		}
		if e.Op == OpInsertAfter {
			at := lineEnd(body, max(spans[0][1]-1, spans[0][0]))
			if at == len(body) && !strings.HasSuffix(body, "\n") {
				lines = "\n" + lines
			}
			return body[:at] + lines + body[at:], note, nil
		}
		at := strings.LastIndexByte(body[:spans[0][0]], '\n') + 1
		return body[:at] + lines + body[at:], note, nil

	case OpAppend:
		if strings.TrimRight(e.Text, "\n") == "" {
			return "", "", editErr("text is empty; say what to append")
		}
		if e.Section == "" {
			return Append(body, e.Text), "", nil
		}
		out, err := AppendToSection(body, e.Section, e.Text)
		return out, "", err

	case OpReplaceSection:
		if e.Section == "" {
			return "", "", editErr("section is empty; name the heading whose content this replaces")
		}
		out, err := ReplaceSection(body, e.Section, e.Text)
		return out, "", err

	case OpDeleteSection:
		if e.Section == "" {
			return "", "", editErr("section is empty; name the heading to delete")
		}
		sec, err := findSection(body, e.Section)
		if err != nil {
			return "", "", err
		}
		return body[:sec.headStart] + body[sec.end:], "", nil

	case "":
		return "", "", editErr("op is missing: replace, insert_after, insert_before, append, replace_section, or delete_section")
	default:
		return "", "", editErr("unknown op %q: use replace, insert_after, insert_before, append, replace_section, or delete_section", e.Op)
	}
}

// scope is the part of body an edit looks in: a section's content, or all.
func scope(body, heading string) (int, int, error) {
	if heading == "" {
		return 0, len(body), nil
	}
	sec, err := findSection(body, heading)
	if err != nil {
		return 0, 0, err
	}
	return sec.bodyStart, sec.end, nil
}

// locate finds want in body[start:end]: exactly once, or at least once when
// all is set. Exact text first. Failing that, the same text with trailing
// spaces, line endings and curly or straight quotes forgiven -- the ways a
// copy of a page most often drifts from the page -- and the note says so.
func locate(body, want string, start, end int, all bool) ([][2]int, string, error) {
	region := body[start:end]
	spans := exactSpans(region, want)
	note := ""
	if len(spans) == 0 {
		spans = looseSpans(region, want)
		if len(spans) > 0 {
			note = "matched once spacing and quote marks were forgiven"
		}
	}
	for i := range spans {
		spans[i][0] += start
		spans[i][1] += start
	}

	switch {
	case len(spans) == 0:
		return nil, "", editErr("%q does not occur%s%s", clip(want, 80), inScope(start, end, len(body)), closest(body, want))
	case len(spans) > 1 && !all:
		lines := make([]string, 0, len(spans))
		for _, sp := range spans {
			lines = append(lines, fmt.Sprint(lineNumber(body, sp[0])))
		}
		return nil, "", editErr("%q occurs %d times (lines %s); include more of the text around it so it occurs once, scope it with section, or set all",
			clip(want, 80), len(spans), strings.Join(lines, ", "))
	}
	return spans, note, nil
}

func inScope(start, end, n int) string {
	if start == 0 && end == n {
		return " in the document"
	}
	return " in that section"
}

func exactSpans(region, want string) [][2]int {
	var out [][2]int
	for from := 0; ; {
		i := strings.Index(region[from:], want)
		if i < 0 {
			return out
		}
		out = append(out, [2]int{from + i, from + i + len(want)})
		from += i + len(want)
	}
}

var quoteClass = map[rune]string{
	'\'': `['‘’]`, '‘': `['‘’]`, '’': `['‘’]`,
	'"': `["“”]`, '“': `["“”]`, '”': `["“”]`,
}

// looseSpans matches want with each line's trailing spaces, \r\n against \n,
// and quote style forgiven.
func looseSpans(region, want string) [][2]int {
	lines := strings.Split(strings.ReplaceAll(want, "\r\n", "\n"), "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		var b strings.Builder
		for _, r := range strings.TrimRight(line, " \t") {
			if class, ok := quoteClass[r]; ok {
				b.WriteString(class)
			} else {
				b.WriteString(regexp.QuoteMeta(string(r)))
			}
		}
		parts = append(parts, b.String())
	}
	re, err := regexp.Compile(strings.Join(parts, `[ \t]*\r?\n`))
	if err != nil {
		return nil
	}
	var out [][2]int
	for _, m := range re.FindAllStringIndex(region, -1) {
		out = append(out, [2]int{m[0], m[1]})
	}
	return out
}

// closest names the line most like the first line of want, so an agent that
// misremembered the text can correct itself without reading the page again.
func closest(body, want string) string {
	target := ""
	for _, l := range strings.Split(want, "\n") {
		if strings.TrimSpace(l) != "" {
			target = strings.TrimSpace(l)
			break
		}
	}
	if target == "" {
		return ""
	}
	best, bestScore, bestLine := "", 0.0, 0
	for i, l := range strings.Split(body, "\n") {
		if score := similarity(target, strings.TrimSpace(l)); score > bestScore {
			best, bestScore, bestLine = l, score, i+1
		}
	}
	if bestScore < 0.5 {
		return ""
	}
	return fmt.Sprintf("; the closest line is %d: %q", bestLine, clip(best, 160))
}

// similarity is the Dice coefficient of two strings' character pairs: cheap,
// and good at "the same sentence with a word changed".
func similarity(a, b string) float64 {
	if a == b {
		return 1
	}
	pairs := func(s string) map[string]int {
		r := []rune(strings.ToLower(s))
		out := map[string]int{}
		for i := 0; i+1 < len(r); i++ {
			out[string(r[i:i+2])]++
		}
		return out
	}
	pa, pb := pairs(a), pairs(b)
	total, shared := 0, 0
	for k, n := range pa {
		total += n
		shared += min(n, pb[k])
	}
	for _, n := range pb {
		total += n
	}
	if total == 0 {
		return 0
	}
	return 2 * float64(shared) / float64(total)
}

func lineNumber(body string, offset int) int {
	return strings.Count(body[:offset], "\n") + 1
}

func clip(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", "⏎")
	return truncate(s, n)
}

/* --------------------------------------------------------------- reading -- */

// Outline lists a document's top-level headings, each with how much it holds,
// so an agent can read the one section it needs instead of the whole page.
func Outline(body string) []OutlineEntry {
	hs := headings(body)
	out := make([]OutlineEntry, 0, len(hs))
	for i, h := range hs {
		end := len(body)
		for _, next := range hs[i+1:] {
			if next.Level <= h.Level {
				end = next.lineStart
				break
			}
		}
		out = append(out, OutlineEntry{Heading: h, Chars: end - h.lineStart})
	}
	return out
}

// OutlineEntry is a heading and the size of its section, subsections included.
type OutlineEntry struct {
	Heading
	Chars int
}

// SectionText is one section, its heading and subsections included, and the
// line it starts on.
func SectionText(body, heading string) (string, int, error) {
	sec, err := findSection(body, heading)
	if err != nil {
		return "", 0, err
	}
	return body[sec.headStart:sec.end], lineNumber(body, sec.headStart), nil
}
