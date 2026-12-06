package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
)

// A wiki page's check over MCP (docs/adr/0056): a person's AI tool checks a
// page its person can edit; an agent given the page marks it outdated, and
// may not check it; every read says where the page stands.
func TestChecksOverMCP(t *testing.T) {
	h := setup(t)
	person := h.connect(t, "sub-dana", "dana@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	page := createWith(t, h, dana, "ops", "Deploy runbook", "Run deploy.sh on app01.")
	share(t, h, dana, page.ID.String(), "agent:bot", domain.PermissionRead)
	agent := h.connectAgent(t, "svc-bot")

	var marked struct {
		State string `json:"state"`
		Line  string `json:"line"`
	}
	structured(t, person, "check_document", map[string]any{
		"document": page.Address.String(), "state": "checked", "until": "90d",
	}, &marked)
	if marked.State != "checked" || !strings.Contains(marked.Line, "check: checked by") {
		t.Fatalf("check_document = %+v", marked)
	}

	out, isErr := call(t, person, "get_document", map[string]any{"document": page.Address.String()})
	if isErr || !strings.Contains(out, "check: checked by") || !strings.Contains(out, "until ") {
		t.Fatalf("get_document has no check line: %q", out)
	}

	// The agent may not check it, but may mark it outdated.
	if out, isErr := call(t, agent, "check_document", map[string]any{
		"document": page.Address.String(), "state": "checked",
	}); !isErr || !strings.Contains(out, "person looked") {
		t.Fatalf("the agent checked the page: %v %q", isErr, out)
	}
	structured(t, agent, "check_document", map[string]any{
		"document": page.Address.String(), "state": "outdated", "reason": "The host is codna03 now.",
	}, &marked)
	if marked.State != "outdated" {
		t.Fatalf("outdated = %+v", marked)
	}

	out, _ = call(t, person, "get_document", map[string]any{"document": page.Address.String()})
	if !strings.Contains(out, "check: outdated by") || !strings.Contains(out, "The host is codna03 now.") {
		t.Fatalf("get_document does not say it is outdated: %q", out)
	}

	var listed struct {
		Documents []struct {
			Address string `json:"address"`
			Check   string `json:"check"`
		} `json:"documents"`
	}
	structured(t, person, "list_documents", map[string]any{"space": "wiki", "check": "outdated"}, &listed)
	if len(listed.Documents) != 1 || listed.Documents[0].Check != "outdated" {
		t.Fatalf("list_documents with check = %+v", listed)
	}
	structured(t, person, "list_documents", map[string]any{"space": "wiki", "check": "checked"}, &listed)
	if len(listed.Documents) != 0 {
		t.Fatalf("an outdated page listed as checked: %+v", listed)
	}

	// The agent takes its own mark off: back to Dana's check.
	structured(t, agent, "check_document", map[string]any{"document": page.Address.String(), "state": "unchecked"}, &marked)
	if marked.State != "checked" {
		t.Fatalf("after the agent took its mark off: %+v", marked)
	}

	// A search for unchecked pages is pointed at list_documents.
	if out, isErr := call(t, person, "search", map[string]any{"query": "deploy", "check": "unchecked"}); !isErr || !strings.Contains(out, "list_documents") {
		t.Fatalf("search with check unchecked: %v %q", isErr, out)
	}
}
