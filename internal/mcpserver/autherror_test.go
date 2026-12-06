package mcpserver_test

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	codnaauth "github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/mcpserver"
)

// When the identity provider cannot be reached, a client is told so and no
// more: where the provider lives inside the hosting network, and why the
// connection failed, are for the log.
func TestAnUnreachableProviderIsNotDescribedToTheClient(t *testing.T) {
	// An address nothing listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	issuer := "http://" + l.Addr().String() + "/realms/inside"
	l.Close()

	authSvc := codnaauth.New(st, codnaauth.WithOIDC(codnaauth.NewOIDCVerifier(codnaauth.OIDCConfig{
		Issuer: issuer, Audience: "codna-mcp",
	})))
	srv := mcpserver.New(mcpserver.Config{
		Auth: authSvc, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		PublicURL: "http://codna.test", OIDCIssuer: issuer, OrgName: "Acme",
	})
	mux := http.NewServeMux()
	srv.Register(mux)

	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	req.Header.Set("Authorization", "Bearer some.token.here")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code < 500 {
		t.Fatalf("status %d, want a server-side failure", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "127.0.0.1") || strings.Contains(body, "realms/inside") || strings.Contains(body, "refused") {
		t.Errorf("the answer describes the provider: %q", body)
	}
}
