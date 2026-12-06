package main

import (
	"bufio"
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// An event the handler flushes must reach the client while the handler is
// still running. The MCP endpoint depends on it: a client that opens
// subscriptions/listen waits for an acknowledgement on a stream that stays
// open, and gives up if it never arrives.
func TestRequestLoggerLetsAStreamFlush(t *testing.T) {
	release := make(chan struct{})
	stream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: acknowledged\n\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
		<-release
	})
	srv := httptest.NewServer(requestLogger(slog.New(slog.DiscardHandler), stream))
	defer srv.Close()
	defer close(release) // first, so Close is not left waiting on the handler

	// Without a flush not even the headers leave, so the request itself
	// waits; it runs aside so the wait can be timed.
	line := make(chan string, 1)
	go func() {
		resp, err := http.Post(srv.URL+"/mcp", "application/json", nil)
		if err != nil {
			line <- err.Error()
			return
		}
		defer resp.Body.Close()
		s, _ := bufio.NewReader(resp.Body).ReadString('\n')
		line <- s
	}()
	select {
	case got := <-line:
		if got != "data: acknowledged\n" {
			t.Errorf("first line = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the event was held back until the handler finished")
	}
}

// A client looking for OAuth metadata where none is published must be told
// so, not handed the web UI: an HTML page with a 200 reads to it as a broken
// server, and Claude Code then fell back to an identity provider it had
// cached long before.
func TestADiscoveryAddressNothingPublishesIsNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/", notPublished)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<!doctype html>")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, path := range []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/mcp",
		"/.well-known/openid-configuration",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
			t.Errorf("%s: %d %s %q", path, resp.StatusCode, resp.Header.Get("Content-Type"), body)
		}
	}
}

// An incoming connection's address is its credential (docs/adr/0027). The
// API's own middleware logs its requests with the secret left out; the
// logger around everything must not log them again, in full.
func TestRequestLoggerLeavesWhatTheAPILogs(t *testing.T) {
	var out bytes.Buffer
	accepted := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	h := requestLogger(slog.New(slog.NewJSONHandler(&out, nil)), accepted)

	for _, path := range []string{"/in/the-secret-address", "/api/instance", "/auth/callback", "/d/wiki:onboarding"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, path, nil))
	}
	logged := out.String()
	if strings.Contains(logged, "the-secret-address") || strings.Contains(logged, "/api/") || strings.Contains(logged, "/auth/") {
		t.Errorf("logged what the API logs:\n%s", logged)
	}
	if strings.Count(logged, `"msg":"request"`) != 1 || !strings.Contains(logged, "/d/wiki:onboarding") {
		t.Errorf("want one line, for the page:\n%s", logged)
	}
}

// A browser that reached the instance over https is told to come back that
// way only, on every response.
func TestABrowserIsToldToComeBackOverHTTPS(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<!doctype html>") })
	h := httpsOnly(noIndex(mux))
	for _, path := range []string{"/", "/login", "/api/instance", "/mcp"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
			t.Errorf("%s: Strict-Transport-Security %q", path, got)
		}
	}
}

// No instance is indexed: crawlers are asked to stay out, and every
// response, the web UI's included, says not to index it.
func TestNoInstanceIsIndexed(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /robots.txt", robotsTxt)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<!doctype html>") })
	h := noIndex(requestLogger(slog.New(slog.DiscardHandler), mux))

	for _, path := range []string{"/", "/login", "/robots.txt", "/api/instance"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
			t.Errorf("%s: X-Robots-Tag %q", path, got)
		}
		if path == "/robots.txt" && rec.Body.String() != "User-agent: *\nDisallow: /\n" {
			t.Errorf("robots.txt: %q", rec.Body.String())
		}
	}
}
