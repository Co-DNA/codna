package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/ratelimit"
)

// The tools that upload or reach a model are held to so many a minute for
// one caller, and say when to come back as a tool result; other tools, and
// other people, are not counted.
func TestCostlyToolsAreLimitedForOneCaller(t *testing.T) {
	costlyLimit = ratelimit.New(2)
	t.Cleanup(func() { costlyLimit = nil })
	h := setup(t)
	dana := h.connect(t, "dana", "dana@codna.test")
	erin := h.connect(t, "erin", "erin@codna.test")
	note := func(n string) map[string]any {
		return map[string]any{"title": "Note " + n, "content": "Kept as it came: " + n + "\n"}
	}
	for _, n := range []string{"one", "two"} {
		if out, isErr := call(t, dana, "ingest_text", note(n)); isErr {
			t.Fatalf("ingest %s: %s", n, out)
		}
	}
	out, isErr := call(t, dana, "ingest_text", note("three"))
	if !isErr || !strings.Contains(out, "Too many") || !strings.Contains(out, "seconds") {
		t.Fatalf("the third = %q (error %v)", out, isErr)
	}
	if out, isErr := call(t, dana, "whoami", nil); isErr {
		t.Errorf("a tool that costs nothing was limited: %s", out)
	}
	if out, isErr := call(t, erin, "ingest_text", note("hers")); isErr {
		t.Errorf("Erin was held back by Dana's count: %s", out)
	}
}
