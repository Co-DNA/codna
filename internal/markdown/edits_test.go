package markdown_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/markdown"
)

const glossary = `# Glossary

Plain meanings first, then where each shows up.

## Products

- **MERE** — the mortgage product.
- **CNL** — consumer loans.

## Systems

- **Omni** — the core banking system.
- **CIAM** — customer identity.

## Loyalty

- **Accrual** — points earned.
`

func apply(t *testing.T, body string, edits ...markdown.Edit) string {
	t.Helper()
	out, _, err := markdown.ApplyEdits(body, edits)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEditsAreAppliedInOrderAsOne(t *testing.T) {
	got := apply(t, glossary,
		markdown.Edit{Op: "replace", Old: "the mortgage product", New: "the mortgage product line"},
		markdown.Edit{Op: "replace", Old: "core banking system", New: "core banking platform"},
		markdown.Edit{Op: "insert_after", Anchor: "**CNL** — consumer loans.", Text: "- **SLO** — secured loan offer."},
		markdown.Edit{Op: "insert_before", Anchor: "## Loyalty", Text: "## Data\n\n- **T1/T2** — data tiers.\n\n"},
		markdown.Edit{Op: "append", Section: "Loyalty", Text: "- **Funder** — who pays for points."},
	)
	for _, want := range []string{
		"the mortgage product line.",
		"core banking platform.",
		"- **CNL** — consumer loans.\n- **SLO** — secured loan offer.\n\n## Systems",
		"customer identity.\n\n## Data\n\n- **T1/T2** — data tiers.\n\n## Loyalty",
		"points earned.\n- **Funder** — who pays for points.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestEachOperation(t *testing.T) {
	cases := []struct {
		name string
		body string
		edit markdown.Edit
		want string
	}{
		{"replace removes with an empty new", "keep, drop\n", markdown.Edit{Op: "replace", Old: ", drop"}, "keep\n"},
		{"replace every occurrence", "a b a\n", markdown.Edit{Op: "replace", Old: "a", New: "c", All: true}, "c b c\n"},
		{"replace within a section", "## One\n\nx\n\n## Two\n\nx\n", markdown.Edit{Op: "replace", Old: "x", New: "y", Section: "Two"}, "## One\n\nx\n\n## Two\n\ny\n"},
		{"insert after the last line", "a\nb", markdown.Edit{Op: "insert_after", Anchor: "b", Text: "c"}, "a\nb\nc\n"},
		{"insert after an anchor mid-line goes after its line", "one two\nthree\n", markdown.Edit{Op: "insert_after", Anchor: "one", Text: "between"}, "one two\nbetween\nthree\n"},
		{"insert before the first line", "a\n", markdown.Edit{Op: "insert_before", Anchor: "a", Text: "first"}, "first\na\n"},
		{"append to the page", "a\n", markdown.Edit{Op: "append", Text: "b"}, "a\nb\n"},
		{"replace a section", "## Log\n\nold\n\n## Next\n", markdown.Edit{Op: "replace_section", Section: "Log", Text: "new"}, "## Log\n\nnew\n\n## Next\n"},
		{"delete a section", "## Keep\n\nk\n\n## Drop\n\nd\n### Sub\n\ns\n\n## After\n", markdown.Edit{Op: "delete_section", Section: "Drop"}, "## Keep\n\nk\n\n## After\n"},
		{"delete the last section", "## Keep\n\nk\n\n## Drop\n\nd\n", markdown.Edit{Op: "delete_section", Section: "Drop"}, "## Keep\n\nk\n\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := apply(t, c.body, c.edit); got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

// A copy of a page drifts from it in small ways -- a trailing space, a
// straight quote where the page has a curly one. Those are forgiven, and
// said to have been.
func TestForgivingMatches(t *testing.T) {
	body := "The bank’s “core” system.  \nNext line.\n"
	out, notes, err := markdown.ApplyEdits(body, []markdown.Edit{{
		Op: "replace", Old: "The bank's \"core\" system.\nNext", New: "The platform.\nNext",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if out != "The platform.\nNext line.\n" {
		t.Errorf("got %q", out)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "forgiven") {
		t.Errorf("notes = %v", notes)
	}
}

func TestAnEditThatCannotApplySaysWhereAndWhy(t *testing.T) {
	cases := []struct {
		name  string
		edits []markdown.Edit
		want  []string
	}{
		{"missing text points at the closest line",
			[]markdown.Edit{{Op: "replace", Old: "the core bank system", New: "x"}},
			[]string{"edit 1 (replace)", "does not occur", "closest line is 12", "core banking system"}},
		{"repeated text says where each is",
			[]markdown.Edit{{Op: "replace", Old: "**", New: "*"}},
			[]string{"occurs", "lines 7, 7, 8, 8", "set all"}},
		{"the second of two edits, and nothing applied",
			[]markdown.Edit{{Op: "replace", Old: "Glossary", New: "Terms"}, {Op: "append", Section: "Nowhere", Text: "x"}},
			[]string{"edit 2 (append)", `no heading "Nowhere"`}},
		{"an edit sees what the one before it did",
			[]markdown.Edit{{Op: "replace", Old: "## Loyalty", New: "## Rewards"}, {Op: "append", Section: "Loyalty", Text: "x"}},
			[]string{"edit 2 (append)", "no heading"}},
		{"an unknown op",
			[]markdown.Edit{{Op: "rewrite", Text: "x"}},
			[]string{"edit 1 (rewrite)", "unknown op"}},
		{"nothing to do", nil, []string{"no edits given"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, _, err := markdown.ApplyEdits(glossary, c.edits)
			if err == nil {
				t.Fatalf("applied:\n%s", out)
			}
			var edit markdown.ErrEdit
			if !errors.As(err, &edit) {
				t.Errorf("err = %T, want an edit error", err)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not say %q", err, w)
				}
			}
		})
	}
}

func TestOutlineAndOneSection(t *testing.T) {
	outline := markdown.Outline(glossary)
	var got []string
	for _, h := range outline {
		got = append(got, strings.Repeat("#", h.Level)+" "+h.Text)
	}
	if strings.Join(got, "|") != "# Glossary|## Products|## Systems|## Loyalty" {
		t.Errorf("outline = %v", got)
	}
	if outline[2].Line != 10 || outline[0].Chars != len(glossary) {
		t.Errorf("systems at line %d, glossary %d chars", outline[2].Line, outline[0].Chars)
	}

	text, line, err := markdown.SectionText(glossary, "Systems")
	if err != nil {
		t.Fatal(err)
	}
	if line != 10 || !strings.HasPrefix(text, "## Systems\n") || strings.Contains(text, "Loyalty") {
		t.Errorf("section at %d:\n%s", line, text)
	}
}
