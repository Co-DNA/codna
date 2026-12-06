package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/api"
)

// typed sends a literal body under a content type of the caller's choosing,
// as a browser's form would, and answers with the status and error message.
func (c *client) typed(method, path, contentType, body string) (int, string) {
	c.t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader([]byte(body)))
	if err != nil {
		c.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.auth != "" {
		req.Header.Set("Authorization", "Bearer "+c.auth)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var decoded map[string]any
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &decoded)
	return resp.StatusCode, errMessage(decoded)
}

// A page is drawn at this origin, so a form in one posts here as whoever
// clicks it, past everything that stops another site. A form's fields can
// spell out JSON: a field named {"folder":…} with enctype text/plain arrives
// as {"folder":…}= and was read as the object, which shared the reader's
// folder with whoever wrote the page.
func TestAFormCannotWriteThroughASession(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@acme.test", "Dana")
	makeUser(t, "mallory@acme.test", "Mallory", testPassword)

	status, created := dana.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "finance", "title": "Budget", "content": "Private.",
	})
	if status != http.StatusCreated {
		t.Fatalf("create: %d %v", status, created)
	}
	share := `{"folder":"wiki:finance","recipient":"mallory@acme.test","permission":"write"}`
	shared := func() bool {
		t.Helper()
		_, body := dana.do("GET", "/api/folder-shares", nil)
		raw, _ := json.Marshal(body)
		return strings.Contains(string(raw), "mallory@acme.test")
	}

	for name, tc := range map[string]struct{ contentType, body string }{
		"the form as a browser sends it": {"text/plain", share + "=\r\n"},
		"with a charset":                 {"text/plain; charset=UTF-8", share + "=\r\n"},
		"in capitals":                    {"TEXT/PLAIN", share + "=\r\n"},
		"url-encoded":                    {"application/x-www-form-urlencoded", share + "="},
		"multipart, to no upload route":  {"multipart/form-data; boundary=x", share},
		"clean JSON, a form's type":      {"text/plain", share},
	} {
		t.Run(name, func(t *testing.T) {
			status, msg := dana.typed("POST", "/api/folder-shares", tc.contentType, tc.body)
			if status != http.StatusBadRequest || !strings.Contains(msg, "application/json") {
				t.Errorf("status %d %q, want 400 asking for application/json", status, msg)
			}
			if shared() {
				t.Fatal("the folder was shared")
			}
		})
	}

	// The shape is refused whoever sends it, and under any content type.
	t.Run("JSON with something after it", func(t *testing.T) {
		for _, body := range []string{share + "=\r\n", share + share, share + " x"} {
			status, msg := dana.typed("POST", "/api/folder-shares", "application/json", body)
			if status != http.StatusBadRequest || !strings.Contains(msg, "follows the JSON") {
				t.Errorf("%q: status %d %q, want 400 saying something follows the JSON", body, status, msg)
			}
		}
		if shared() {
			t.Fatal("the folder was shared")
		}
	})

	// A handler that reads no body would take a form's as it came.
	t.Run("a write with no body to read", func(t *testing.T) {
		for _, contentType := range []string{"application/x-www-form-urlencoded", "text/plain", "multipart/form-data; boundary=x"} {
			if status, _ := dana.typed("POST", "/api/auth/logout", contentType, ""); status != http.StatusBadRequest {
				t.Errorf("%s: status %d, want 400", contentType, status)
			}
		}
		if status, _ := dana.do("GET", "/api/auth/me", nil); status != http.StatusOK {
			t.Error("the form signed Dana out")
		}
	})

	// Nor any other type a browser sends without a script: a link's ping
	// posts "PING" as text/ping, at this origin, as whoever clicked.
	t.Run("a write with no body to read, under another type", func(t *testing.T) {
		for _, tc := range []struct{ contentType, body string }{
			{"text/ping", "PING"}, {"image/png", "\x89PNG"}, {"application/octet-stream", "x"}, {"", "x"},
		} {
			if status, msg := dana.typed("POST", "/api/auth/logout", tc.contentType, tc.body); status != http.StatusBadRequest ||
				!strings.Contains(msg, "application/json") {
				t.Errorf("%q: status %d %q, want 400", tc.contentType, status, msg)
			}
		}
		if status, _ := dana.do("GET", "/api/auth/me", nil); status != http.StatusOK {
			t.Error("a ping signed Dana out")
		}
	})

	t.Run("signing in from a form", func(t *testing.T) {
		stranger := newClient(t)
		login := `{"email":"mallory@acme.test","password":"` + testPassword + `"}`
		if status, _ := stranger.typed("POST", "/api/auth/login", "text/plain", login+"="); status != http.StatusBadRequest {
			t.Errorf("status %d, want 400", status)
		}
		if status, _ := stranger.do("GET", "/api/auth/me", nil); status == http.StatusOK {
			t.Error("a form signed someone in")
		}
	})

	// What the web app sends still works: JSON as JSON, with space after it or
	// none, and the share goes through.
	t.Run("the web app's own request", func(t *testing.T) {
		if status, msg := dana.typed("POST", "/api/folder-shares", "application/json", share+"\n"); status >= 300 {
			t.Fatalf("status %d %q", status, msg)
		}
		if !shared() {
			t.Error("the folder was not shared")
		}
	})
}

// The rule holds for every write there is, not only the ones named above, and
// only the three upload routes take a multipart body.
func TestEveryWriteRefusesAFormsBody(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@acme.test", "Dana")
	console := managementClient(t)

	const refusal = "send the request body as application/json"
	uploads, writes := 0, 0
	for pattern := range api.New(api.Config{}).RouteClasses() {
		method, path, _ := strings.Cut(pattern, " ")
		if method == "GET" {
			continue
		}
		writes++
		path = strings.NewReplacer("{id}", uuid.NewString(), "{version}", "1", "{path...}", "wiki/x.files/y.png",
			"{ref}", "x", "{name}", "x", "{n}", "1", "{address...}", "wiki:x").Replace(path)

		for _, contentType := range []string{"text/plain", "application/x-www-form-urlencoded"} {
			if status, msg := dana.typed(method, path, contentType, "{}="); status != http.StatusBadRequest || !strings.Contains(msg, refusal) {
				t.Errorf("%s as %s: %d %q, want the form refused", pattern, contentType, status, msg)
			}
		}

		for _, contentType := range []string{"text/ping", "image/gif", ""} {
			if status, msg := dana.typed(method, path, contentType, "PING"); status != http.StatusBadRequest || !strings.Contains(msg, refusal) {
				t.Errorf("%s as %q: %d %q, want it refused", pattern, contentType, status, msg)
			}
		}
		_, msg := dana.typed(method, path, "application/octet-stream", "x")
		if pattern == "PUT /api/recordings/{id}/pieces/{n}" {
			if strings.Contains(msg, refusal) {
				t.Errorf("%s refused the bytes a recording's piece is sent as: %q", pattern, msg)
			}
		} else if !strings.Contains(msg, refusal) {
			t.Errorf("%s took bytes: %q", pattern, msg)
		}
		// A write with nothing to say sends no body and no type, as the web
		// app does.
		if _, msg := dana.typed(method, path, "", ""); strings.Contains(msg, refusal) {
			t.Errorf("%s refused a write with no body: %q", pattern, msg)
		}

		_, msg = dana.typed(method, path, "multipart/form-data; boundary=x", "--x--\r\n")
		switch pattern {
		case "POST /api/documents/{id}/files", "POST /api/ingest/upload", "POST /api/imports":
			uploads++
			if strings.Contains(msg, refusal) {
				t.Errorf("%s refused the multipart body an upload is sent as: %q", pattern, msg)
			}
		default:
			if !strings.Contains(msg, refusal) {
				t.Errorf("%s took a multipart body: %q", pattern, msg)
			}
		}

		// Tooling with a token has no session for a page to borrow: what it
		// sent before, it may send still.
		if _, msg := console.typed(method, path, "application/x-www-form-urlencoded", "{}"); strings.Contains(msg, refusal) {
			t.Errorf("%s with a token: refused as a form: %q", pattern, msg)
		}
	}
	if uploads != 3 || writes < 80 {
		t.Errorf("%d upload routes among %d writes; the table looks wrong", uploads, writes)
	}
}

// A page is drawn at this origin, so a picture or a sound in one pointed at
// the API has each reader's browser call it, signed in. A read the browser
// makes to draw something is refused, except on the routes the web app
// itself loads that way; the app's own fetches, and links followed, pass.
func TestTheAPIIsNotLoadedAsAPicture(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@acme.test", "Dana")
	drawn := func(path, dest string) (int, string) {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Sec-Fetch-Dest", dest)
		resp, err := dana.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var decoded map[string]any
		raw, _ := io.ReadAll(resp.Body)
		_ = json.Unmarshal(raw, &decoded)
		return resp.StatusCode, errMessage(decoded)
	}
	const refusal = "not loaded as a picture"
	embedded := map[string]bool{
		"GET /api/files/{path...}": true, "GET /api/dashboards/{path...}": true, "GET /api/documents/{id}/recording": true,
		"GET /api/documents/{id}/speech/{n}": true, "GET /api/chat/messages/{id}/speech/{n}": true,
	}
	reads := 0
	for pattern := range api.New(api.Config{}).RouteClasses() {
		method, path, _ := strings.Cut(pattern, " ")
		if method != "GET" {
			continue
		}
		reads++
		path = strings.NewReplacer("{id}", uuid.NewString(), "{version}", "1", "{path...}", "wiki/x.files/y.png",
			"{ref}", "x", "{name}", "x", "{n}", "1", "{address...}", "wiki:x").Replace(path)
		for _, dest := range []string{"image", "audio", "video", "iframe", "style"} {
			status, msg := drawn(path, dest)
			refused := status == http.StatusForbidden && strings.Contains(msg, refusal)
			if embedded[pattern] && refused {
				t.Errorf("%s as %s: refused, but the web app loads it so", pattern, dest)
			}
			if !embedded[pattern] && !refused {
				t.Errorf("%s as %s: %d %q, want it refused", pattern, dest, status, msg)
			}
		}
		for _, dest := range []string{"empty", "document", ""} {
			if _, msg := drawn(path, dest); strings.Contains(msg, refusal) {
				t.Errorf("%s as %q: refused: %q", pattern, dest, msg)
			}
		}
	}
	if reads < 80 {
		t.Errorf("%d reads; the table looks wrong", reads)
	}
}

// What the API answers, found or refused, is kept by no cache: a shared
// computer's browser, or a proxy, would otherwise hold one person's pages
// for the next.
func TestTheAPIsAnswersAreNotKept(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@acme.test", "Dana")
	for _, path := range []string{"/api/auth/me", "/api/documents", "/api/documents/" + uuid.NewString()} {
		req, err := http.NewRequest("GET", srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := dana.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s (%d): Cache-Control %q, want no-store", path, resp.StatusCode, got)
		}
	}
}
