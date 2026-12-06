package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
)

// A suggested change over MCP (docs/adr/0024): an agent that may not edit a
// page it was given suggests a change to it; the page's owner finds it in
// pending_decisions and accepts it in one call; the agent reads how it went.
func TestAnAgentSuggestsAndAPersonAcceptsOverMCP(t *testing.T) {
	h := setup(t)
	person := h.connect(t, "sub-dana", "dana@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	page := createWith(t, h, dana, "support", "Refund policy", "Refunds within 30 days.")
	share(t, h, dana, page.ID.String(), "agent:bot", domain.PermissionRead)
	agent := h.connectAgent(t, "svc-bot")

	edit := []map[string]any{{"op": "replace", "old": "30 days", "new": "30 days of delivery"}}
	if out, isErr := call(t, agent, "edit_document", map[string]any{"document": page.Address.String(), "edits": edit}); !isErr {
		t.Fatalf("the agent edited a page it was given: %s", out)
	}
	if out, isErr := call(t, agent, "suggest_edit", map[string]any{"document": page.Address.String(), "edits": edit}); !isErr ||
		!strings.Contains(out, "reason") {
		t.Errorf("a suggestion with no reason: %v %q", isErr, out)
	}
	var made struct {
		SuggestionID string `json:"suggestion_id"`
	}
	structured(t, agent, "suggest_edit", map[string]any{
		"document": page.Address.String(), "edits": edit,
		"reason": "Customers ask when the 30 days start.",
	}, &made)
	if made.SuggestionID == "" {
		t.Fatal("no suggestion id")
	}

	var waiting struct {
		EditSuggestions []struct {
			SuggestionID string `json:"suggestion_id"`
			SuggestedBy  string `json:"suggested_by"`
			Diff         string `json:"diff"`
		} `json:"edit_suggestions"`
	}
	structured(t, person, "pending_decisions", nil, &waiting)
	if len(waiting.EditSuggestions) != 1 || waiting.EditSuggestions[0].SuggestedBy != "agent:bot" ||
		!strings.Contains(waiting.EditSuggestions[0].Diff, "+Refunds within 30 days of delivery.") {
		t.Fatalf("pending_decisions = %+v", waiting)
	}

	out, isErr := call(t, agent, "decide_edit_suggestion", map[string]any{"suggestion_id": made.SuggestionID, "decision": "accept"})
	if !isErr {
		t.Errorf("the agent accepted its own suggestion to a page it may not edit: %s", out)
	}
	out, isErr = call(t, person, "decide_edit_suggestion", map[string]any{"suggestion_id": made.SuggestionID, "decision": "accept"})
	if isErr || !strings.Contains(out, "Accepted") {
		t.Fatalf("accept: %v %q", isErr, out)
	}
	got, _ := call(t, person, "get_document", map[string]any{"document": page.Address.String()})
	if !strings.Contains(got, "30 days of delivery") {
		t.Errorf("the page after accepting:\n%s", got)
	}
	mine, _ := call(t, agent, "list_suggestions", nil)
	if !strings.Contains(mine, "[accepted] as v2") {
		t.Errorf("the agent's list_suggestions = %q", mine)
	}
}
