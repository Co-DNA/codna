package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/mcpserver"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/testidp"
	"github.com/Co-DNA/codna/internal/usage"
)

// A one-pixel PNG, for a page with a file.
const onePixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// "As AI reads it" is what get_document gives, byte for byte: the same
// header, a blank line, the same markdown, for whoever reads it -- the
// page's owner, someone it was shared with, and an agent viewed as by one of
// the people who answer for it. Looking is not the agent reading, so no read
// is counted; the agent's own get_document is.
func TestAsAgentIsWhatGetDocumentGives(t *testing.T) {
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	docs := document.New(st)
	files := attachment.New(st, blobs, docs)
	setup(t, func(c *api.Config) { c.Files = files })

	// The MCP server, as cmd/codna serves it beside the API, on the same store.
	tools := mcpserver.New(mcpserver.Config{
		Auth: authSvc, Documents: docs, Files: files,
		People: people.New(st, people.WithAgentIssuer(idp.Issuer())),
		Usage:  usage.New(st, nil), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		PublicURL: "http://codna.test", OIDCIssuer: idp.Issuer(), OrgName: "Acme",
	})
	mux := http.NewServeMux()
	tools.Register(mux)
	mcpHTTP := httptest.NewServer(mux)
	t.Cleanup(mcpHTTP.Close)

	token := func(subject, email, name string) string {
		return idp.Mint(t, testidp.TokenOpts{Subject: subject, Email: email, Name: name, Audience: "codna-mcp"})
	}
	getDocument := func(t *testing.T, token, ref string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:   mcpHTTP.URL + "/mcp",
			HTTPClient: &http.Client{Transport: &bearer{token: token}},
		}, nil)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		defer session.Close()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_document", Arguments: map[string]any{"document": ref}})
		if err != nil || res.IsError || len(res.Content) != 1 {
			t.Fatalf("get_document: %v %+v", err, res)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	asAgent := func(t *testing.T, c *client, id string) string {
		t.Helper()
		status, body := c.do("GET", "/api/documents/"+id+"/as-agent", nil)
		if status != http.StatusOK {
			t.Fatalf("as-agent = %d %v", status, body)
		}
		return body["text"].(string)
	}

	danaToken := token("sub-dana", "dana@acme.test", "Dana")
	dana := signedIn(t, danaToken)
	status, body := dana.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "title": "Refunds", "content": "# Refunds\n\nWithin 90 days.\n", "tags": []string{"support", "billing"},
	})
	if status != http.StatusCreated {
		t.Fatalf("create = %d %v", status, body)
	}
	id := docID(body)
	address := body["document"].(map[string]any)["address"].(string)
	danaActor, err := authSvc.ResolveBearer(context.Background(), danaToken)
	if err != nil {
		t.Fatal(err)
	}
	png, _ := base64.StdEncoding.DecodeString(onePixel)
	if _, err := files.Upload(context.Background(), danaActor, id, "chart.png", bytes.NewReader(png)); err != nil {
		t.Fatalf("upload: %v", err)
	}

	t.Run("for its owner", func(t *testing.T) {
		want := getDocument(t, danaToken, address)
		if got := asAgent(t, dana, id); got != want {
			t.Errorf("as-agent differs from get_document:\n got: %q\nwant: %q", got, want)
		}
		for _, line := range []string{"address: " + address + "\n", "owner: Dana <dana@acme.test>\n", "can_edit: true\n", "tags: support, billing\n", "files: "} {
			if !strings.Contains(want, line) {
				t.Errorf("the header has no %q:\n%s", line, want)
			}
		}
		if !strings.HasSuffix(want, "\n\n# Refunds\n\nWithin 90 days.\n") {
			t.Errorf("the text is not the header, a blank line and the markdown as stored:\n%q", want)
		}
	})

	erinToken := token("sub-erin", "erin@acme.test", "Erin")
	erin := signedIn(t, erinToken)
	// Erin signs in once before she can be shared with.
	if status, _ := erin.do("GET", "/api/auth/me", nil); status != http.StatusOK {
		t.Fatalf("erin: %d", status)
	}
	if status, body := dana.do("POST", "/api/share", map[string]any{
		"documents": []string{id}, "recipient": "erin@acme.test", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share = %d %v", status, body)
	}

	t.Run("for someone it was shared with", func(t *testing.T) {
		want := getDocument(t, erinToken, address)
		if got := asAgent(t, erin, id); got != want {
			t.Errorf("as-agent differs from get_document:\n got: %q\nwant: %q", got, want)
		}
		if !strings.Contains(want, "can_edit: false\n") {
			t.Errorf("a reader is told they can edit:\n%s", want)
		}
	})

	t.Run("as an agent, with no read counted", func(t *testing.T) {
		agentActor(t, managementClient(t), "bot", "svc-bot", "dana@acme.test")
		if status, body := dana.do("POST", "/api/share", map[string]any{
			"documents": []string{id}, "recipient": "agent:bot", "permission": "read",
		}); status != http.StatusOK {
			t.Fatalf("share with the agent = %d %v", status, body)
		}
		reads := func() []any {
			t.Helper()
			_, page := dana.do("GET", "/api/agents/bot", nil)
			list, _ := page["reads"].([]any)
			return list
		}

		dana.headers = map[string]string{api.ViewAsHeader: "bot"}
		got := asAgent(t, dana, id)
		dana.headers = nil
		if n := len(reads()); n != 0 {
			t.Errorf("viewing as the agent counted %d reads; looking is not the agent reading", n)
		}

		want := getDocument(t, idp.Mint(t, testidp.TokenOpts{Subject: "svc-bot", Audience: "codna-mcp"}), address)
		if got != want {
			t.Errorf("as-agent, viewed as the agent, differs from its get_document:\n got: %q\nwant: %q", got, want)
		}
		if n := len(reads()); n != 1 {
			t.Errorf("the agent's own get_document counted %d reads, want 1", n)
		}
	})
}

// bearer attaches a token to every request.
type bearer struct{ token string }

func (b *bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(clone)
}
