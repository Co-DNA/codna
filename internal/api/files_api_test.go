package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/storage"
)

// withFiles gives the server pages' files, over a fresh storage root.
func withFiles(t *testing.T) func(*api.Config) {
	return func(cfg *api.Config) {
		blobs, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cfg.Files = attachment.New(st, blobs, document.New(st))
	}
}

// uploadFile posts one file as the editor does, with a browser's headers.
func (c *client) uploadFile(docID, name string, data []byte, header http.Header) (int, map[string]any) {
	c.t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		c.t.Fatal(err)
	}
	_, _ = part.Write(data)
	w.Close()

	req, err := http.NewRequest("POST", srv.URL+"/api/documents/"+docID+"/files", &body)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var decoded map[string]any
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &decoded)
	return resp.StatusCode, decoded
}

// get fetches a path and returns the whole response, body read.
func (c *client) get(path string, header http.Header) (*http.Response, []byte) {
	c.t.Helper()
	req, err := http.NewRequest("GET", srv.URL+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

// A tiny PNG: the signature and the start of an IHDR, which is all sniffing
// looks at.
var tinyPNG = append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), make([]byte, 32)...)

func TestAPageFileIsAddedByAnEditorAndServedSafely(t *testing.T) {
	setup(t, withFiles(t))
	dana := personClient(t, "dana@codna.test", "Dana")
	id := writeDoc(t, dana, "Onboarding")

	status, body := dana.uploadFile(id, "Screenshot 1.png", tinyPNG, nil)
	if status != http.StatusCreated {
		t.Fatalf("upload: %d %v", status, body)
	}
	if body["name"] != "screenshot-1.png" || body["href"] != "onboarding.files/screenshot-1.png" ||
		body["url"] != "/api/files/wiki/onboarding.files/screenshot-1.png" || body["image"] != true {
		t.Errorf("upload answered %v", body)
	}

	status, body = dana.do("GET", "/api/documents/"+id+"/files", nil)
	if files, _ := body["files"].([]any); status != http.StatusOK || len(files) != 1 {
		t.Errorf("list: %d %v", status, body)
	}

	resp, data := dana.get("/api/files/wiki/onboarding.files/screenshot-1.png", nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(data, tinyPNG) {
		t.Fatalf("serve: %d, %d bytes", resp.StatusCode, len(data))
	}
	for header, want := range map[string]string{
		"Content-Type":                 "image/png",
		"X-Content-Type-Options":       "nosniff",
		"Content-Security-Policy":      "default-src 'none'; style-src 'unsafe-inline'; sandbox",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "private, no-cache",
		"Content-Disposition":          "inline; filename=screenshot-1.png",
	} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s: %q, want %q", header, got, want)
		}
	}

	// Asked again with what it had, the browser is told nothing changed.
	again, data := dana.get("/api/files/wiki/onboarding.files/screenshot-1.png",
		http.Header{"If-None-Match": {resp.Header.Get("ETag")}})
	if again.StatusCode != http.StatusNotModified || len(data) != 0 {
		t.Errorf("revalidation: %d with %d bytes", again.StatusCode, len(data))
	}
}

func TestAPDFDownloadsAndAnSVGIsRefused(t *testing.T) {
	setup(t, withFiles(t))
	dana := personClient(t, "dana@codna.test", "Dana")
	id := writeDoc(t, dana, "Contracts")

	if status, body := dana.uploadFile(id, "vendor.pdf", []byte("%PDF-1.7\n%%EOF\n"), nil); status != http.StatusCreated {
		t.Fatalf("upload: %d %v", status, body)
	}
	resp, _ := dana.get("/api/files/wiki/contracts.files/vendor.pdf", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Disposition") != "attachment; filename=vendor.pdf" ||
		resp.Header.Get("Content-Type") != "application/pdf" {
		t.Errorf("pdf: %d %q %q", resp.StatusCode, resp.Header.Get("Content-Disposition"), resp.Header.Get("Content-Type"))
	}

	status, body := dana.uploadFile(id, "logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), nil)
	if status != http.StatusBadRequest || !strings.Contains(errMessage(body), "PNG") {
		t.Errorf("svg: %d %q", status, errMessage(body))
	}
	// Bytes that claim to be an image and are a page are what they are.
	status, body = dana.uploadFile(id, "cat.png", []byte("<html><script>alert(1)</script>"), nil)
	if status != http.StatusBadRequest || !strings.Contains(errMessage(body), "text/html") {
		t.Errorf("html named .png: %d %q", status, errMessage(body))
	}
}

// A file has its page's permission, and a file someone cannot reach is the
// same 404 whether or not the page or the file exists.
func TestAPageFileHasItsPagesPermission(t *testing.T) {
	setup(t, withFiles(t))
	dana := personClient(t, "dana@codna.test", "Dana")
	sam := personClient(t, "sam@codna.test", "Sam")
	id := writeDoc(t, dana, "Plans")
	if status, body := dana.uploadFile(id, "map.png", tinyPNG, nil); status != http.StatusCreated {
		t.Fatalf("upload: %d %v", status, body)
	}

	for _, path := range []string{
		"/api/files/wiki/plans.files/map.png",
		"/api/files/wiki/plans.files/nothing.png",
		"/api/files/wiki/nowhere.files/map.png",
		"/api/files/wiki/plans.md",
	} {
		if resp, _ := sam.get(path, nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s for a stranger: %d, want 404", path, resp.StatusCode)
		}
	}
	if status, _ := sam.uploadFile(id, "x.png", tinyPNG, nil); status != http.StatusNotFound {
		t.Errorf("a stranger's upload: %d, want 404", status)
	}

	dana.do("POST", "/api/share", map[string]any{"documents": []string{id}, "recipient": "sam@codna.test"})
	if resp, _ := sam.get("/api/files/wiki/plans.files/map.png", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("after the page was shared: %d", resp.StatusCode)
	}
	// Reading is not editing.
	if status, _ := sam.uploadFile(id, "x.png", tinyPNG, nil); status != http.StatusForbidden {
		t.Errorf("a reader's upload: %d, want 403", status)
	}
	// And signed out, nothing.
	if resp, _ := newClient(t).get("/api/files/wiki/plans.files/map.png", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("signed out: %d, want 401", resp.StatusCode)
	}
}

// Another site's page cannot add files with whoever is signed in here.
func TestAnUploadFromAnotherOriginIsRefused(t *testing.T) {
	setup(t, withFiles(t))
	dana := personClient(t, "dana@codna.test", "Dana")
	id := writeDoc(t, dana, "Plans")
	status, _ := dana.uploadFile(id, "x.png", tinyPNG, http.Header{"Sec-Fetch-Site": {"cross-site"}})
	if status != http.StatusForbidden {
		t.Errorf("cross-site upload: %d, want 403", status)
	}
}
