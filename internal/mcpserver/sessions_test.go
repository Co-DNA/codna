package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/chat"
)

// An AI tool connected over MCP has CoDNA's session tools (docs/adr/0070):
// it starts sessions, lists them, waits for them and reads their reports.
// What they do is internal/chat's TestAnAIToolStartsSessionsAndWaitsForTheirReports.
func TestAnAIToolHasCoDNAsSessionTools(t *testing.T) {
	h := setup(t)
	s := h.connect(t, "sub-dana", "dana@acme.test")
	// Without the chat, the tools say so.
	if out, isErr := call(t, s, "list_sessions", map[string]any{}); !isErr || !strings.Contains(out, "no chat") {
		t.Fatalf("without a chat: %q", out)
	}
	h.mcp.SetAsking(chat.New(st, h.models, h.mcp, chat.WithDocuments(h.docs)))
	if out, isErr := call(t, s, "list_sessions", map[string]any{}); isErr || !strings.Contains(out, "no session") {
		t.Fatalf("list: %q", out)
	}
	if out, isErr := call(t, s, "wait_sessions", map[string]any{"seconds": 1}); !isErr || !strings.Contains(out, "no session") {
		t.Fatalf("wait for none: %q", out)
	}
	if out, isErr := call(t, s, "read_report", map[string]any{"name": "nope"}); !isErr {
		t.Fatalf("an unknown report: %q", out)
	}
	if out, isErr := call(t, s, "start_session", map[string]any{"brief": "  "}); !isErr {
		t.Fatalf("an empty brief started: %q", out)
	}
}
