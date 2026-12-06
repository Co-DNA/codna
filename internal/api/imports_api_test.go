package api_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/importer"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/storage"
)

// withImports adds the importer, and pages' files for the images it keeps,
// and hands the importer back so a test can run the worker itself rather
// than wait on one. Ingestion stores the files an import brings, so the two
// share one storage root, as they do in serve.
func withImports(t *testing.T, out **importer.Service) func(*api.Config) {
	return func(cfg *api.Config) {
		blobs, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cfg.Ingest = ingest.New(st, blobs)
		cfg.Files = attachment.New(st, blobs, document.New(st))
		*out = importer.New(st, cfg.Ingest, cfg.Files, importer.WithTempDir(t.TempDir()))
		cfg.Imports = *out
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// startImport posts an archive as the import page does: the folder first,
// then the file.
func (c *client) startImport(folder, filename string, archive []byte) (int, map[string]any) {
	c.t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if folder != "" {
		_ = w.WriteField("folder", folder)
	}
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		c.t.Fatal(err)
	}
	_, _ = part.Write(archive)
	w.Close()

	req, err := http.NewRequest("POST", srv.URL+"/api/imports", &body)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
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

func TestImportAnArchive(t *testing.T) {
	var imports *importer.Service
	setup(t, withImports(t, &imports))
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	status, body := c.startImport("Team Notes", "notes.zip", zipOf(t, map[string]string{
		"notes/Handbook.md":          "# Handbook\n\nSee [[Onboarding]].\n\n![org chart](img/org.png)\n\n![[layout.svg]]\n",
		"notes/People/Onboarding.md": "# Onboarding\n\nBack to [the handbook](../Handbook.md).\n",
		"notes/img/org.png":          "\x89PNG\r\n\x1a\nan org chart",
		"notes/img/layout.svg":       `<svg xmlns="http://www.w3.org/2000/svg"/>`,
	}))
	if status != http.StatusAccepted {
		t.Fatalf("status %d: %v", status, body)
	}
	started, _ := body["import"].(map[string]any)
	id, _ := started["id"].(string)
	if started["status"] != "queued" || started["folder"] != "raw:team-notes" || started["format"] != "markdown" {
		t.Errorf("started: %v", started)
	}

	if worked, err := imports.RunOnce(context.Background()); !worked || err != nil {
		t.Fatalf("run: %v %v", worked, err)
	}

	status, body = c.do("GET", "/api/imports/"+id, nil)
	if status != http.StatusOK {
		t.Fatalf("get: %d %v", status, body)
	}
	done, _ := body["import"].(map[string]any)
	report, _ := done["report"].(map[string]any)
	if done["status"] != "done" || done["done"] != float64(2) || report["created"] != float64(2) {
		t.Fatalf("done: %v", done)
	}
	skipped, _ := report["skipped"].([]any)
	if len(skipped) != 1 || skipped[0].(map[string]any)["path"] != "img/layout.svg" || report["files"] != float64(1) {
		t.Errorf("files %v, skipped: %v", report["files"], report["skipped"])
	}

	status, doc := c.do("GET", "/api/documents/by-address?address=raw:team-notes/handbook", nil)
	if status != http.StatusOK {
		t.Fatalf("read: %d %v", status, doc)
	}
	handbook, _ := doc["document"].(map[string]any)
	if content, _ := handbook["content"].(string); !strings.Contains(content, "[Onboarding](./people/onboarding.md)") ||
		!strings.Contains(content, "![org chart](handbook.files/org.png)") || !strings.Contains(content, "*[image: layout.svg]*") {
		t.Errorf("content: %s", content)
	}
	// The image is the page's own, served where its link says.
	resp, err := c.http.Get(srv.URL + "/api/files/raw/team-notes/handbook.files/org.png")
	if err != nil {
		t.Fatal(err)
	}
	image, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || string(image) != "\x89PNG\r\n\x1a\nan org chart" {
		t.Errorf("image: %d %s %q", resp.StatusCode, resp.Header.Get("Content-Type"), image)
	}

	// The listing counts the report rather than carrying it.
	status, body = c.do("GET", "/api/imports", nil)
	list, _ := body["imports"].([]any)
	if status != http.StatusOK || len(list) != 1 {
		t.Fatalf("list: %d %v", status, body)
	}
	first := list[0].(map[string]any)
	summary, _ := first["summary"].(map[string]any)
	if first["report"] != nil || summary["created"] != float64(2) || summary["skipped"] != float64(1) {
		t.Errorf("listed: %v", first)
	}

	// Another person cannot see it.
	makeUser(t, "lev@codna.test", "Lev", testPassword)
	other := newClient(t)
	other.login("lev@codna.test", testPassword)
	if status, _ := other.do("GET", "/api/imports/"+id, nil); status != http.StatusNotFound {
		t.Errorf("another person: %d", status)
	}
}

func TestImportRefusesWhatIsNotAnArchive(t *testing.T) {
	var imports *importer.Service
	setup(t, withImports(t, &imports))
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	status, body := c.startImport("", "notes.pdf", []byte("%PDF-1.4 a pdf"))
	if status != http.StatusBadRequest {
		t.Fatalf("status %d: %v", status, body)
	}
	errBody, _ := body["error"].(map[string]any)
	if msg, _ := errBody["message"].(string); !strings.Contains(msg, "not a zip archive") {
		t.Errorf("message: %v", body)
	}

	if status, _ := newClient(t).startImport("", "x.zip", zipOf(t, map[string]string{"a.md": "# A"})); status != http.StatusUnauthorized {
		t.Errorf("signed out: %d", status)
	}
}
