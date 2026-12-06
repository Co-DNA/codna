package refdoc_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/mcpserver"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/refdoc"
)

// everyTool is the tools of a server that has every service. Some tools are
// offered only when their service is there (comments, checks, feedback, gaps,
// naming speakers); built from an empty Config, the reference left those out
// and counted seven too few. Nothing is called, so empty services do.
func everyTool() []*mcp.Tool {
	return mcpserver.New(mcpserver.Config{
		Comments:   &comment.Service{},
		Checks:     &check.Service{},
		Reads:      &reads.Service{},
		Gaps:       &gap.Service{},
		Recordings: &recording.Service{},
	}).Tools()
}

func TestReferenceTools(t *testing.T) {
	tools := everyTool()

	var b bytes.Buffer
	b.WriteString(refdoc.Header)
	fmt.Fprintf(&b, `# MCP tools

What an agent connected to CoDNA is offered: %d tools, each as `+"`tools/list`"+` describes it to the
model. How an agent connects, and what it is told when it does, are in [MCP server](../mcp.md).
Every tool acts as the person the agent signed in as, and sees only what they can.
`, len(tools))
	for _, tool := range tools {
		fmt.Fprintf(&b, "\n## %s\n\n", tool.Name)
		if tool.Title != "" {
			fmt.Fprintf(&b, "**%s.** ", strings.TrimSuffix(tool.Title, "."))
		}
		b.WriteString(effect(tool.Annotations) + "\n\n")
		b.WriteString(prose(tool.Description) + "\n\n")

		if in := inputs(tool.InputSchema.(*jsonschema.Schema), ""); in == "" {
			b.WriteString("No inputs.\n")
		} else {
			b.WriteString("Inputs:\n\n" + in)
		}
		if out, ok := tool.OutputSchema.(*jsonschema.Schema); ok && len(out.Properties) > 0 {
			fmt.Fprintf(&b, "\nAnswers with `%s`.\n", strings.Join(ordered(out), "`, `"))
		}
	}
	refdoc.Check(t, "tools.md", b.Bytes())
}

// docs/mcp.md introduces the tools in a table of its own, grouped by what
// they do. It has to name every one, and call it read or write as its
// annotations do.
func TestMCPGuideNamesEveryTool(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(refdoc.Root(t), "docs", "mcp.md"))
	if err != nil {
		t.Fatal(err)
	}
	said := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		cells := strings.Split(line, "|")
		if !strings.HasPrefix(line, "| `") || len(cells) < 4 {
			continue
		}
		for _, name := range regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(cells[1], -1) {
			said[name[1]] = strings.TrimSpace(cells[2])
		}
	}
	for _, tool := range everyTool() {
		want := "write"
		if tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
			want = "read"
		}
		switch got, ok := said[tool.Name]; {
		case !ok:
			t.Errorf("docs/mcp.md does not list %s", tool.Name)
		case got != want:
			t.Errorf("docs/mcp.md calls %s %q; it is %s", tool.Name, got, want)
		}
	}
}

// effect says in words what a tool's annotations promise. A tool that is not
// read-only is taken as destructive unless it says otherwise, as the MCP
// specification takes it.
func effect(a *mcp.ToolAnnotations) string {
	if a == nil {
		return "Changes things."
	}
	if a.ReadOnlyHint {
		return "Reads only."
	}
	s := "Changes things, and may overwrite or remove them."
	if a.DestructiveHint != nil && !*a.DestructiveHint {
		s = "Adds things, and removes nothing."
	}
	if a.IdempotentHint {
		s += " Repeating it changes nothing more."
	}
	return s
}

// inputs lists a schema's properties, and under a list of objects, the
// fields of each.
func inputs(s *jsonschema.Schema, indent string) string {
	var b strings.Builder
	for _, name := range ordered(s) {
		p := s.Properties[name]
		kind := typeOf(p)
		if slices.Contains(s.Required, name) {
			kind += ", required"
		}
		fmt.Fprintf(&b, "%s- `%s` (%s)", indent, name, kind)
		if p.Description != "" {
			b.WriteString(": " + strings.ReplaceAll(escape(p.Description), "\n", " "))
		}
		b.WriteString("\n")
		if p.Items != nil && len(p.Items.Properties) > 0 {
			b.WriteString(inputs(p.Items, indent+"  "))
		}
	}
	return b.String()
}

func typeOf(s *jsonschema.Schema) string {
	types := slices.DeleteFunc(append([]string{s.Type}, s.Types...), func(t string) bool { return t == "" || t == "null" })
	if len(types) != 1 {
		return strings.Join(types, " or ")
	}
	switch types[0] {
	case "array":
		if s.Items == nil {
			return "list"
		}
		return "list of " + typeOf(s.Items) + "s"
	case "boolean":
		return "true or false"
	}
	return types[0]
}

// prose is a description, written for a model as plain text, as markdown
// that shows the same text: its indented lines, a script's contract or a
// table of operations, keep their layout in a block, and nothing in the rest
// is taken for markup.
func prose(desc string) string {
	lines := strings.Split(desc, "\n")
	indented := func(i int) bool {
		return i < len(lines) && (strings.HasPrefix(lines[i], " ") || strings.HasPrefix(lines[i], "\t"))
	}
	var parts []string
	for i := 0; i < len(lines); {
		j := i
		if indented(i) {
			// A blank line between indented ones stays in the block.
			for indented(j) || lines[j] == "" && indented(j+1) {
				j++
			}
			parts = append(parts, "```text\n"+strings.Join(lines[i:j], "\n")+"\n```")
		} else {
			for j < len(lines) && !indented(j) {
				lines[j] = escape(lines[j])
				j++
			}
			if para := strings.Trim(strings.Join(lines[i:j], "\n"), "\n"); para != "" {
				parts = append(parts, para)
			}
		}
		i = j
	}
	return strings.Join(parts, "\n\n")
}

// escape keeps plain text from being read as markdown.
func escape(s string) string {
	var b strings.Builder
	runes := []rune(s)
	word := func(i int) bool {
		return i >= 0 && i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]))
	}
	for i, r := range runes {
		switch {
		case strings.ContainsRune("\\`*<[]", r),
			r == '_' && !(word(i-1) && word(i+1)),
			r == '#' && strings.TrimSpace(string(runes[:i])) == "":
			b.WriteRune('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ordered is a schema's properties in the order their fields are declared.
func ordered(s *jsonschema.Schema) []string {
	names := slices.Clone(s.PropertyOrder)
	var rest []string
	for name := range s.Properties {
		if !slices.Contains(names, name) {
			rest = append(rest, name)
		}
	}
	slices.Sort(rest)
	return append(names, rest...)
}
