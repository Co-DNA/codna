package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/storage"
)

// withDashboards gives the server pages' files and dashboards over them.
func withDashboards(t *testing.T) func(*api.Config) {
	return func(cfg *api.Config) {
		blobs, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		docs := document.New(st)
		cfg.Files = attachment.New(st, blobs, docs)
		cfg.Dashboards = dashboard.New(st, docs, cfg.Files)
	}
}

// A dashboard published over the API is a page whose drawing is served with
// its data put in, under a policy that keeps it in a sandbox of its own
// (docs/adr/0036), and only to whoever can read the page.
func TestADashboardIsPublishedAndItsDrawingServedSandboxed(t *testing.T) {
	setup(t, withDashboards(t))
	dana := personClient(t, "dana@codna.test", "Dana")
	erin := personClient(t, "erin@codna.test", "Erin")

	status, body := dana.do("POST", "/api/dashboards", map[string]any{
		"document": "output:dashboards/campaigns", "title": "Campaigns",
		"description": "Spend for each campaign.",
		"html":        "<!doctype html><html><head><title>Campaigns</title></head><body><p id=s></p></body></html>",
		"data":        map[string]any{"stats": []map[string]any{{"day": "2026-11-05", "spend": 120.5}}},
	})
	if status != http.StatusCreated || body["created"] != true {
		t.Fatalf("publish: %d %v", status, body)
	}
	drawing, _ := body["drawing"].(map[string]any)
	if drawing["href"] != "campaigns.files/dashboard.html" || drawing["mime_type"] != "text/html" {
		t.Fatalf("drawing = %v", drawing)
	}
	doc, _ := body["document"].(map[string]any)
	if content, _ := doc["content"].(string); !strings.Contains(content, "![Campaigns](campaigns.files/dashboard.html)") {
		t.Fatalf("content = %q", content)
	}

	frame := http.Header{"Sec-Fetch-Dest": {"iframe"}}
	resp, data := dana.get("/api/dashboards/output/dashboards/campaigns.files/dashboard.html?theme=dark", frame)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("serve: %d %s", resp.StatusCode, data)
	}
	for header, want := range map[string]string{
		"Content-Type":            "text/html; charset=utf-8",
		"Content-Security-Policy": dashboard.CSP,
		"Referrer-Policy":         "no-referrer",
		"X-Content-Type-Options":  "nosniff",
		"Cache-Control":           "private, no-cache",
	} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s: %q, want %q", header, got, want)
		}
	}
	if !strings.Contains(string(data), `"stats":[{"day":"2026-11-05","spend":120.5}]`) || !strings.Contains(string(data), "color-scheme:dark") {
		t.Errorf("served without its data or theme:\n%s", data)
	}
	again, _ := dana.get("/api/dashboards/output/dashboards/campaigns.files/dashboard.html?theme=dark",
		http.Header{"If-None-Match": {resp.Header.Get("ETag")}, "Sec-Fetch-Dest": {"iframe"}})
	if again.StatusCode != http.StatusNotModified {
		t.Errorf("revalidation: %d", again.StatusCode)
	}

	// Only into a frame: opened as a page of its own, or by a signed-in
	// browser that does not say what for, it is refused.
	for _, dest := range []string{"document", ""} {
		header := http.Header{}
		if dest != "" {
			header.Set("Sec-Fetch-Dest", dest)
		}
		if resp, _ := dana.get("/api/dashboards/output/dashboards/campaigns.files/dashboard.html", header); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("Sec-Fetch-Dest %q: %d, want refused", dest, resp.StatusCode)
		}
	}

	// The file's own route downloads it, inert.
	raw, _ := dana.get("/api/files/output/dashboards/campaigns.files/dashboard.html", nil)
	if raw.Header.Get("Content-Disposition") != "attachment; filename=dashboard.html" ||
		!strings.Contains(raw.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("the file itself: %q %q", raw.Header.Get("Content-Disposition"), raw.Header.Get("Content-Security-Policy"))
	}

	// Someone who cannot read the page gets what a missing one gets.
	if resp, _ := erin.get("/api/dashboards/output/dashboards/campaigns.files/dashboard.html", frame); resp.StatusCode != http.StatusNotFound {
		t.Errorf("erin: %d, want 404", resp.StatusCode)
	}
	if status, _ := erin.do("GET", "/api/documents/"+docID(body)+"/refresher", nil); status != http.StatusNotFound {
		t.Errorf("erin's refresher: %d, want 404", status)
	}

	// Nothing has refreshed it yet.
	if status, got := dana.do("GET", "/api/documents/"+docID(body)+"/refresher", nil); status != http.StatusOK || got["refresher"] != nil {
		t.Errorf("refresher: %d %v", status, got)
	}

	// Data that is not an object of datasets is refused.
	if status, got := dana.do("POST", "/api/dashboards", map[string]any{
		"document": "output:dashboards/campaigns", "data": []int{1, 2},
	}); status != http.StatusBadRequest {
		t.Errorf("data as a list: %d %v", status, got)
	}
}
