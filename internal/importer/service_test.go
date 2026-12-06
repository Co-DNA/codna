package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "importer")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping importer integration tests: %v\n", err)
		// The format and archive tests need no database and must still run.
		os.Exit(m.Run())
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

type harness struct {
	t      *testing.T
	ctx    context.Context
	svc    *Service
	ingest *ingest.Service
	docs   *document.Service
	files  *attachment.Service
	blobs  string
	actor  domain.Actor
}

func newHarness(t *testing.T, opts ...attachment.Option) *harness {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	ctx := context.Background()
	if err := testdb.Reset(ctx, st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	root := t.TempDir()
	blobs, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	ing := ingest.New(st, blobs)
	docs := document.New(st)
	files := attachment.New(st, blobs, docs, opts...)
	h := &harness{
		t: t, ctx: ctx, ingest: ing, docs: docs, files: files, blobs: root,
		svc: New(st, ing, files, WithTempDir(t.TempDir())),
	}
	h.actor = h.person("importer@codna.test")
	return h
}

func (h *harness) person(email string) domain.Actor {
	h.t.Helper()
	u, err := st.CreateUser(h.ctx, sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: email, Name: strings.Split(email, "@")[0],
	})
	if err != nil {
		h.t.Fatalf("create user: %v", err)
	}
	return domain.Actor{ID: u.ID, Email: u.Email, Name: u.Name, Via: domain.AuthSession}
}

// importArchive uploads an archive and runs the worker until it is done.
func (h *harness) importArchive(archive, folder string) Import {
	h.t.Helper()
	f, err := os.Open(archive)
	if err != nil {
		h.t.Fatal(err)
	}
	defer f.Close()
	started, err := h.svc.Start(h.ctx, h.actor, StartInput{Filename: "acme-export.zip", Archive: f, Folder: folder})
	if err != nil {
		h.t.Fatalf("start: %v", err)
	}
	if started.Status != StatusQueued {
		h.t.Fatalf("started as %s", started.Status)
	}
	for {
		worked, err := h.svc.RunOnce(h.ctx)
		if err != nil {
			h.t.Fatalf("run: %v", err)
		}
		if !worked {
			break
		}
	}
	done, err := h.svc.Get(h.ctx, h.actor, started.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	if done.Status != StatusDone {
		h.t.Fatalf("import %s: %s", done.Status, done.Error)
	}
	return done
}

func (h *harness) doc(address string) document.Document {
	h.t.Helper()
	d, err := h.docs.Get(h.ctx, h.actor, address)
	if err != nil {
		h.t.Fatalf("get %s: %v", address, err)
	}
	return d
}

func (h *harness) count(query string, args ...any) int {
	h.t.Helper()
	var n int
	if err := st.Pool().QueryRow(h.ctx, query, args...).Scan(&n); err != nil {
		h.t.Fatalf("%s: %v", query, err)
	}
	return n
}

func TestImportNotionIntoRaw(t *testing.T) {
	h := newHarness(t)
	imp := h.importArchive(zipFixture(t, "notion", nil), "")

	// Named after the workspace's top page, in raw, under imports/.
	if imp.FolderAddress() != "raw:imports/acme-wiki" || imp.Format != "notion" || imp.Archive != "acme-export.zip" {
		t.Errorf("import: %+v", imp)
	}
	if imp.Done != 7 || imp.Total != 7 || imp.Report == nil || imp.Report.Created != 7 {
		t.Fatalf("progress %d/%d, report %+v", imp.Done, imp.Total, imp.Report)
	}

	eng := h.doc("raw:imports/acme-wiki/engineering")
	if eng.Title != "Engineering" || !strings.Contains(eng.Content, "[deploy](./engineering/deploying-the-whole-story.md#rollback)") {
		t.Errorf("engineering: %q\n%s", eng.Title, eng.Content)
	}
	// Provenance rides in the page, and the page points at the archive.
	var extra map[string]any
	row, err := st.GetDocument(h.ctx, eng.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(row.FrontmatterExtra, &extra)
	if extra["imported_from"] != "notion" || extra["source_id"] != "1b2c3d4e5f60718293a4b5c6d7e8f90a" ||
		extra["archive"] != "acme-export.zip" {
		t.Errorf("provenance: %v", extra)
	}
	ing, err := st.GetIngestion(h.ctx, *row.SourceIngestionID)
	if err != nil || ing.Filename != "acme-export.zip" || ing.Status != "ready" || ing.StorageKey == nil {
		t.Errorf("archive ingestion: %+v %v", ing, err)
	}

	// Every page is a document.created event, which is how the index, the
	// link graph and folder shares hear of it.
	if n := h.count(`SELECT count(*) FROM events WHERE event_type = 'document.created'`); n != 7 {
		t.Errorf("%d created events", n)
	}

	// Private to the importer, as every new document is; and so is the
	// import itself.
	other := h.person("other@codna.test")
	if _, err := h.docs.Get(h.ctx, other, "raw:imports/acme-wiki/engineering"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another person reads an imported page: %v", err)
	}
	if _, err := h.svc.Get(h.ctx, other, imp.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another person reads the import: %v", err)
	}
	if list, _ := h.svc.List(h.ctx, other, 10); len(list) != 0 {
		t.Errorf("another person lists %d imports", len(list))
	}
}

func TestReimportAddsVersionsAndKeepsDeletions(t *testing.T) {
	h := newHarness(t)
	first := h.importArchive(zipFixture(t, "notion", nil), "imports/acme")
	if first.Report.Created != 7 {
		t.Fatalf("first: %+v", first.Report)
	}
	before := h.doc("raw:imports/acme/engineering")

	// Deleted here since: a re-import leaves it deleted.
	if err := h.docs.Delete(h.ctx, h.actor, "raw:imports/acme/meetings/kickoff"); err != nil {
		t.Fatal(err)
	}

	// The next export: Engineering changed, Untitled is gone, Hiring is new.
	root := "Export-7c9a2b1e-0000-4000-8000-123456789abc/"
	eng := root + "Acme Wiki 0a1b2c3d4e5f60718293a4b5c6d7e8f9/Engineering 1b2c3d4e5f60718293a4b5c6d7e8f90a.md"
	untitled := root + "Acme Wiki 0a1b2c3d4e5f60718293a4b5c6d7e8f9/Untitled 5f60718293a4b5c6d7e8f90a1b2c3d4e.md"
	hiring := root + "Acme Wiki 0a1b2c3d4e5f60718293a4b5c6d7e8f9/Hiring 6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d.md"
	next := zipFixtureEdited(t, "notion", map[string][]byte{
		eng:      []byte("# Engineering\n\nRewritten. See [Hiring](Hiring%206a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d.md).\n"),
		hiring:   []byte("# Hiring\n\nWe are hiring. Ask [Engineering](Engineering%201b2c3d4e5f60718293a4b5c6d7e8f90a.md).\n"),
		untitled: nil,
	})
	second := h.importArchive(next, "imports/acme")
	r := second.Report
	if r.Created != 1 || r.Updated != 1 || r.Unchanged != 4 {
		t.Errorf("created %d updated %d unchanged %d", r.Created, r.Updated, r.Unchanged)
	}
	if len(r.Kept) != 1 || r.Kept[0].Page != "raw:imports/acme/meetings/kickoff" {
		t.Errorf("kept: %+v", r.Kept)
	}
	if len(r.Missing) != 1 || r.Missing[0].Page != "raw:imports/acme/untitled" {
		t.Errorf("missing: %+v", r.Missing)
	}

	// The same document, a version on, its earlier text in its history.
	after := h.doc("raw:imports/acme/engineering")
	if after.ID != before.ID || after.Version != before.Version+1 {
		t.Errorf("engineering: %s v%d, was %s v%d", after.ID, after.Version, before.ID, before.Version)
	}
	if !strings.Contains(after.Content, "[Hiring](./hiring.md)") {
		t.Errorf("engineering now:\n%s", after.Content)
	}
	rev, err := st.LatestRevision(h.ctx, after.ID)
	if err != nil || rev.ChangeSummary == nil || *rev.ChangeSummary != "Imported again from acme-export.zip" {
		t.Errorf("revision: %+v %v", rev, err)
	}
	if hire := h.doc("raw:imports/acme/hiring"); !strings.Contains(hire.Content, "[Engineering](./engineering.md)") {
		t.Errorf("hiring:\n%s", hire.Content)
	}
	if _, err := h.docs.Get(h.ctx, h.actor, "raw:imports/acme/meetings/kickoff"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the deleted page came back: %v", err)
	}
	// An unchanged page gained no version.
	if home := h.doc("raw:imports/acme/index"); home.Version != 1 {
		t.Errorf("home at v%d", home.Version)
	}

	// A different folder is a fresh copy, not an update.
	third := h.importArchive(next, "imports/acme-copy")
	if third.Report.Created != 7 || third.Report.Updated != 0 {
		t.Errorf("copy: %+v", third.Report)
	}
}

func TestImportResumesWithoutDuplicates(t *testing.T) {
	h := newHarness(t)
	imp := h.importArchive(zipFixture(t, "notion", nil), "imports/acme")
	docs := h.count(`SELECT count(*) FROM documents`)

	// A worker that died mid-import: its lease ran out with the import
	// still running. The next worker picks it up and redoes nothing.
	if _, err := st.Pool().Exec(h.ctx, `
		UPDATE imports SET status = 'running', lease_until = now() - interval '1 minute',
		       report = '{}', done = 3, finished_at = NULL
		WHERE id = $1`, imp.ID); err != nil {
		t.Fatal(err)
	}
	if worked, err := h.svc.RunOnce(h.ctx); !worked || err != nil {
		t.Fatalf("resume: %v %v", worked, err)
	}
	resumed, err := h.svc.Get(h.ctx, h.actor, imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Status != StatusDone || resumed.Report.Created != 0 || resumed.Report.Unchanged != 7 {
		t.Errorf("resumed: %s %+v", resumed.Status, resumed.Report)
	}
	if n := h.count(`SELECT count(*) FROM documents`); n != docs {
		t.Errorf("%d documents after resuming, %d before", n, docs)
	}

	// One that kept dying is given up on, and says how to go on.
	if _, err := st.Pool().Exec(h.ctx, `
		UPDATE imports SET status = 'running', lease_until = now() - interval '1 minute', attempts = 3
		WHERE id = $1`, imp.ID); err != nil {
		t.Fatal(err)
	}
	if worked, err := h.svc.RunOnce(h.ctx); worked || err != nil {
		t.Fatalf("abandoned import claimed: %v %v", worked, err)
	}
	failed, _ := h.svc.Get(h.ctx, h.actor, imp.ID)
	if failed.Status != StatusFailed || !strings.Contains(failed.Error, "picks up where it left off") {
		t.Errorf("abandoned: %s %q", failed.Status, failed.Error)
	}
}

func TestStartRefusals(t *testing.T) {
	h := newHarness(t)

	_, err := h.svc.Start(h.ctx, h.actor, StartInput{Filename: "notes.pdf", Archive: strings.NewReader("%PDF-1.4 a pdf")})
	if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "not a zip archive") {
		t.Errorf("not a zip: %v", err)
	}
	// Kept regardless, and listed as failed, as every upload is.
	rows, _ := st.ListIngestions(h.ctx, sqlcgen.ListIngestionsParams{UserID: h.actor.ID, RowLimit: 5})
	if len(rows) != 1 || rows[0].Status != "failed" || rows[0].StorageKey == nil {
		t.Errorf("ingestions: %+v", rows)
	}

	if _, err := h.svc.Start(h.ctx, h.actor, StartInput{Filename: "e.zip", Archive: strings.NewReader("")}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("empty: %v", err)
	}

	small := New(st, h.ingest, h.files, WithTempDir(t.TempDir()), WithLimits(Limits{
		MaxArchiveBytes: 100, MaxEntries: 10, MaxEntryBytes: 100, MaxTotalBytes: 100, MaxRatio: 10,
	}))
	f, _ := os.Open(zipFixture(t, "notion", nil))
	defer f.Close()
	if _, err := small.Start(h.ctx, h.actor, StartInput{Filename: "big.zip", Archive: f}); !errors.Is(err, domain.ErrInvalid) ||
		!strings.Contains(err.Error(), "larger than") {
		t.Errorf("too big: %v", err)
	}

	// Two imports into one folder at once would each plan the same pages.
	archive := zipFixture(t, "obsidian", nil)
	for i, want := range []error{nil, domain.ErrConflict} {
		f, _ := os.Open(archive)
		_, err := h.svc.Start(h.ctx, h.actor, StartInput{Filename: "vault.zip", Archive: f, Folder: "notes"})
		f.Close()
		if !errors.Is(err, want) {
			t.Errorf("start %d: %v", i, err)
		}
	}

	if _, err := h.svc.Start(h.ctx, domain.Management(domain.AuthToken, domain.NewID()), StartInput{
		Filename: "vault.zip", Archive: strings.NewReader("x"),
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("management: %v", err)
	}
}

func TestNewPagesStepAroundSomeoneElsesAddress(t *testing.T) {
	h := newHarness(t)
	// Somebody else's private raw page already sits where Engineering would.
	other := h.person("other@codna.test")
	ingID, err := h.ingest.Keep(h.ctx, other, "x.zip", "application/zip", 1, strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.ingest.CreatePage(h.ctx, other, ingest.Page{
		IngestionID: ingID, Path: "imports/acme-wiki", Slug: "engineering", Title: "Theirs", Content: "theirs",
	}); err != nil {
		t.Fatal(err)
	}

	h.importArchive(zipFixture(t, "notion", nil), "")
	home := h.doc("raw:imports/acme-wiki/index")
	if !strings.Contains(home.Content, "[Engineering](./engineering-2.md)") {
		t.Errorf("home:\n%s", home.Content)
	}
	if eng := h.doc("raw:imports/acme-wiki/engineering-2"); eng.Title != "Engineering" {
		t.Errorf("engineering-2 is %q", eng.Title)
	}
}

// zipFixtureEdited zips a fixture with some files replaced, added, or (nil)
// removed.
func zipFixtureEdited(t *testing.T, dir string, changes map[string][]byte) string {
	t.Helper()
	files := map[string][]byte{}
	root := "testdata/" + dir + "/"
	err := walkFiles(root, func(rel string, data []byte) {
		files[rel] = data
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range changes {
		if data == nil {
			delete(files, name)
		} else {
			files[name] = data
		}
	}
	return zipFixture(t, "", files)
}

// The Notion fixture's page with images, and its folder of files, as the
// archive names them.
const (
	notionRoot     = "Export-7c9a2b1e-0000-4000-8000-123456789abc/"
	deployingPage  = notionRoot + "Acme Wiki 0a1b2c3d4e5f60718293a4b5c6d7e8f9/Engineering 1b2c3d4e5f60718293a4b5c6d7e8f90a/Deploying the whole story 2c3d4e5f60718293a4b5c6d7e8f90a1b.md"
	deployingFiles = notionRoot + "Acme Wiki 0a1b2c3d4e5f60718293a4b5c6d7e8f9/Engineering 1b2c3d4e5f60718293a4b5c6d7e8f90a/Deploying the whole story 2c3d4e5f60718293a4b5c6d7e8f90a1b/"
)

// storedFiles counts the page files in storage, so a test sees one written
// twice or left behind.
func (h *harness) storedFiles() int {
	h.t.Helper()
	n := 0
	err := filepath.WalkDir(filepath.Join(h.blobs, storage.AreaFiles), func(_ string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return fs.SkipAll
		}
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

// fileBytes reads a page's file as a reader of the page would.
func (h *harness) fileBytes(actor domain.Actor, path string) ([]byte, error) {
	a, err := h.files.Find(h.ctx, actor, path)
	if err != nil {
		return nil, err
	}
	rc, err := h.files.Open(h.ctx, a)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func TestImportedPagesKeepTheirImages(t *testing.T) {
	h := newHarness(t)
	imp := h.importArchive(zipFixture(t, "notion", nil), "")
	const dep = "raw:imports/acme-wiki/engineering/deploying-the-whole-story"

	// The page shows its own copy, and a link to the same picture reaches
	// the same file.
	page := h.doc(dep)
	for _, want := range []string{
		"![architecture.png](deploying-the-whole-story.files/architecture.png)",
		"[the diagram](deploying-the-whole-story.files/architecture.png)",
		"*[image: flow.svg]*",
		"![Status board](https://status.acme.example/board.png)",
	} {
		if !strings.Contains(page.Content, want) {
			t.Errorf("page lacks %q:\n%s", want, page.Content)
		}
	}
	files, err := h.files.List(h.ctx, h.actor, dep)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name != "architecture.png" || files[0].MIMEType != "image/png" {
		t.Fatalf("files: %+v", files)
	}
	want, _ := os.ReadFile("testdata/notion/" + deployingFiles + "architecture.png")
	got, err := h.fileBytes(h.actor, "raw/imports/acme-wiki/engineering/deploying-the-whole-story.files/architecture.png")
	if err != nil || string(got) != string(want) {
		t.Errorf("served %d bytes, want %d: %v", len(got), len(want), err)
	}
	row, err := st.GetAttachment(h.ctx, sqlcgen.GetAttachmentParams{DocumentID: page.ID, Name: "architecture.png"})
	if err != nil || row.CreatedBy == nil || *row.CreatedBy != h.actor.ID {
		t.Errorf("attachment row: %+v %v", row, err)
	}
	// The version that names it arrived with it: the first and only one.
	if page.Version != 1 {
		t.Errorf("page at v%d", page.Version)
	}
	if n := h.count(`SELECT count(*) FROM attachments`); n != 1 || h.storedFiles() != 1 {
		t.Errorf("%d attachment rows, %d stored files", n, h.storedFiles())
	}

	// The report counts it, and lists only what no page kept.
	r := imp.Report
	if r.Files != 1 {
		t.Errorf("report files %d", r.Files)
	}
	var skipped []string
	for _, s := range r.Skipped {
		skipped = append(skipped, path.Base(s.Path))
	}
	sort.Strings(skipped)
	if strings.Join(skipped, ",") != "board.png,flow.svg,runbook.xlsx" {
		t.Errorf("skipped: %+v", r.Skipped)
	}

	// The file has its page's permission: nobody else sees it, not even
	// that it exists.
	other := h.person("other@codna.test")
	if _, err := h.fileBytes(other, "raw/imports/acme-wiki/engineering/deploying-the-whole-story.files/architecture.png"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another person reads the image: %v", err)
	}
}

func TestReimportReusesUnchangedImagesAndAddsChangedOnes(t *testing.T) {
	h := newHarness(t)
	const dep = "raw:imports/acme/engineering/deploying-the-whole-story"
	h.importArchive(zipFixture(t, "notion", nil), "imports/acme")
	first := h.doc(dep)

	// The same export again: nothing changed, so nothing is stored twice.
	same := h.importArchive(zipFixture(t, "notion", nil), "imports/acme")
	if same.Report.Unchanged != 7 || same.Report.Files != 1 {
		t.Errorf("same export: %+v", same.Report)
	}
	if again := h.doc(dep); again.Version != first.Version {
		t.Errorf("deploying went from v%d to v%d", first.Version, again.Version)
	}
	if h.storedFiles() != 1 {
		t.Errorf("%d stored files after the same export", h.storedFiles())
	}

	// The diagram was redrawn: a new file beside the old one, which the
	// earlier version still shows.
	redrawn := []byte("\x89PNG\r\n\x1a\nthe diagram, redrawn")
	changed := h.importArchive(zipFixtureEdited(t, "notion", map[string][]byte{
		deployingFiles + "architecture.png": redrawn,
	}), "imports/acme")
	if changed.Report.Updated != 1 || changed.Report.Unchanged != 6 {
		t.Errorf("changed export: %+v", changed.Report)
	}
	now := h.doc(dep)
	if now.Version != first.Version+1 || !strings.Contains(now.Content, "(deploying-the-whole-story.files/architecture-2.png)") ||
		strings.Contains(now.Content, "architecture.png)") {
		t.Errorf("v%d:\n%s", now.Version, now.Content)
	}
	got, err := h.fileBytes(h.actor, "raw/imports/acme/engineering/deploying-the-whole-story.files/architecture-2.png")
	if err != nil || string(got) != string(redrawn) {
		t.Errorf("redrawn: %q %v", got, err)
	}
	if _, err := h.fileBytes(h.actor, "raw/imports/acme/engineering/deploying-the-whole-story.files/architecture.png"); err != nil {
		t.Errorf("the first drawing is gone: %v", err)
	}
	if rev, err := st.GetRevision(h.ctx, sqlcgen.GetRevisionParams{DocumentID: now.ID, Version: first.Version}); err != nil ||
		!strings.Contains(rev.Content, "files/architecture.png)") {
		t.Errorf("the first version: %v\n%s", err, rev.Content)
	}

	// Back to the first drawing: its file is still there, and is used again.
	h.importArchive(zipFixture(t, "notion", nil), "imports/acme")
	back := h.doc(dep)
	if back.Version != now.Version+1 || !strings.Contains(back.Content, "files/architecture.png)") {
		t.Errorf("back at v%d:\n%s", back.Version, back.Content)
	}
	if n := h.count(`SELECT count(*) FROM attachments WHERE document_id = $1`, back.ID); n != 2 || h.storedFiles() != 2 {
		t.Errorf("%d files on the page, %d stored", n, h.storedFiles())
	}
}

func TestImportingAgainBringsInImagesAnEarlierImportLeftOut(t *testing.T) {
	h := newHarness(t)
	const dep = "raw:imports/acme/engineering/deploying-the-whole-story"
	// Exported without its files, as Notion offers to.
	bare := h.importArchive(zipFixtureEdited(t, "notion", map[string][]byte{
		deployingFiles + "architecture.png": nil,
	}), "imports/acme")
	if !strings.Contains(h.doc(dep).Content, "*[image: architecture.png]*") {
		t.Fatalf("without the image:\n%s", h.doc(dep).Content)
	}
	found := false
	for _, s := range bare.Report.Skipped {
		found = found || (strings.HasSuffix(s.Path, "architecture.png") && strings.Contains(s.Reason, "does not include"))
	}
	if !found || h.storedFiles() != 0 {
		t.Errorf("skipped %+v, %d stored", bare.Report.Skipped, h.storedFiles())
	}

	full := h.importArchive(zipFixture(t, "notion", nil), "imports/acme")
	page := h.doc(dep)
	if full.Report.Updated != 1 || page.Version != 2 ||
		!strings.Contains(page.Content, "![architecture.png](deploying-the-whole-story.files/architecture.png)") {
		t.Errorf("updated %d, v%d:\n%s", full.Report.Updated, page.Version, page.Content)
	}
	if _, err := h.fileBytes(h.actor, "raw/imports/acme/engineering/deploying-the-whole-story.files/architecture.png"); err != nil {
		t.Errorf("image: %v", err)
	}
}
