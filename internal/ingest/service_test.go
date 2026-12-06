package ingest_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

var st *store.Store

func TestMain(m *testing.M) {
	// The PDF tests run this binary as the process that reads a PDF apart
	// (pdfchild_test.go); it can also be told to hang or to fail.
	if len(os.Args) > 1 && os.Args[1] == ingest.PDFChildArg {
		switch os.Getenv("CODNA_TEST_PDF_CHILD") {
		case "hang":
			for {
			}
		case "fail":
			os.Exit(2)
		}
		if err := ingest.ServePDFChild(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	s, err := testdb.Open(context.Background(), "ingest")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping ingest integration tests: %v\n", err)
		// Converter tests need no database and must still run.
		os.Exit(m.Run())
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

// harness builds a service over a fresh database and a blob store in a temp
// directory, and returns the actor doing the ingesting.
func harness(t *testing.T, opts ...ingest.Option) (*ingest.Service, *storage.Local, domain.Actor) {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}

	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}

	u, err := st.CreateUser(ctx(), sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: "ingester@codna.test", Name: "Ingester",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	actor := domain.Actor{ID: u.ID, Email: u.Email, Name: u.Name, Via: domain.AuthSession}

	return ingest.New(st, blobs, opts...), blobs, actor
}

func ingestFile(t *testing.T, svc *ingest.Service, a domain.Actor, name, body string) ingest.Result {
	t.Helper()
	res, err := svc.File(ctx(), a, name, strings.NewReader(body))
	if err != nil {
		t.Fatalf("ingest %s: %v", name, err)
	}
	return res
}

func TestIngestFileLandsInRawWithProvenance(t *testing.T) {
	at := time.Date(2026, 9, 23, 11, 0, 0, 0, time.UTC)
	svc, blobs, actor := harness(t, ingest.WithClock(func() time.Time { return at }))

	res := ingestFile(t, svc, actor, "laptop-setup.md", "# Laptop Setup\n\nPlug it in.\n")

	// raw is dated, not foldered by the uploader: evidence is filed by when it
	// arrived, since that is the only thing true of every source.
	if res.Address.Space != domain.SpaceRaw || res.Address.Path != "2026/09" {
		t.Errorf("address = %s:%s/%s, want raw:2026/09/...",
			res.Address.Space, res.Address.Path, res.Address.Slug)
	}
	if res.Address.Slug != "laptop-setup" {
		t.Errorf("slug = %q, want it derived from the title", res.Address.Slug)
	}

	doc, err := st.GetDocument(ctx(), res.DocumentID)
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	if !strings.Contains(doc.Content, "Plug it in.") {
		t.Errorf("content = %q", doc.Content)
	}

	var meta map[string]any
	if err := json.Unmarshal(doc.FrontmatterExtra, &meta); err != nil {
		t.Fatalf("frontmatter: %v", err)
	}
	// Provenance travels in the document, so an export or an agent reading the
	// file can answer "where did this come from" without the database.
	for key, want := range map[string]string{
		"original_filename": "laptop-setup.md",
		"converter":         "markdown",
		"ingested_at":       "2026-09-23T11:00:00Z",
	} {
		if got, _ := meta[key].(string); got != want {
			t.Errorf("meta[%s] = %v, want %q", key, meta[key], want)
		}
	}

	// The ingestion row points back at the document and at the stored original.
	rows, err := st.ListIngestions(ctx(), sqlcgen.ListIngestionsParams{UserID: actor.ID, RowLimit: 10})
	if err != nil {
		t.Fatalf("list ingestions: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d ingestions, want 1", len(rows))
	}
	row := rows[0]
	if row.Status != "ready" {
		t.Errorf("status = %q, want ready", row.Status)
	}
	if row.DocumentID == nil || *row.DocumentID != res.DocumentID {
		t.Errorf("ingestion does not point at the document it produced")
	}
	if row.StorageKey == nil {
		t.Fatal("no storage key recorded")
	}

	original := readBlob(t, blobs, *row.StorageKey)
	if original != "# Laptop Setup\n\nPlug it in.\n" {
		t.Errorf("stored original = %q, want the bytes as uploaded", original)
	}
}

// Conversion is lossy by design, so the file people handed over has to survive
// it. Re-extracting later with a better converter depends on this.
func TestOriginalSurvivesAFailedConversion(t *testing.T) {
	svc, blobs, actor := harness(t)

	_, err := svc.File(ctx(), actor, "report.pdf", strings.NewReader("this is not a PDF at all"))
	if err == nil {
		t.Fatal("a corrupt PDF was accepted")
	}
	if !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("err = %v, want an invalid-input error the caller can show", err)
	}

	rows, err := st.ListIngestions(ctx(), sqlcgen.ListIngestionsParams{UserID: actor.ID, RowLimit: 10})
	if err != nil {
		t.Fatalf("list ingestions: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d ingestions, want the failure recorded", len(rows))
	}
	if rows[0].Status != "failed" {
		t.Errorf("status = %q, want failed", rows[0].Status)
	}
	if rows[0].Error == nil || *rows[0].Error == "" {
		t.Error("a failed ingestion recorded no reason")
	}
	if rows[0].DocumentID != nil {
		t.Error("a failed conversion produced a document")
	}

	if rows[0].StorageKey == nil {
		t.Fatal("the original was not stored")
	}
	if got := readBlob(t, blobs, *rows[0].StorageKey); got != "this is not a PDF at all" {
		t.Errorf("original = %q; a failed conversion must not cost the upload", got)
	}
}

// A file type with no converter is rejected before any document is written,
// but the bytes are still kept -- a format we cannot read today is one we may
// read next release.
func TestUnsupportedTypeIsKeptButNotFiled(t *testing.T) {
	svc, blobs, actor := harness(t)

	_, err := svc.File(ctx(), actor, "archive.zip", strings.NewReader("PK\x03\x04binary junk"))
	if err == nil {
		t.Fatal("an unconvertible file was filed into raw")
	}

	rows, _ := st.ListIngestions(ctx(), sqlcgen.ListIngestionsParams{UserID: actor.ID, RowLimit: 10})
	if len(rows) != 1 || rows[0].Status != "failed" {
		t.Fatalf("ingestion not recorded as failed: %+v", rows)
	}
	if rows[0].StorageKey == nil {
		t.Fatal("the original was discarded")
	}
	if readBlob(t, blobs, *rows[0].StorageKey) == "" {
		t.Error("the stored original is empty")
	}
}

// Ingesting the same file twice is two pieces of evidence, not one. They may
// differ; deciding they are the same is a judgement, not a hash comparison.
func TestReingestingTheSameFileKeepsBoth(t *testing.T) {
	at := time.Date(2026, 9, 23, 11, 0, 0, 0, time.UTC)
	svc, _, actor := harness(t, ingest.WithClock(func() time.Time { return at }))

	first := ingestFile(t, svc, actor, "policy.md", "# Travel Policy\n\nBook early.\n")
	second := ingestFile(t, svc, actor, "policy.md", "# Travel Policy\n\nBook earlier.\n")

	if first.DocumentID == second.DocumentID {
		t.Fatal("the second ingestion overwrote the first")
	}
	if second.Address.Slug != first.Address.Slug+"-2" {
		t.Errorf("second slug = %q, want %q", second.Address.Slug, first.Address.Slug+"-2")
	}

	doc, err := st.GetDocument(ctx(), first.DocumentID)
	if err != nil {
		t.Fatalf("get first document: %v", err)
	}
	if !strings.Contains(doc.Content, "Book early.") {
		t.Errorf("the first document was modified: %q", doc.Content)
	}
}

// Everything downstream -- indexing, link extraction, notifications -- runs off
// the outbox, and every consumer routes on event type. An ingestion that
// emitted a type of its own would be created, readable at its address, and
// missing from search: indistinguishable from a lost upload.
func TestIngestionEmitsAnOutboxEvent(t *testing.T) {
	svc, _, actor := harness(t)

	res := ingestFile(t, svc, actor, "notes.md", "# Standup Notes\n\nShipped.\n")

	worker := "ingest-test"
	events, err := st.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
		WorkerID: &worker, MaxAttempts: 5, BatchSize: 20,
		Lease: pgtype.Interval{Microseconds: int64(30 * time.Second / time.Microsecond), Valid: true},
	})
	if err != nil {
		t.Fatalf("claim events: %v", err)
	}
	var found *sqlcgen.ClaimEventsRow
	for i := range events {
		if events[i].EventType == ingest.EventCreated {
			found = &events[i]
		}
	}
	if found == nil {
		t.Fatalf("no %s event; got %d events", ingest.EventCreated, len(events))
	}
	if found.DocumentID == nil || *found.DocumentID != res.DocumentID {
		t.Error("the event does not name the document it created")
	}
	if found.RevisionID == nil {
		t.Error("the event does not name the revision, so an indexer cannot tell which version it is")
	}

	// The provenance a consumer needs to tell an ingested document from a
	// hand-written one is in the payload, not in the event type.
	var payload map[string]any
	if err := json.Unmarshal(found.Payload, &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if payload["ingestion_id"] != res.IngestionID.String() {
		t.Errorf("payload does not carry the ingestion: %v", payload)
	}
}

// Text ingestion is how an agent files something it was handed rather than
// something uploaded -- a pasted email, a page it fetched.
func TestTextIngestionRecordsItsSource(t *testing.T) {
	svc, _, actor := harness(t)

	res, err := svc.Text(ctx(), actor, ingest.TextInput{
		Title:   "Vendor Reply",
		Content: "They confirmed the renewal date is 1 March.\n",
		Source:  "https://mail.example.com/thread/9182",
	})
	if err != nil {
		t.Fatalf("ingest text: %v", err)
	}
	if res.Title != "Vendor Reply" {
		t.Errorf("title = %q", res.Title)
	}

	doc, err := st.GetDocument(ctx(), res.DocumentID)
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(doc.FrontmatterExtra, &meta); err != nil {
		t.Fatalf("frontmatter: %v", err)
	}
	if meta["source"] != "https://mail.example.com/thread/9182" {
		t.Errorf("source = %v, want the URL it came from", meta["source"])
	}
}

func TestOversizedUploadIsRefusedBeforeItIsStored(t *testing.T) {
	svc, blobs, actor := harness(t, ingest.WithMaxBytes(64))

	_, err := svc.File(ctx(), actor, "big.md", strings.NewReader(strings.Repeat("x", 500)))
	if err == nil {
		t.Fatal("an oversized upload was accepted")
	}
	if !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("err = %v, want an invalid-input error", err)
	}

	rows, _ := st.ListIngestions(ctx(), sqlcgen.ListIngestionsParams{UserID: actor.ID, RowLimit: 10})
	if len(rows) != 0 {
		t.Errorf("a refused upload left %d ingestion rows behind", len(rows))
	}
	_ = blobs
}

func TestBinaryFilesRoundTripThroughTheWholePipeline(t *testing.T) {
	svc, _, actor := harness(t)

	for _, tc := range []struct {
		fixture, converter, wants string
	}{
		{"sample.docx", "docx", "## Rollback"},
		{"sample.pdf", "pdf", "Deploy Runbook"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			data := fixture(t, tc.fixture)
			res, err := svc.File(ctx(), actor, tc.fixture, strings.NewReader(string(data)))
			if err != nil {
				t.Fatalf("ingest: %v", err)
			}
			if res.Converter != tc.converter {
				t.Errorf("converter = %q, want %q", res.Converter, tc.converter)
			}
			doc, err := st.GetDocument(ctx(), res.DocumentID)
			if err != nil {
				t.Fatalf("get document: %v", err)
			}
			if !strings.Contains(doc.Content, tc.wants) {
				t.Errorf("missing %q in stored content:\n%s", tc.wants, doc.Content)
			}
		})
	}
}

func readBlob(t *testing.T, blobs *storage.Local, key string) string {
	t.Helper()
	rc, err := blobs.Get(ctx(), key)
	if err != nil {
		t.Fatalf("read blob %s: %v", key, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read blob %s: %v", key, err)
	}
	return string(data)
}

// countingStore is a blob store that knows which page files it holds, so a
// test sees one left behind.
type countingStore struct {
	*storage.Local
	files map[string]bool
}

func (c *countingStore) PutIn(ctx context.Context, area, name string, r io.Reader) (string, error) {
	key, err := c.Local.PutIn(ctx, area, name, r)
	if err == nil && area == storage.AreaFiles {
		c.files[key] = true
	}
	return key, err
}

func (c *countingStore) Delete(ctx context.Context, key string) error {
	delete(c.files, key)
	return c.Local.Delete(ctx, key)
}

func TestAPageArrivesWithItsFiles(t *testing.T) {
	_, local, actor := harness(t)
	blobs := &countingStore{Local: local, files: map[string]bool{}}
	svc := ingest.New(st, blobs)
	ingID, err := svc.Keep(ctx(), actor, "export.zip", "application/zip", 1, strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\na diagram")
	page := ingest.Page{
		IngestionID: ingID, Path: "imports/acme", Slug: "deploying", Title: "Deploying",
		Content: "![diagram](deploying.files/diagram.png)\n",
		Files: []ingest.PageFile{{Name: "diagram.png", MIMEType: "image/png",
			Read: func() ([]byte, error) { return png, nil }}},
	}
	doc, err := svc.CreatePage(ctx(), actor, page)
	if err != nil {
		t.Fatal(err)
	}
	row, err := st.GetAttachment(ctx(), sqlcgen.GetAttachmentParams{DocumentID: doc.ID, Name: "diagram.png"})
	if err != nil || row.MimeType != "image/png" || row.ByteSize != int64(len(png)) || !blobs.files[row.StorageKey] {
		t.Fatalf("attachment: %+v %v", row, err)
	}

	// A page that cannot be written takes its files' bytes with it.
	if _, err := svc.CreatePage(ctx(), actor, page); !errors.Is(err, ingest.ErrAddressTaken) {
		t.Fatalf("second page at the address: %v", err)
	}
	if _, err := svc.RevisePage(ctx(), actor, doc.ID, doc.Version+5, page, "again"); err == nil {
		t.Fatal("revised a version that is not the page's")
	}
	if len(blobs.files) != 1 {
		t.Errorf("%d page files in storage, want 1", len(blobs.files))
	}

	// A version brings the files it names, beside the ones before it.
	page.Content = "![diagram](deploying.files/diagram-2.png)\n"
	page.Files = []ingest.PageFile{{Name: "diagram-2.png", MIMEType: "image/png",
		Read: func() ([]byte, error) { return append(png, " redrawn"...), nil }}}
	if _, err := svc.RevisePage(ctx(), actor, doc.ID, doc.Version, page, "again"); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.AttachmentsForDocument(ctx(), doc.ID)
	if len(rows) != 2 || len(blobs.files) != 2 {
		t.Errorf("%d files on the page, %d in storage", len(rows), len(blobs.files))
	}

	// Two files of one name are refused before anything is stored.
	page.Slug, page.Files = "twice", append(page.Files, page.Files[0])
	if _, err := svc.CreatePage(ctx(), actor, page); err == nil || errors.Is(err, ingest.ErrAddressTaken) {
		t.Errorf("two files of one name: %v", err)
	}
	if len(blobs.files) != 2 {
		t.Errorf("%d page files in storage after a refusal", len(blobs.files))
	}
}
