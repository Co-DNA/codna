package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
)

// Comments over MCP (docs/adr/0048): an agent given a page reviews it with a
// comment instead of changing it; the page's owner sees the comment counted
// when their AI tool reads the page, reads it, answers it, and resolves it.
func TestAnAgentCommentsAndAPersonAnswersAndResolvesOverMCP(t *testing.T) {
	h := setup(t)
	person := h.connect(t, "sub-dana", "dana@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	page := createWith(t, h, dana, "support", "Refund policy", "Refunds within 30 days.\n\nAsk the 30 days question.")
	share(t, h, dana, page.ID.String(), "agent:bot", domain.PermissionRead)
	agent := h.connectAgent(t, "svc-bot")

	if out, isErr := call(t, agent, "comment", map[string]any{
		"document": page.Address.String(), "quote": "30 days", "text": "From when?",
	}); !isErr || !strings.Contains(out, "2 times") {
		t.Errorf("an ambiguous quote: %v %q", isErr, out)
	}
	var made struct {
		ThreadID string `json:"thread_id"`
		Status   string `json:"status"`
	}
	structured(t, agent, "comment", map[string]any{
		"document": page.Address.String(), "quote": "Refunds within 30 days.", "text": "From delivery, or from the order?",
	}, &made)
	if made.ThreadID == "" || made.Status != "open" {
		t.Fatalf("comment = %+v", made)
	}

	out, isErr := call(t, person, "get_document", map[string]any{"document": page.Address.String()})
	if isErr || !strings.Contains(out, "comments: 1 open") {
		t.Fatalf("get_document does not count the comment: %q", out)
	}
	out, _ = call(t, person, "get_document", map[string]any{"document": page.Address.String(), "comments": true})
	if !strings.Contains(out, "> Refunds within 30 days.") || !strings.Contains(out, "agent:bot") || !strings.Contains(out, "line 1") {
		t.Fatalf("get_document with comments: %q", out)
	}

	structured(t, person, "comment", map[string]any{
		"thread": made.ThreadID, "text": "From delivery: I changed the page.", "resolve": true,
	}, &made)
	if made.Status != "resolved" {
		t.Fatalf("after reply and resolve: %+v", made)
	}
	var listed struct {
		Threads []struct {
			Comments []struct {
				By string `json:"by"`
			} `json:"comments"`
		} `json:"threads"`
	}
	structured(t, agent, "list_comments", map[string]any{"document": page.Address.String(), "resolved": true}, &listed)
	if len(listed.Threads) != 1 || len(listed.Threads[0].Comments) != 2 {
		t.Fatalf("list_comments = %+v", listed)
	}
	// A resolved thread is not counted.
	if out, _ := call(t, person, "get_document", map[string]any{"document": page.Address.String()}); strings.Contains(out, "comments:") {
		t.Errorf("a resolved thread is still counted: %q", out)
	}
	// Whoever opened a thread may reopen it, an agent too.
	if out, isErr := call(t, agent, "comment", map[string]any{"thread": made.ThreadID, "reopen": true}); isErr {
		t.Errorf("the agent could not reopen the thread it opened: %q", out)
	}
}
