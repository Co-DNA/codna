package mcpserver_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/testidp"
)

// The endpoint keeps nothing between requests: no session id is handed out,
// so there is nothing to pile up in memory and nothing tying a client to one
// replica. Each request is answered for the person its own token names.
func TestTheMCPEndpointKeepsNoSessions(t *testing.T) {
	h := setup(t)
	token := h.idp.Mint(t, testidp.TokenOpts{
		Subject: "dana", Email: "dana@codna.test", Name: "Dana", Audience: "codna-mcp",
	})

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	req, err := http.NewRequest("POST", h.endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize: status %d", resp.StatusCode)
	}
	if id := resp.Header.Get("Mcp-Session-Id"); id != "" {
		t.Errorf("the server handed out a session (%q) it would have to keep", id)
	}

	// And a client goes on working through the SDK, call after call.
	session := h.connectWithToken(t, token)
	for range 2 {
		if out, isErr := call(t, session, "whoami", nil); isErr || !strings.Contains(out, "dana@codna.test") {
			t.Fatalf("whoami = %q (error %v)", out, isErr)
		}
	}
}
