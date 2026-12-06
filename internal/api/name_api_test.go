package api_test

import (
	"net/http"
	"testing"
)

// A name came only from whoever added a person or their identity provider,
// and a Dex login has only the part of the address before its @: "t" was the
// owner of every page someone wrote. The person can say what they are called.
func TestAPersonNamesThemselves(t *testing.T) {
	setup(t)
	makeUser(t, "t@acme.test", "t", testPassword)
	c := newClient(t)
	c.login("t@acme.test", testPassword)

	status, body := c.do("POST", "/api/auth/name", map[string]string{"name": "  Dana   Doe "})
	if status != http.StatusOK {
		t.Fatalf("set name = %d (%v)", status, body)
	}
	if got := body["user"].(map[string]any)["name"]; got != "Dana Doe" {
		t.Errorf("name = %v", got)
	}
	_, me := c.do("GET", "/api/auth/me", nil)
	if got := me["user"].(map[string]any)["name"]; got != "Dana Doe" {
		t.Errorf("me says %v", got)
	}

	if status, _ := c.do("POST", "/api/auth/name", map[string]string{"name": "   "}); status != http.StatusBadRequest {
		t.Errorf("an empty name = %d, want 400", status)
	}
	if status, _ := newClient(t).do("POST", "/api/auth/name", map[string]string{"name": "x"}); status != http.StatusUnauthorized {
		t.Errorf("without signing in = %d, want 401", status)
	}
}
