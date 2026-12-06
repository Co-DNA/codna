package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/usage"
)

// Management reads how the instance is used -- who signed in, used the web
// app and wrote, by week and by person -- and nothing it reads names a
// document: not its title, not its address, not a word of it.
func TestUsageIsCountsOnly(t *testing.T) {
	setup(t)
	console := managementClient(t)
	dana := personClient(t, "dana@codna.test", "Dana")
	makeUser(t, "erin@codna.test", "Erin", testPassword)

	status, body := dana.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "zanzibar-plans", "title": "Zanzibar heist plans",
		"content": "Meet at the quokka fountain.",
	})
	if status != http.StatusCreated {
		t.Fatalf("create: %d %v", status, body)
	}

	status, body = console.do("GET", "/api/manage/usage?weeks=4", nil)
	if status != http.StatusOK {
		t.Fatalf("usage: %d %v", status, body)
	}
	raw, _ := json.Marshal(body)
	for _, secret := range []string{"Zanzibar", "zanzibar", "heist", "quokka"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the usage report carries %q: %s", secret, raw)
		}
	}

	weeks, _ := body["weeks"].([]any)
	if len(weeks) != 4 {
		t.Fatalf("%d weeks, want 4", len(weeks))
	}
	this, _ := weeks[3].(map[string]any)
	people, _ := this["people"].(map[string]any)
	if people["active"] != 1.0 || people["writing"] != 1.0 || people["on_web"] != 1.0 {
		t.Errorf("this week's people = %v, want Dana signed in and writing", people)
	}
	if this["sign_ins"] != 1.0 {
		t.Errorf("this week's sign-ins = %v, want 1", this["sign_ins"])
	}
	wiki, _ := this["pages"].(map[string]any)["wiki"].(map[string]any)
	if wiki["created"] != 1.0 {
		t.Errorf("this week's wiki = %v, want a page created", wiki)
	}
	if recent, _ := body["last_7_days"].(map[string]any); recent["people"].(map[string]any)["active"] != 1.0 {
		t.Errorf("the last seven days = %v", recent)
	}

	list, _ := body["people"].([]any)
	if len(list) != 2 {
		t.Fatalf("%d people, want Dana and Erin (and never management): %v", len(list), list)
	}
	first, _ := list[0].(map[string]any)
	if first["email"] != "dana@codna.test" || first["pages_created"] != 1.0 || first["pages_written"] != 1.0 || first["sign_ins"] != 1.0 ||
		first["web_days"] != 1.0 || first["last_active_at"] == nil {
		t.Errorf("Dana = %v", first)
	}
	if second, _ := list[1].(map[string]any); second["email"] != "erin@codna.test" || second["last_active_at"] != nil {
		t.Errorf("Erin = %v, want never active", second)
	}
	if body["counted_since"] == nil {
		t.Error("the report does not say when counting began")
	}

	if status, _ := console.do("GET", "/api/manage/usage?weeks=53", nil); status != http.StatusBadRequest {
		t.Errorf("53 weeks: status %d, want 400", status)
	}

	// A tool managing several instances finds out it can ask.
	_, about := console.do("GET", "/api/instance", nil)
	caps, _ := about["capabilities"].([]any)
	if !slices.Contains(caps, any("usage")) {
		t.Errorf("capabilities = %v, want usage", caps)
	}
}

// Someone signed in on the web is told when their agent last called a tool,
// which is how the web knows the agent they connected works.
func TestMeSaysWhenTheAgentLastCalled(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@codna.test", "Dana")

	_, body := dana.do("GET", "/api/auth/me", nil)
	user, _ := body["user"].(map[string]any)
	if v, ok := user["agent_last_call_at"]; !ok || v != nil {
		t.Fatalf("before any agent: agent_last_call_at = %v (present %v), want null", v, ok)
	}

	id, _ := user["id"].(string)
	usage.New(st, nil).CalledTool(context.Background(), uuid.MustParse(id), "whoami", usage.OK)
	_, body = dana.do("GET", "/api/auth/me", nil)
	user, _ = body["user"].(map[string]any)
	if at, _ := user["agent_last_call_at"].(string); at == "" {
		t.Errorf("after a tool call: agent_last_call_at = %v", user["agent_last_call_at"])
	}
}
