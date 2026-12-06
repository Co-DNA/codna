package suggest

import "strings"

// AddedLine is a line an accepted suggestion put into a page: the page shows
// where its text still stands as the AI's (the strand margin).
type AddedLine struct {
	Text string
	// Replaced says it took the place of lines taken out at the same spot:
	// the AI changed the text there, rather than wrote it fresh.
	Replaced bool
}

// AddedLines reads the lines a suggestion's diff puts in, in order, leaving
// out blank ones. The diff is the one the suggester saw (line by line, as
// markdown is written: a paragraph is a line), so a paragraph the AI
// rewrote is one added line that replaced one taken out.
//
// The file headers ("--- before", "+++ after") are the lines before the
// first hunk. Inside one, every line is the page's: an added "++i;" reads
// "+++i;" and a removed rule "---" reads "----", and neither is a header.
func AddedLines(diff string) []AddedLine {
	var out []AddedLine
	var added []string
	removed, inHunk := false, false
	flush := func() {
		for _, a := range added {
			if strings.TrimSpace(a) != "" {
				out = append(out, AddedLine{Text: a, Replaced: removed})
			}
		}
		added, removed = nil, false
	}
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			// A hunk starts, and a change group ends. Inside a hunk a line
			// of the page starts with " ", "+" or "-", never "@@".
			inHunk = true
			flush()
		case !inHunk:
			// The file headers, and anything else before the first hunk.
		case strings.HasPrefix(line, "+"):
			added = append(added, line[1:])
		case strings.HasPrefix(line, "-"):
			removed = true
		case strings.HasPrefix(line, `\`):
			// "\ No newline at end of file"
		default:
			// A line kept: a change group ends.
			flush()
		}
	}
	flush()
	return out
}

// WrittenLines is every line of a page written whole (its first version),
// leaving out blank ones: what AddedLines reads from a diff that adds them
// all, with no diff to misread.
func WrittenLines(content string) []AddedLine {
	var out []AddedLine
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, AddedLine{Text: line})
		}
	}
	return out
}
