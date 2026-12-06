package api_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/connection"
)

// An incoming connection's address (adr/0027) takes a POST from another app,
// with no session and from any origin. Its owner reads what came, and gives
// it a new address; the old one is then answered like one that never was.
func TestAnotherAppSendsToAnIncomingConnection(t *testing.T) {
	var cfg api.Config
	var logged bytes.Buffer
	setup(t, func(c *api.Config) {
		c.Connections = connection.New(st, testBox, connection.WithPublicURL("http://codna.test"))
		cfg = *c
		cfg.Logger = slog.New(slog.NewTextHandler(&logged, nil))
	})
	in := httptest.NewServer(api.New(cfg).IncomingRoutes())
	t.Cleanup(in.Close)

	m := managementClient(t)
	if status, body := m.do("PUT", "/api/manage/automations/capabilities", map[string]any{"connections": true}); status != http.StatusOK {
		t.Fatalf("switch connections on = %d %v", status, body)
	}
	if status, body := m.do("PATCH", "/api/manage/connection-policy", map[string]any{"members": true}); status != http.StatusOK {
		t.Fatalf("let members make connections = %d %v", status, body)
	}
	dana := personClient(t, "dana@acme.test", "Dana")
	status, body := dana.do("POST", "/api/connections", map[string]any{"name": "signup-form", "kind": "incoming"})
	if status != http.StatusCreated {
		t.Fatalf("make it = %d %v", status, body)
	}
	conn := body["connection"].(map[string]any)
	address, _ := conn["address"].(string)
	id, _ := conn["id"].(string)
	if !strings.HasPrefix(address, "http://codna.test/in/") {
		t.Fatalf("address = %q", address)
	}
	path := strings.TrimPrefix(address, "http://codna.test")

	send := func(method, path, contentType, body string, header ...string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(method, in.URL+path, strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		got, _ := io.ReadAll(res.Body)
		return res, string(got)
	}

	if res, got := send("POST", path, "application/json", `{"company":"Acme"}`, "Origin", "https://forms.example.com", "X-Real-Ip", "203.0.113.9"); res.StatusCode != http.StatusAccepted || !strings.Contains(got, `"id"`) {
		t.Fatalf("a POST = %d %s, want 202 with its id", res.StatusCode, got)
	}
	// The address is the credential, so the log keeps none of it.
	if secret := strings.TrimPrefix(path, "/in/"); strings.Contains(logged.String(), secret) || !strings.Contains(logged.String(), "/in/…") {
		t.Fatalf("the log has the address's secret, or no request: %s", logged.String())
	}
	if res, _ := send("GET", path, "", ""); res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != "POST" {
		t.Fatalf("a GET = %d, Allow %q", res.StatusCode, res.Header.Get("Allow"))
	}
	if res, _ := send("POST", path, "application/json", strings.Repeat("x", connection.MaxRequestBytes+1)); res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large = %d, want 413", res.StatusCode)
	}

	status, body = dana.do("GET", "/api/connections/"+id+"/requests", nil)
	requests, _ := body["requests"].([]any)
	if status != http.StatusOK || len(requests) != 2 {
		t.Fatalf("requests = %d %v, want the one taken and the one refused", status, body)
	}
	last := requests[1].(map[string]any)
	if last["remote"] != "203.0.113.9" || last["body"].(map[string]any)["company"] != "Acme" {
		t.Fatalf("the one taken = %v", last)
	}
	erin := personClient(t, "erin@acme.test", "Erin")
	if status, _ := erin.do("GET", "/api/connections/"+id+"/requests", nil); status != http.StatusNotFound {
		t.Fatalf("someone else read them: %d", status)
	}

	// Where a request came from is read as the limits read it: what a caller
	// writes about itself does not change it. A caller straight on the
	// internet is its own address; behind a proxy, the address the proxy
	// added, not one the caller put before it.
	routes := api.New(cfg).IncomingRoutes()
	direct := func(remote, company string, header ...string) {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"company":"`+company+`"}`))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("POST from %s = %d %s", remote, rec.Code, rec.Body)
		}
	}
	direct("198.51.100.7:4000", "Straight", "X-Real-Ip", "203.0.113.66")
	direct("127.0.0.1:4000", "Proxied", "X-Forwarded-For", "203.0.113.66, 198.51.100.8")
	status, body = dana.do("GET", "/api/connections/"+id+"/requests", nil)
	requests, _ = body["requests"].([]any)
	from := map[string]any{}
	for _, r := range requests {
		r := r.(map[string]any)
		if b, ok := r["body"].(map[string]any); ok {
			from[b["company"].(string)] = r["remote"]
		}
	}
	if status != http.StatusOK || from["Straight"] != "198.51.100.7" || from["Proxied"] != "198.51.100.8" {
		t.Fatalf("where they came from = %d %v", status, from)
	}

	status, body = dana.do("POST", "/api/connections/"+id+"/address", nil)
	if status != http.StatusOK || body["connection"].(map[string]any)["address"] == address {
		t.Fatalf("new address = %d %v", status, body)
	}
	if res, _ := send("POST", path, "application/json", `{}`); res.StatusCode != http.StatusNotFound {
		t.Fatalf("the old address = %d, want 404", res.StatusCode)
	}
}
