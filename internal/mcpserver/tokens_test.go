package mcpserver_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	codnaauth "github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
)

// Service tokens are management's, for running an instance over the REST API.
// An agent holding one would be exactly the long-lived, shared,
// un-offboardable credential ADR 0012 keeps out of MCP -- and a token reaches
// no content anyway -- so even a valid one is refused here.
func TestAValidServiceTokenIsRefusedByMCP(t *testing.T) {
	h := setup(t)

	_, secret, err := h.auth.IssueToken(t.Context(), domain.Management(domain.AuthCLI, uuid.Nil),
		"provisioner", codnaauth.TokenScopeManage, 0)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	req, _ := http.NewRequest("POST", h.endpoint, strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: a service token was accepted at /mcp", resp.StatusCode)
	}
	// The refusal says where to go instead, since the token is otherwise valid
	// and "401" alone would send its holder looking for a typo. The SDK puts
	// the reason in the body; its WWW-Authenticate carries only the metadata URL.
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "identity provider") {
		t.Errorf("body = %q, want it to say MCP uses the identity provider", body)
	}
}
