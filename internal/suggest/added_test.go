package suggest

import (
	"reflect"
	"testing"

	"github.com/Co-DNA/codna/internal/document"
)

func TestAddedLinesSaysWhatWasWrittenAndWhatChanged(t *testing.T) {
	diff := "--- before\n+++ after\n@@ -1,6 +1,9 @@\n # Refunds\n \n" +
		"-Within the first three months, refund.\n+Within the first 90 days, refund.\n \n" +
		"+Most requests come in the first two months.\n+\n+- Ask first.\n" +
		" Ask in #support.\n\\ No newline at end of file\n"
	want := []AddedLine{
		{Text: "Within the first 90 days, refund.", Replaced: true},
		{Text: "Most requests come in the first two months."},
		{Text: "- Ask first."},
	}
	if got := AddedLines(diff); !reflect.DeepEqual(got, want) {
		t.Errorf("AddedLines = %+v\nwant %+v", got, want)
	}
	if got := AddedLines(""); got != nil {
		t.Errorf("an empty diff added %v", got)
	}
}

// The file headers are the two lines before the first hunk. Inside a hunk,
// a line is content whatever it starts with: an added "++i;" is "+++i;" in
// the diff, and a removed rule "---" is "----", and neither is a header.
func TestAddedLinesReadEveryLineInAHunk(t *testing.T) {
	diff := document.UnifiedDiff("Intro.\n\n---\n\nOutro.\n", "Intro.\n\n++i;\n\nOutro.\n--- a dash line\n")
	want := []AddedLine{
		{Text: "++i;", Replaced: true},
		{Text: "--- a dash line"},
	}
	if got := AddedLines(diff); !reflect.DeepEqual(got, want) {
		t.Errorf("AddedLines(%q) = %+v\nwant %+v", diff, got, want)
	}
	if got := AddedLines(document.UnifiedDiff("-- keep\n", "-- keep\n+++ new\n")); !reflect.DeepEqual(got, []AddedLine{{Text: "+++ new"}}) {
		t.Errorf("an added line that looks like a header = %+v", got)
	}
}

// A page written whole is every line it holds, whatever a line starts with.
func TestWrittenLinesAreEveryLineOfAPage(t *testing.T) {
	got := WrittenLines("++ counter\n\n--- a rule-like line\n\nPlain.\n")
	want := []AddedLine{{Text: "++ counter"}, {Text: "--- a rule-like line"}, {Text: "Plain."}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WrittenLines = %+v, want %+v", got, want)
	}
	if got := WrittenLines(""); got != nil {
		t.Errorf("an empty page wrote %v", got)
	}
}
