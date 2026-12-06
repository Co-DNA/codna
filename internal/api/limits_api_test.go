package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/ratelimit"
)

// post sends body from the address a proxy in front would report, and
// answers the status, the Retry-After and the error's code.
func (c *client) postFrom(addr, path string, body any) (int, string, string) {
	c.t.Helper()
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", srv.URL+path, bytes.NewReader(raw))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if addr != "" {
		req.Header.Set("X-Forwarded-For", addr)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var decoded map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&decoded)
	return resp.StatusCode, resp.Header.Get("Retry-After"), errCode(decoded)
}

// One address gets so many password sign-ins a minute, right or wrong;
// another address is not held back by it, and a caller no proxy speaks for
// is not limited by address at all.
func TestSignInsFromOneAddressAreLimited(t *testing.T) {
	setup(t, func(c *api.Config) { c.Limits.SignIn = ratelimit.New(3) })
	makeUser(t, "dana@acme.test", "Dana", testPassword)
	c := newClient(t)
	wrong := map[string]string{"email": "nobody@acme.test", "password": "not-the-password"}

	for i := range 3 {
		if status, _, _ := c.postFrom("203.0.113.9", "/api/auth/login", wrong); status != http.StatusUnauthorized {
			t.Fatalf("try %d = %d, want 401", i+1, status)
		}
	}
	status, retry, code := c.postFrom("203.0.113.9", "/api/auth/login",
		map[string]string{"email": "dana@acme.test", "password": testPassword})
	if status != http.StatusTooManyRequests || code != "rate_limited" || retry == "" || retry == "0" {
		t.Fatalf("the fourth, with the right password = %d %q, Retry-After %q", status, code, retry)
	}
	// What the caller writes into the header themselves does not move them.
	if status, _, _ := c.postFrom("198.51.100.77, 203.0.113.9", "/api/auth/login", wrong); status != http.StatusTooManyRequests {
		t.Errorf("a made-up address in front got through: %d", status)
	}
	if status, _, _ := c.postFrom("203.0.113.10", "/api/auth/login",
		map[string]string{"email": "dana@acme.test", "password": testPassword}); status != http.StatusOK {
		t.Errorf("another address = %d, want 200", status)
	}
	for i := range 6 {
		if status, _, _ := c.postFrom("", "/api/auth/login", wrong); status != http.StatusUnauthorized {
			t.Fatalf("with no address reported, try %d = %d", i+1, status)
		}
	}
}

// A person's uploads and model-backed calls are counted together, a minute
// at a time; nobody else's count, and nothing that is neither, is touched.
func TestAPersonsCostlyCallsAreLimited(t *testing.T) {
	setup(t, func(c *api.Config) { c.Limits.Costly = ratelimit.New(2) })
	dana := personClient(t, "dana@acme.test", "Dana")
	erin := personClient(t, "erin@acme.test", "Erin")
	text := func(n string) map[string]any {
		return map[string]any{"title": "Note " + n, "content": "Kept as it came: " + n}
	}
	for _, n := range []string{"one", "two"} {
		if status, _, code := dana.postFrom("", "/api/ingest/text", text(n)); status >= 400 {
			t.Fatalf("ingest %s = %d %s", n, status, code)
		}
	}
	status, retry, code := dana.postFrom("", "/api/ingest/text", text("three"))
	if status != http.StatusTooManyRequests || code != "rate_limited" || retry == "" {
		t.Fatalf("the third = %d %q, Retry-After %q", status, code, retry)
	}
	// Another costly route is the same count.
	if status, _, _ := dana.postFrom("", "/api/chat/messages", map[string]any{"text": "hello"}); status != http.StatusTooManyRequests {
		t.Errorf("a chat message after the limit = %d", status)
	}
	if status, _, code := erin.postFrom("", "/api/ingest/text", text("hers")); status >= 400 {
		t.Errorf("Erin was held back by Dana's count: %d %s", status, code)
	}
	if status, body := dana.do("POST", "/api/documents", map[string]any{"space": "wiki", "title": "A page", "content": "# A page\n"}); status != http.StatusCreated {
		t.Errorf("writing a page was limited: %d %v", status, body)
	}
	// Signed out, the answer is the sign-in's, not the limit's.
	if status, _, _ := newClient(t).postFrom("", "/api/ingest/text", text("x")); status != http.StatusUnauthorized {
		t.Errorf("signed out = %d, want 401", status)
	}
}

// Every route counted as costly is a route, and one for people.
func TestCostlyRoutesAreRoutes(t *testing.T) {
	classes := api.New(api.Config{}).RouteClasses()
	routes := api.CostlyRoutes()
	if len(routes) < 10 {
		t.Fatalf("%d costly routes; the list looks truncated", len(routes))
	}
	for _, p := range routes {
		if classes[p] != "content" {
			t.Errorf("%s is counted as costly but its class is %q", p, classes[p])
		}
	}
	if !slices.Contains(routes, "POST /api/chat/messages") {
		t.Error("a chat message is not counted")
	}
}

// The doors with no sign-in of their own hold one address to so many a
// minute: here a media link's.
func TestTheOpenDoorsAreLimitedByAddress(t *testing.T) {
	var cfg api.Config
	setup(t, func(c *api.Config) {
		c.Limits.Open = ratelimit.New(2)
		cfg = *c
	})
	media := api.New(cfg).MediaRoutes()
	get := func(addr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", connection.MediaPath+strings.Repeat("a", 40), nil)
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set("X-Forwarded-For", addr)
		rec := httptest.NewRecorder()
		media.ServeHTTP(rec, req)
		return rec
	}
	for i := range 2 {
		if rec := get("203.0.113.9"); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("request %d was limited", i+1)
		}
	}
	rec := get("203.0.113.9")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("the third = %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := get("203.0.113.10"); rec.Code == http.StatusTooManyRequests {
		t.Error("another address was limited")
	}
}
