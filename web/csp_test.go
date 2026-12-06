package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// The hash a browser expects for an inline script is of its text exactly as
// written. This one is the CSP specification's own example.
func TestInlineScriptHashes(t *testing.T) {
	page := "<!doctype html><html><head>" +
		"<script>alert('Hello, world.');</script>" +
		`<script src="/_app/start.js"></script>` +
		"<style>p { color: red }</style>" +
		"</head><body><div>" +
		// Line breaks are hashed as the parser leaves them: \r\n becomes \n.
		"<script>\r\n  boot();\r\n</script>" +
		"</div></body></html>"

	got := inlineScriptHashes([]byte(page))
	want := []string{
		"qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng=",
		inlineScriptHashes([]byte("<script>\n  boot();\n</script>"))[0],
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("hashes = %q, want %q", got, want)
	}
}

func TestPolicy(t *testing.T) {
	csp := policy([]byte("<script>alert('Hello, world.');</script>"))
	directives := map[string]string{}
	for _, d := range strings.Split(csp, "; ") {
		name, value, _ := strings.Cut(d, " ")
		directives[name] = value
	}

	// Scripts only from here, and the inline ones by hash: never
	// 'unsafe-inline' or 'unsafe-eval', which would let markdown run.
	if got, want := directives["script-src"], "'self' 'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng='"; got != want {
		t.Errorf("script-src = %q, want %q", got, want)
	}
	for name, want := range map[string]string{
		"default-src":     "'self'",
		"style-src":       "'self' 'unsafe-inline'",
		"img-src":         "'self' data: https:",
		"media-src":       "'self'",
		"object-src":      "'none'",
		"base-uri":        "'none'",
		"form-action":     "'self'",
		"frame-ancestors": "'none'",
	} {
		if got := directives[name]; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if len(directives) != 9 {
		t.Errorf("policy has %d directives, want 9: %s", len(directives), csp)
	}
	// Computed afresh each time: the shared list is not appended to.
	if again := policy([]byte("<script>alert('Hello, world.');</script>")); again != csp {
		t.Errorf("second policy = %q, want %q", again, csp)
	}
}

// Every response the UI handler gives carries the policy: the app itself,
// the fallback that serves it for any route, its assets, and a 404.
func TestHandlerSendsPolicy(t *testing.T) {
	index := []byte("<!doctype html><script>alert('Hello, world.');</script>")
	assets := fstest.MapFS{
		"index.html":                  {Data: index},
		"favicon.svg":                 {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
		"_app/immutable/entry/a.js":   {Data: []byte("export {}")},
		"_app/immutable/assets/a.css": {Data: []byte("p{}")},
	}
	want := policy(index)
	h := handler(assets, want)

	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/", http.StatusOK},
		{"/d/wiki:codna/overview", http.StatusOK},
		{"/favicon.svg", http.StatusOK},
		{"/_app/immutable/entry/a.js", http.StatusOK},
		{"/_app/immutable/assets/a.css", http.StatusOK},
		{"/_app/immutable/entry/gone.js", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.status {
			t.Errorf("GET %s: status %d, want %d", tc.path, rec.Code, tc.status)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != want {
			t.Errorf("GET %s: Content-Security-Policy = %q, want %q", tc.path, got, want)
		}
	}
}
