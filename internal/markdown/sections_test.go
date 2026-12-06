package markdown_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/markdown"
)

const people = `# Theodor

Works on the Radium proposals.

## Log

- 2026-10-12 shared se/ for reading

## Notes

Prefers email.
`

func TestAppend(t *testing.T) {
	cases := []struct{ name, body, add, want string }{
		{"continues a list", "- a\n", "- b", "- a\n- b\n"},
		{"onto a page without a final newline", "- a", "- b", "- a\n- b\n"},
		{"onto an empty page", "", "first", "first\n"},
		{"a blank line only when asked", "para\n", "\nnew para", "para\n\nnew para\n"},
		{"nothing to add", "x\n", "", "x\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := markdown.Append(c.body, c.add); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestAppendToSection(t *testing.T) {
	cases := []struct{ name, body, heading, add, want string }{
		{"after the section's last line, before the next heading", people, "Log", "- 2026-10-14 gave write",
			strings.Replace(people, "for reading\n", "for reading\n- 2026-10-14 gave write\n", 1)},
		{"the heading written with its #s, in any case", people, "## log", "- x",
			strings.Replace(people, "for reading\n", "for reading\n- x\n", 1)},
		{"to the last section", people, "Notes", "And calls.",
			people + "And calls.\n"},
		{"to an empty section", "## Log\n\n## Next\n", "Log", "- a", "## Log\n\n- a\n\n## Next\n"},
		{"with no blank lines around", "## Log\n- a\n## Next", "Log", "- b", "## Log\n- a\n- b\n## Next"},
		{"under a heading on the last line", "## Log", "Log", "- a", "## Log\n\n- a\n"},
		{"past its subsections", "## Log\n- a\n### Old\n- o\n## Next\n", "Log", "- b",
			"## Log\n- a\n### Old\n- o\n- b\n## Next\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := markdown.AppendToSection(c.body, c.heading, c.add)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got\n%q\nwant\n%q", got, c.want)
			}
		})
	}
}

func TestReplaceSection(t *testing.T) {
	got, err := markdown.ReplaceSection(people, "Log", "- only this\n")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(people, "- 2026-10-12 shared se/ for reading\n", "- only this\n", 1)
	if got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}

	t.Run("the last section", func(t *testing.T) {
		got, err := markdown.ReplaceSection(people, "Notes", "Prefers calls.")
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.Replace(people, "Prefers email.", "Prefers calls.", 1); got != want {
			t.Errorf("got %q", got)
		}
	})
	t.Run("emptied", func(t *testing.T) {
		got, err := markdown.ReplaceSection("## Log\n\n- a\n\n## Next\n", "Log", "")
		if err != nil {
			t.Fatal(err)
		}
		if got != "## Log\n\n## Next\n" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("a setext heading keeps its underline", func(t *testing.T) {
		got, err := markdown.ReplaceSection("Log\n---\n\nold\n", "Log", "new")
		if err != nil {
			t.Fatal(err)
		}
		if got != "Log\n---\n\nnew\n" {
			t.Errorf("got %q", got)
		}
	})
}

func TestSectionsAreFoundOnlyWhereTheyAre(t *testing.T) {
	body := "## Log\n\n- a\n\n```markdown\n## Notes\n```\n\n> ## Quoted\n\n## Log\n"
	cases := []struct{ name, heading, want string }{
		{"a heading in a code block is not one", "Notes", "no heading"},
		{"nor is one in a quote", "Quoted", "no heading"},
		{"two of the same are refused", "Log", "2 headings"},
		{"an empty heading is refused", "  ", "no heading given"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := markdown.ReplaceSection(body, c.heading, "x")
			var edit markdown.ErrEdit
			if !errors.As(err, &edit) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one saying %q", err, c.want)
			}
		})
	}
}
