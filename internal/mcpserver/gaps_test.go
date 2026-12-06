package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
)

// What AI tools could not find, over MCP (docs/adr/0058): a search that
// finds nothing points at report_gap; a person's tool reports a gap in a
// folder; an agent given a page in it sees the gap, with no names, and
// says which page answers it.
func TestGapsOverMCP(t *testing.T) {
	h := setup(t)
	person := h.connect(t, "sub-dana", "dana@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	plans := createWith(t, h, dana, "billing", "Plans", "Monthly and annual plans.")
	share(t, h, dana, plans.ID.String(), "agent:bot", domain.PermissionRead)
	agent := h.connectAgent(t, "svc-bot")

	if out, _ := call(t, person, "search", map[string]any{"query": "zzqx-nothing-like-this"}); !strings.Contains(out, "report_gap") {
		t.Fatalf("an empty search does not point at report_gap: %q", out)
	}

	var reported struct {
		ID     string `json:"id"`
		Folder string `json:"folder"`
		Status string `json:"status"`
	}
	structured(t, person, "report_gap", map[string]any{"folder": "wiki:billing", "topic": "Refunds for annual plans cancelled mid-year"}, &reported)
	if reported.Folder != "wiki:billing" || reported.Status != "open" {
		t.Fatalf("report_gap = %+v", reported)
	}
	if out, isErr := call(t, person, "report_gap", map[string]any{"folder": "wiki:nowhere", "topic": "x"}); !isErr || !strings.Contains(out, "No folder") {
		t.Fatalf("a gap in a folder nobody reads: %v %q", isErr, out)
	}

	var listed struct {
		Gaps []struct {
			ID     string   `json:"id"`
			Topic  string   `json:"topic"`
			People int      `json:"people"`
			Tools  []string `json:"tools"`
		} `json:"gaps"`
	}
	structured(t, agent, "list_gaps", map[string]any{}, &listed)
	if len(listed.Gaps) != 1 || listed.Gaps[0].People != 1 {
		t.Fatalf("the agent's list_gaps = %+v", listed)
	}

	// The agent finds the answer, and says so; it may not dismiss.
	refunds := createWith(t, h, dana, "billing", "Refunds", "Annual plans are refunded pro rata.")
	share(t, h, dana, refunds.ID.String(), "agent:bot", domain.PermissionRead)
	if out, isErr := call(t, agent, "close_gap", map[string]any{"gap": reported.ID, "dismiss": "not ours"}); !isErr {
		t.Fatalf("the agent dismissed a gap: %q", out)
	}
	var closed struct {
		Status string `json:"status"`
		Answer string `json:"answer"`
	}
	structured(t, agent, "close_gap", map[string]any{"gap": reported.ID, "answer": refunds.Address.String()}, &closed)
	if closed.Status != "answered" || closed.Answer != refunds.Address.String() {
		t.Fatalf("close_gap = %+v", closed)
	}
	structured(t, person, "list_gaps", map[string]any{"folder": "wiki:billing"}, &listed)
	if len(listed.Gaps) != 0 {
		t.Fatalf("an answered gap is listed as open: %+v", listed)
	}
}
