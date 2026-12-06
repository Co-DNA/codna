package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Connections (adr/0023) are made by management, over the API the console
// uses, and nobody reads their URL back. A person asks what a script of
// theirs could post to.
func TestManagementMakesConnectionsAndAPersonSeesWhatIsOn(t *testing.T) {
	setup(t)
	m := managementClient(t)
	dana := personClient(t, "dana@acme.test", "Dana")

	// A console offers connections only where the instance says it has them.
	_, inst := m.do("GET", "/api/instance", nil)
	if caps, _ := inst["capabilities"].([]any); !slices.Contains(caps, any("connections")) {
		t.Errorf("capabilities = %v, want connections among them", inst["capabilities"])
	}

	secretURL := "https://hooks.slack.com/services/T/B/secret-part"
	status, body := m.do("POST", "/api/manage/connections", map[string]any{
		"name": "slack-ops", "kind": "slack", "url": secretURL,
		"header_name": "X-Token", "header_value": "header-secret",
		"description": "The #ops channel", "example": `"Deploy finished"`,
	})
	if status != http.StatusCreated {
		t.Fatalf("create = %d %v", status, body)
	}
	conn := body["connection"].(map[string]any)
	if conn["host"] != "hooks.slack.com" || conn["header_name"] != "X-Token" || conn["call"] == "" {
		t.Errorf("connection = %v", conn)
	}
	for _, path := range []string{"/api/manage/connections", "/api/manage/connections/slack-ops"} {
		_, got := m.do("GET", path, nil)
		if text := strings.Join(flatten(got), " "); strings.Contains(text, "secret-part") || strings.Contains(text, "header-secret") {
			t.Errorf("%s gave a secret back: %v", path, got)
		}
	}

	if status, _ := dana.do("POST", "/api/manage/connections", map[string]any{"name": "mine", "url": "https://example.com"}); status != http.StatusForbidden {
		t.Errorf("a person made a connection: %d", status)
	}
	if status, _ := dana.do("PUT", "/api/manage/automations/capabilities", map[string]any{"connections": true}); status != http.StatusForbidden {
		t.Errorf("a person switched connections on: %d", status)
	}

	_, reach := dana.do("GET", "/api/automations/connections", nil)
	if list := reach["connections"].([]any); len(list) != 0 {
		t.Errorf("switched off, a person sees %v", list)
	}
	if status, body := m.do("PUT", "/api/manage/automations/capabilities", map[string]any{"connections": true}); status != http.StatusOK ||
		body["capabilities"].(map[string]any)["connections"] != true {
		t.Fatalf("switching on = %d %v", status, body)
	}
	// This server has no mail settings, so email stays off, and says why.
	if status, body := m.do("PUT", "/api/manage/automations/capabilities", map[string]any{"email": true}); status != http.StatusBadRequest {
		t.Errorf("email was switched on without mail settings: %d %v", status, body)
	}
	if _, body := m.do("GET", "/api/manage/automations/capabilities", nil); body["capabilities"].(map[string]any)["email_ready"] != false {
		t.Errorf("capabilities = %v, want email_ready false", body)
	}
	_, reach = dana.do("GET", "/api/automations/connections", nil)
	list := reach["connections"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["call"] != `actions.post('slack-ops', "Deploy finished")` {
		t.Errorf("switched on, a person sees %v", list)
	}

	// A test post is management's: it goes nowhere here, since a person is
	// refused and a missing connection is not found.
	if status, _ := dana.do("POST", "/api/manage/connections/slack-ops/test", nil); status != http.StatusForbidden {
		t.Errorf("a person sent a test post: %d", status)
	}
	if status, _ := m.do("POST", "/api/manage/connections/nowhere/test", nil); status != http.StatusNotFound {
		t.Errorf("a test post to no connection: %d", status)
	}
	if caps, _ := inst["capabilities"].([]any); !slices.Contains(caps, any("connection_test")) {
		t.Errorf("capabilities = %v, want connection_test among them", caps)
	}

	// How its posts went is management's too: counts in a list and in one
	// read, and nothing of it where a person writing a script looks.
	if caps, _ := inst["capabilities"].([]any); !slices.Contains(caps, any("connection_health")) {
		t.Errorf("capabilities = %v, want connection_health among them", caps)
	}
	_, managed := m.do("GET", "/api/manage/connections", nil)
	health, _ := managed["connections"].([]any)[0].(map[string]any)["deliveries"].(map[string]any)
	if health == nil || health["delivered"] != float64(0) || health["failed"] != float64(0) || health["failing"] != false || health["since"] == nil {
		t.Errorf("a connection nothing has posted to has deliveries %v", health)
	}
	if _, one := m.do("GET", "/api/manage/connections/slack-ops", nil); one["connection"].(map[string]any)["deliveries"] == nil {
		t.Errorf("one connection read without its deliveries: %v", one)
	}
	if list[0].(map[string]any)["deliveries"] != nil {
		t.Errorf("a person sees how a connection's posts went: %v", list[0])
	}

	// What uses it, before it goes: management's, in counts and owners.
	if caps, _ := inst["capabilities"].([]any); !slices.Contains(caps, any("connection_uses")) {
		t.Errorf("capabilities = %v, want connection_uses among them", caps)
	}
	if status, _ := dana.do("GET", "/api/manage/connections/slack-ops/uses", nil); status != http.StatusForbidden {
		t.Errorf("a person read what uses a connection: %d", status)
	}
	if status, uses := m.do("GET", "/api/manage/connections/slack-ops/uses", nil); status != http.StatusOK ||
		uses["automations"] != float64(0) || uses["owners"] == nil || uses["since"] == nil {
		t.Errorf("uses = %d %v, want none yet", status, uses)
	}

	if status, body := m.do("PATCH", "/api/manage/connections/slack-ops", map[string]any{"enabled": false, "no_header": true}); status != http.StatusOK {
		t.Fatalf("change = %d %v", status, body)
	}
	if status, _ := m.do("DELETE", "/api/manage/connections/slack-ops", nil); status != http.StatusNoContent {
		t.Errorf("delete = %d", status)
	}
}

// flatten is every string in a decoded JSON value.
func flatten(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case map[string]any:
		var out []string
		for _, e := range x {
			out = append(out, flatten(e)...)
		}
		return out
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, flatten(e)...)
		}
		return out
	}
	return nil
}
