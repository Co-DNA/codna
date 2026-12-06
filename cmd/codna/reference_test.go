package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/refdoc"
)

// docs/reference/cli.md is the help, and then each command's flags as -h
// prints them, asked of the commands themselves. A command that did anything
// before parsing its flags would fail here: -h has to be safe to type.
func TestReferenceCLI(t *testing.T) {
	// Should a command get past its flags anyway, it finds no database.
	t.Setenv("DATABASE_URL", "")
	t.Setenv("TYPESENSE_API_KEY", "")
	var got *flag.FlagSet
	describing = func(fs *flag.FlagSet) { got = fs }
	t.Cleanup(func() { describing = nil })

	var b bytes.Buffer
	b.WriteString(refdoc.Header)
	b.WriteString("# Command line\n\nEvery command of `codna`, the one binary that runs CoDNA and everything around it, " +
		"with each command's flags.\n\n`codna help` prints this:\n\n")
	b.WriteString("```text\n" + usageText + "```\n\n")
	b.WriteString("Below are each command's flags, as `-h` prints them. A flag can come before or after the " +
		"arguments: `codna people create dana@acme.test --name Dana`. Every command reads its configuration " +
		"from the environment; see [Settings](settings.md).\n")

	for _, c := range commands {
		fmt.Fprintf(&b, "\n## %s\n", c.name)
		invocations := [][]string{nil}
		if len(c.subs) > 0 {
			invocations = nil
			for _, sub := range c.subs {
				invocations = append(invocations, []string{sub})
			}
		}
		for _, args := range invocations {
			name := strings.TrimSpace(c.name + " " + strings.Join(args, " "))
			got = nil
			if err := c.run(context.Background(), args); got == nil {
				t.Errorf("codna %s did not parse its flags before anything else (it returned %v)", name, err)
				continue
			}
			if len(args) > 0 {
				fmt.Fprintf(&b, "\n### %s\n", name)
			}
			var flags bytes.Buffer
			got.SetOutput(&flags)
			got.PrintDefaults()
			if flags.Len() == 0 {
				b.WriteString("\nNo flags.\n")
			} else {
				b.WriteString("\n```text\n" + flags.String() + "```\n")
			}
		}
	}
	refdoc.Check(t, "cli.md", b.Bytes())
}

// codna help names every command and every subcommand, each in the lines
// that describe its command.
func TestHelpNamesEveryCommand(t *testing.T) {
	lines := strings.Split(usageText, "\n")
	for _, c := range commands {
		var said []string
		for i, line := range lines {
			if line != "  "+c.name && !strings.HasPrefix(line, "  "+c.name+" ") {
				continue
			}
			said = append(said, line)
			// Continuation lines are indented further.
			for _, more := range lines[i+1:] {
				if !strings.HasPrefix(more, "   ") {
					break
				}
				said = append(said, more)
			}
		}
		if said == nil {
			t.Errorf("codna help does not mention %s", c.name)
			continue
		}
		for _, sub := range c.subs {
			if !strings.Contains(strings.Join(said, "\n"), sub) {
				t.Errorf("codna help does not mention %s %s", c.name, sub)
			}
		}
	}
}
