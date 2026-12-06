package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A token is created by management and acts as management, never as a person.
func TestATokenIsManagements(t *testing.T) {
	setup(t)
	console := managementClient(t)

	status, body := console.do("POST", "/api/tokens", map[string]any{"name": "provisioner"})
	if status != http.StatusCreated {
		t.Fatalf("create: status %d: %v", status, body)
	}
	secret, _ := body["secret"].(string)
	if !strings.HasPrefix(secret, "codna_") {
		t.Fatalf("secret = %q", secret)
	}
	token, _ := body["token"].(map[string]any)
	if token["scope"] != "manage" || token["owner"] != "management" {
		t.Errorf("token = %v, want a manage token owned by management", token)
	}
	// The secret is in the creation response and nowhere else.
	for _, forbidden := range []string{"secret", "hash", "token_hash"} {
		if _, present := token[forbidden]; present {
			t.Errorf("the token view carries %q", forbidden)
		}
	}

	tool := newClient(t)
	tool.auth = secret
	status, me := tool.do("GET", "/api/auth/me", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, me)
	}
	if user, _ := me["user"].(map[string]any); user["kind"] != "management" || user["via"] != "token" {
		t.Errorf("token acts as %v, want management through a token", user)
	}

	status, list := console.do("GET", "/api/tokens", nil)
	if status != http.StatusOK {
		t.Fatalf("list: status %d", status)
	}
	if strings.Contains(toJSON(list), secret) {
		t.Error("the token list reveals a secret")
	}
	if !strings.Contains(toJSON(list), "provisioner") {
		t.Error("the token list does not name the token")
	}
}

func TestARevokedTokenIsRefused(t *testing.T) {
	setup(t)
	console := managementClient(t)
	_, body := console.do("POST", "/api/tokens", map[string]any{"name": "old laptop"})
	id, _ := body["token"].(map[string]any)["id"].(string)
	tool := newClient(t)
	tool.auth, _ = body["secret"].(string)

	if status, _ := tool.do("GET", "/api/auth/me", nil); status != http.StatusOK {
		t.Fatal("the token did not work before revocation")
	}
	if status, _ := console.do("DELETE", "/api/tokens/"+id, nil); status != http.StatusNoContent {
		t.Fatalf("revoke: status %d", status)
	}
	if status, _ := tool.do("GET", "/api/auth/me", nil); status != http.StatusUnauthorized {
		t.Errorf("a revoked token still works: status %d", status)
	}
}

func TestPeopleCannotIssueOrListTokens(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@codna.test", "Dana")

	if status, _ := dana.do("POST", "/api/tokens", map[string]any{"name": "mine"}); status != http.StatusForbidden {
		t.Errorf("a person created a token: status %d", status)
	}
	if status, _ := dana.do("GET", "/api/tokens", nil); status != http.StatusForbidden {
		t.Errorf("a person listed tokens: status %d", status)
	}
}

func TestAnUnknownTokenIsAClean401(t *testing.T) {
	setup(t)
	c := newClient(t)
	c.auth = "codna_" + strings.Repeat("ab", 20)
	status, body := c.do("GET", "/api/auth/me", nil)
	if status != http.StatusUnauthorized {
		t.Errorf("status %d, want 401 (%v)", status, body)
	}
	// Refusal reasons are logged for the operator, never sent to the caller.
	if msg := toJSON(body); strings.Contains(msg, "unknown service token") {
		t.Errorf("the response explains why the token failed: %s", msg)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
