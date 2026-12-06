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
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/storage"
)

// upload posts files as a browser would, so the multipart handling is exercised
// rather than a hand-built body that happens to match the parser.
func (c *client) upload(path string, files map[string]string) (int, map[string]any) {
	c.t.Helper()

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for name, content := range files {
		part, err := w.CreateFormFile("file", name)
		if err != nil {
			c.t.Fatal(err)
		}
		if _, err := io.WriteString(part, content); err != nil {
			c.t.Fatal(err)
		}
	}
	w.Close()

	req, err := http.NewRequest("POST", srv.URL+path, &body)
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
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	return resp.StatusCode, decoded
}

func TestUploadLandsInRaw(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	status, body := c.upload("/api/ingest/upload", map[string]string{
		"vendor-contract.md": "# Vendor Contract\n\nRenews 1 March.\n",
	})
	if status != http.StatusCreated {
		t.Fatalf("status %d: %v", status, body)
	}

	ingested, _ := body["ingested"].([]any)
	if len(ingested) != 1 {
		t.Fatalf("ingested = %v", body["ingested"])
	}
	first, _ := ingested[0].(map[string]any)
	address, _ := first["address"].(string)
	if !strings.HasPrefix(address, "raw:") {
		t.Errorf("address = %q, want it in raw", address)
	}
	if first["title"] != "Vendor Contract" {
		t.Errorf("title = %v", first["title"])
	}

	// The document is readable straight away at the address returned.
	status, doc := c.do("GET", "/api/documents/by-address?address="+address, nil)
	if status != http.StatusOK {
		t.Fatalf("read back %s: status %d (%v)", address, status, doc)
	}
}

// A batch upload is the normal case for a bulk import, and one bad file in it
// must not discard the rest.
func TestOneBadFileDoesNotSinkTheBatch(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	status, body := c.upload("/api/ingest/upload", map[string]string{
		"good.md": "# Good\n\nFine.\n",
		"bad.pdf": "not a pdf at all",
		"also.md": "# Also Good\n\nAlso fine.\n",
	})
	if status != http.StatusCreated {
		t.Fatalf("status %d: %v", status, body)
	}

	ingested, _ := body["ingested"].([]any)
	failed, _ := body["failed"].([]any)
	if len(ingested) != 2 {
		t.Errorf("ingested %d, want the two good files: %v", len(ingested), body)
	}
	if len(failed) != 1 {
		t.Fatalf("failed %d, want the one bad file: %v", len(failed), body)
	}
	f, _ := failed[0].(map[string]any)
	if f["filename"] != "bad.pdf" {
		t.Errorf("failure names %v, want bad.pdf", f["filename"])
	}
	if msg, _ := f["error"].(string); msg == "" {
		t.Error("the failure carries no reason, so the uploader learns nothing")
	}
}

// A single-file upload that fails is the most common failure there is, and
// collapsing it into one error message would drop the per-file reason. The
// report stands on its own even when nothing in it converted.
func TestABatchWhereEverythingFailsIsStillAReport(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	status, body := c.upload("/api/ingest/upload", map[string]string{
		"broken.pdf": "not a pdf",
	})
	if status != http.StatusCreated {
		t.Fatalf("status %d, want 201 with the failure reported: %v", status, body)
	}
	failed, _ := body["failed"].([]any)
	if len(failed) != 1 {
		t.Fatalf("failed = %v", body["failed"])
	}
	f, _ := failed[0].(map[string]any)
	msg, _ := f["error"].(string)
	if !strings.Contains(msg, "broken.pdf") {
		t.Errorf("the failure does not name the file: %q", msg)
	}
	// The reason is for a person to read, so the internal sentinel has no
	// business being on the end of it.
	if strings.HasSuffix(msg, ": invalid") {
		t.Errorf("the error sentinel leaked into the message: %q", msg)
	}
}

func TestUploadWithNoFileIsRejected(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	status, body := c.upload("/api/ingest/upload", map[string]string{})
	if status != http.StatusBadRequest {
		t.Errorf("status %d, want 400: %v", status, body)
	}
}

func TestIngestEndpointsRequireAuthentication(t *testing.T) {
	setup(t)
	anon := newClient(t)

	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/ingest/text"},
		{"GET", "/api/me/ingestions"},
	} {
		status, _ := anon.do(tc.method, tc.path, map[string]string{"title": "x", "content": "y"})
		if status != http.StatusUnauthorized {
			t.Errorf("%s %s: status %d, want 401", tc.method, tc.path, status)
		}
	}

	status, _ := anon.upload("/api/ingest/upload", map[string]string{"x.md": "# X\n"})
	if status != http.StatusUnauthorized {
		t.Errorf("POST /api/ingest/upload: status %d, want 401", status)
	}
}

// The upload history is per-person: it is the record of what you submitted,
// and one person's failed uploads are not another's business.
func TestIngestionHistoryIsPrivateToTheUploader(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	makeUser(t, "sam@codna.test", "Sam", testPassword)

	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)
	dana.upload("/api/ingest/upload", map[string]string{"dana-notes.md": "# Dana Notes\n"})

	status, body := dana.do("GET", "/api/me/ingestions", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, body)
	}
	rows, _ := body["ingestions"].([]any)
	if len(rows) != 1 {
		t.Fatalf("dana sees %d of her own ingestions, want 1", len(rows))
	}

	sam := newClient(t)
	sam.login("sam@codna.test", testPassword)
	status, body = sam.do("GET", "/api/me/ingestions", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, body)
	}
	if rows, _ := body["ingestions"].([]any); len(rows) != 0 {
		t.Errorf("sam sees %d of dana's ingestions", len(rows))
	}
}

func TestIngestTextRecordsSource(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	status, body := c.do("POST", "/api/ingest/text", map[string]string{
		"title":   "Support Thread",
		"content": "The customer reports the export is truncated at 1000 rows.\n",
		"source":  "https://support.example.com/t/4471",
	})
	if status != http.StatusCreated {
		t.Fatalf("status %d: %v", status, body)
	}
	if title, _ := body["title"].(string); title != "Support Thread" {
		t.Errorf("title = %q, want the one given", title)
	}

	status, list := c.do("GET", "/api/me/ingestions", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	rows, _ := list["ingestions"].([]any)
	if len(rows) != 1 {
		t.Fatalf("got %d ingestions", len(rows))
	}
	row, _ := rows[0].(map[string]any)
	if row["source"] != "https://support.example.com/t/4471" {
		t.Errorf("source = %v", row["source"])
	}
	if row["status"] != "ready" {
		t.Errorf("status = %v, want ready", row["status"])
	}
}

// A failed upload has no document, so if it did not show up here it would look
// to the uploader exactly like a file that vanished.
func TestFailedUploadsAppearInHistory(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	c.upload("/api/ingest/upload", map[string]string{"scan.pdf": "definitely not a pdf"})

	status, body := c.do("GET", "/api/me/ingestions", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, body)
	}
	rows, _ := body["ingestions"].([]any)
	if len(rows) != 1 {
		t.Fatalf("got %d ingestions, want the failure listed", len(rows))
	}
	row, _ := rows[0].(map[string]any)
	if row["status"] != "failed" {
		t.Errorf("status = %v, want failed", row["status"])
	}
	if msg, _ := row["error"].(string); msg == "" {
		t.Error("no reason recorded for the failure")
	}
	if row["address"] != nil {
		t.Errorf("a failed ingestion reports an address: %v", row["address"])
	}
}

// One upload's body has a ceiling: a batch of the largest files. Without it
// the whole body was written to temporary files before any file's own limit
// was looked at, so a single request could fill the disk.
func TestAnUploadLargerThanABatchIsRefused(t *testing.T) {
	setup(t, func(cfg *api.Config) {
		blobs, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cfg.Ingest = ingest.New(st, blobs, ingest.WithMaxBytes(1024))
	})
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	// Sixteen files of a kilobyte and a megabyte of framing are allowed;
	// three megabytes are not.
	status, body := c.upload("/api/ingest/upload", map[string]string{"big.md": strings.Repeat("x", 3<<20)})
	if status != http.StatusBadRequest || !strings.Contains(errMessage(body), "at most 1 MB in all") {
		t.Errorf("an oversized upload: %d %q", status, errMessage(body))
	}

	// A file over its own limit, in a body under the ceiling, is still a
	// report on that file, and the others in the batch go in.
	status, body = c.upload("/api/ingest/upload", map[string]string{
		"small.md": "# Small\n\nFine.\n", "large.md": strings.Repeat("y", 4096),
	})
	if status != http.StatusCreated {
		t.Fatalf("a batch under the ceiling: %d %v", status, body)
	}
	ingested, _ := body["ingested"].([]any)
	failed, _ := body["failed"].([]any)
	if len(ingested) != 1 || len(failed) != 1 {
		t.Errorf("ingested %d, failed %d; want one of each: %v", len(ingested), len(failed), body)
	}
}
