package api_test

import (
	"net/http"
	"testing"
)

// "Which CoDNA is this?" is the first question a tool managing several of
// them asks. The id, not the URL, is the stable answer: URLs move.
func TestAnInstanceDescribesItself(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)

	status, body := dana.do("GET", "/api/instance", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, body)
	}
	for key, want := range map[string]string{
		"instance_id": "test-instance-id",
		"org_name":    "Acme",
		"public_url":  "http://codna.test",
	} {
		if body[key] != want {
			t.Errorf("%s = %v, want %q", key, body[key], want)
		}
	}
	if v, _ := body["version"].(string); v == "" {
		t.Error("no version reported")
	}
	// What this core can do, so a console shows only what it will answer.
	if caps, _ := body["capabilities"].([]any); len(caps) == 0 || caps[0] != "management" {
		t.Errorf("capabilities = %v, want management first", body["capabilities"])
	}
	// This server has no MCP endpoint, so there is nothing to connect to.
	if body["mcp"] != nil {
		t.Errorf("mcp = %v on an instance without an MCP endpoint", body["mcp"])
	}
}

func TestTheInstanceEndpointNeedsACaller(t *testing.T) {
	setup(t)
	if status, _ := newClient(t).do("GET", "/api/instance", nil); status != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", status)
	}
}
