package api_test

import (
	"net/http"
	"testing"
)

// Guessing at one account's password stops after ten failures: the account
// then refuses even the right password for a while, without checking it, and
// says when to come back. Other accounts are unaffected.
func TestRepeatedFailedSignInsAreRefused(t *testing.T) {
	setup(t)
	makeUser(t, "dana@acme.test", "Dana", testPassword)
	makeUser(t, "sam@acme.test", "Sam", testPassword)
	c := newClient(t)

	for i := range 10 {
		if status, _ := c.do("POST", "/api/auth/login", map[string]string{
			"email": "dana@acme.test", "password": "not-the-password-at-all",
		}); status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d, want 401", i+1, status)
		}
	}

	status, body := c.do("POST", "/api/auth/login", map[string]string{
		"email": "dana@acme.test", "password": testPassword,
	})
	if status != http.StatusTooManyRequests {
		t.Fatalf("the eleventh attempt: status %d (%v), want 429", status, body)
	}
	if e, _ := body["error"].(map[string]any); e["code"] != "too_many_attempts" {
		t.Errorf("body = %v", body)
	}

	other := newClient(t)
	other.login("sam@acme.test", testPassword)
}
