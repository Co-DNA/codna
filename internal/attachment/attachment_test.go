package attachment_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st      *store.Store
	docs    *document.Service
	authSvc *auth.Service
	share   *sharing.Service
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "attachment")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping attachment tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	docs = document.New(s)
	authSvc = auth.New(s)
	share = sharing.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

// setup resets the database and gives a service over a fresh storage root.
func setup(t *testing.T, opts ...attachment.Option) (*attachment.Service, string) {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	root := t.TempDir()
	blobs, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	return attachment.New(st, blobs, docs, opts...), root
}

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := authSvc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func page(t *testing.T, a domain.Actor, path, title, content string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{Space: domain.SpaceWiki, Path: path, Title: title, Content: content})
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	return d
}

func shareWith(t *testing.T, owner domain.Actor, doc document.Document, to domain.Actor, perm domain.Permission) {
	t.Helper()
	if _, err := share.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{doc.ID.String()}, Recipient: to.Email, Permission: perm,
	}); err != nil {
		t.Fatalf("share: %v", err)
	}
}

// pngOf is a small real PNG, different for each shade.
func pngOf(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 4, 3))
	for i := range img.Pix {
		img.Pix[i] = shade
	}
	img.Set(0, 0, color.Gray{Y: shade + 1})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var pdf = []byte("%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\ntrailer << /Root 1 0 R >>\n%%EOF\n")

func upload(t *testing.T, svc *attachment.Service, a domain.Actor, doc document.Document, name string, data []byte) attachment.Attachment {
	t.Helper()
	got, err := svc.Upload(ctx(), a, doc.ID.String(), name, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("upload %s: %v", name, err)
	}
	return got
}

func readAll(t *testing.T, svc *attachment.Service, a attachment.Attachment) []byte {
	t.Helper()
	rc, err := svc.Open(ctx(), a)
	if err != nil {
		t.Fatalf("open %s: %v", a.Path(), err)
	}
	defer rc.Close()
	data, _ := io.ReadAll(rc)
	return data
}

/* --------------------------------------------------------------- upload -- */

func TestUploadNamesAFileAfterWhatItIs(t *testing.T) {
	svc, root := setup(t)
	dana := person(t, "dana")
	doc := page(t, dana, "engineering", "Onboarding", "Hello.\n")

	shot := pngOf(t, 10)
	a := upload(t, svc, dana, doc, "Screenshot 2026-10-15 at 18.30.12.png", shot)
	if a.Name != "screenshot-2026-10-15-at-18-30-12.png" || a.MIMEType != "image/png" || !a.IsImage() {
		t.Errorf("got %+v", a)
	}
	if a.Href() != "onboarding.files/screenshot-2026-10-15-at-18-30-12.png" {
		t.Errorf("href %q", a.Href())
	}
	if a.Path() != "wiki/engineering/onboarding.files/screenshot-2026-10-15-at-18-30-12.png" {
		t.Errorf("path %q", a.Path())
	}
	if !bytes.Equal(readAll(t, svc, a), shot) {
		t.Error("the bytes read back differ")
	}

	// The extension is what the bytes are, whatever the name says.
	b := upload(t, svc, dana, doc, "contract.png", pdf)
	if b.Name != "contract.pdf" || b.MIMEType != "application/pdf" || b.IsImage() {
		t.Errorf("a PDF named .png: %+v", b)
	}

	// The same bytes again are the file already there.
	again := upload(t, svc, dana, doc, "copy.png", shot)
	if again.ID != a.ID {
		t.Errorf("the same screenshot was stored twice: %s and %s", a.Name, again.Name)
	}

	// Another file under a name in use gets a number.
	other := upload(t, svc, dana, doc, "Screenshot 2026-10-15 at 18.30.12.png", pngOf(t, 20))
	third := upload(t, svc, dana, doc, "Screenshot 2026-10-15 at 18.30.12.png", pngOf(t, 30))
	if other.Name != "screenshot-2026-10-15-at-18-30-12-2.png" || third.Name != "screenshot-2026-10-15-at-18-30-12-3.png" {
		t.Errorf("names %q and %q", other.Name, third.Name)
	}

	// The bytes are under files/ in the storage root, never under the name.
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 || entries[0].Name() != "files" {
		t.Errorf("storage root holds %v", entries)
	}
}

func TestUploadRefusesWhatAPageDoesNotHold(t *testing.T) {
	svc, _ := setup(t, attachment.WithMaxBytes(1<<10))
	dana := person(t, "dana")
	doc := page(t, dana, "", "Notes", "Hello.\n")

	cases := []struct {
		name, filename string
		data           []byte
		says           string
	}{
		{"svg", "logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "SVG"},
		{"svg without its extension", "logo.png", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`), "SVG"},
		{"html", "page.png", []byte(`<html><script>alert(1)</script></html>`), "text/html"},
		{"text", "notes.txt", []byte("just words"), "text/plain"},
		{"empty", "nothing.png", nil, "empty"},
		{"too large", "big.pdf", append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("x"), 2<<10)...), "larger"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := svc.Upload(ctx(), dana, doc.ID.String(), c.filename, bytes.NewReader(c.data))
			if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("got %v, want an invalid saying %q", err, c.says)
			}
		})
	}
}

func TestOnlyAnEditorAddsFiles(t *testing.T) {
	svc, _ := setup(t)
	dana, sam, lee := person(t, "dana"), person(t, "sam"), person(t, "lee")
	doc := page(t, dana, "", "Notes", "Hello.\n")
	shareWith(t, dana, doc, sam, domain.PermissionRead)

	// Someone who can read it is told no; someone who cannot is told nothing.
	if _, err := svc.Upload(ctx(), sam, doc.ID.String(), "x.png", bytes.NewReader(pngOf(t, 1))); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a reader: %v, want forbidden", err)
	}
	if _, err := svc.Upload(ctx(), lee, doc.ID.String(), "x.png", bytes.NewReader(pngOf(t, 1))); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a stranger: %v, want not found", err)
	}

	shareWith(t, dana, doc, sam, domain.PermissionWrite)
	upload(t, svc, sam, doc, "x.png", pngOf(t, 1))

	// Raw is evidence and is not edited, so nobody adds to it.
	raw := rawPage(t, dana, "scan")
	if _, err := svc.Upload(ctx(), dana, raw.ID.String(), "x.png", bytes.NewReader(pngOf(t, 1))); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("raw: %v, want forbidden", err)
	}
}

// rawPage files a raw document the way ingestion would.
func rawPage(t *testing.T, a domain.Actor, slug string) document.Document {
	t.Helper()
	id := domain.NewID()
	if _, err := st.Pool().Exec(ctx(), `
		INSERT INTO documents (id, space, path, slug, title, content, content_hash, created_by)
		VALUES ($1, 'raw', '2026/10', $2, $2, 'scanned', '\x00', $3)`, id, slug, a.ID); err != nil {
		t.Fatal(err)
	}
	d, err := docs.Get(ctx(), a, id.String())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

/* -------------------------------------------------------------- reading -- */

// Whoever can read the page can open its files, and nobody else learns that
// either exists.
func TestAFileHasItsPagesPermission(t *testing.T) {
	svc, _ := setup(t)
	dana, sam := person(t, "dana"), person(t, "sam")
	doc := page(t, dana, "engineering", "Onboarding", "![d](onboarding.files/diagram.png)\n")
	a := upload(t, svc, dana, doc, "diagram.png", pngOf(t, 5))

	if got, err := svc.Find(ctx(), dana, a.Path()); err != nil || got.ID != a.ID {
		t.Fatalf("the owner: %+v, %v", got, err)
	}
	for _, p := range []string{a.Path(), "wiki/engineering/onboarding.files/missing.png", "wiki/nowhere.files/diagram.png", "not/a/file"} {
		if _, err := svc.Find(ctx(), sam, p); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("a stranger asking for %s: %v, want not found", p, err)
		}
	}

	shareWith(t, dana, doc, sam, domain.PermissionRead)
	if _, err := svc.Find(ctx(), sam, a.Path()); err != nil {
		t.Errorf("after sharing the page: %v", err)
	}
	files, err := svc.List(ctx(), sam, doc.ID.String())
	if err != nil || len(files) != 1 || files[0].Name != "diagram.png" {
		t.Errorf("list: %+v, %v", files, err)
	}
}

// Files go to the trash with their page and come back with it.
func TestFilesFollowTheirPageIntoTheTrash(t *testing.T) {
	svc, _ := setup(t)
	dana := person(t, "dana")
	doc := page(t, dana, "", "Notes", "Hello.\n")
	a := upload(t, svc, dana, doc, "x.png", pngOf(t, 5))

	if err := docs.Delete(ctx(), dana, doc.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Find(ctx(), dana, a.Path()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("in the trash: %v, want not found", err)
	}
	if _, err := svc.Upload(ctx(), dana, doc.ID.String(), "y.png", bytes.NewReader(pngOf(t, 6))); err == nil {
		t.Error("a file was added to a page in the trash")
	}
	if _, err := docs.Restore(ctx(), dana, doc.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Find(ctx(), dana, a.Path()); err != nil {
		t.Errorf("after restore: %v", err)
	}
}

// A link written before a page moved still reaches its file, through the
// address the page left -- until something else lives there.
func TestAFileIsFoundAtItsPagesOldAddress(t *testing.T) {
	svc, _ := setup(t)
	dana := person(t, "dana")
	doc := page(t, dana, "a", "Onboarding", "Hello.\n")
	a := upload(t, svc, dana, doc, "x.png", pngOf(t, 5))
	old := a.Path()

	moved, err := docs.Move(ctx(), dana, doc.ID.String(), domain.Address{Space: domain.SpaceWiki, Path: "b", Slug: "setup"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Find(ctx(), dana, old)
	if err != nil || got.ID != a.ID {
		t.Fatalf("by the old path: %+v, %v", got, err)
	}
	if got.Path() != "wiki/b/setup.files/x.png" {
		t.Errorf("reported at %s, not where its page is now", got.Path())
	}

	// A new page at the old address wins, as with links to pages.
	page(t, dana, "a", "Onboarding", "New.\n")
	if _, err := svc.Find(ctx(), dana, old); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("with a new page at the old address: %v, want not found", err)
	}
	if _, err := svc.FindIn(ctx(), dana, moved.ID.String(), "setup.files/x.png"); err != nil {
		t.Errorf("by its new href: %v", err)
	}
}

func TestFindInTakesANameOrAnHref(t *testing.T) {
	svc, _ := setup(t)
	dana := person(t, "dana")
	ops := page(t, dana, "ops", "Deploy", "Hello.\n")
	flow := upload(t, svc, dana, ops, "flow.png", pngOf(t, 5))
	doc := page(t, dana, "engineering", "Onboarding", "![flow](../ops/deploy.files/flow.png)\n")

	for _, file := range []string{"../ops/deploy.files/flow.png", "/wiki/ops/deploy.files/flow.png"} {
		got, err := svc.FindIn(ctx(), dana, doc.ID.String(), file)
		if err != nil || got.ID != flow.ID {
			t.Errorf("FindIn(%q) = %+v, %v", file, got, err)
		}
	}
	if got, err := svc.FindIn(ctx(), dana, ops.ID.String(), "flow.png"); err != nil || got.ID != flow.ID {
		t.Errorf("by name: %+v, %v", got, err)
	}
	if _, err := svc.FindIn(ctx(), dana, doc.ID.String(), "flow.png"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a name the page does not hold: %v", err)
	}
	if _, err := svc.FindIn(ctx(), dana, doc.ID.String(), "https://example.com/x.png"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a URL: %v", err)
	}
}

/* --------------------------------------------------------------- import -- */

func TestImportPutsBackWhatAnExportHeld(t *testing.T) {
	svc, _ := setup(t)
	dana := person(t, "dana")
	doc := page(t, dana, "", "Notes", "![d](notes.files/diagram.png)\n")

	a, outcome, err := svc.Import(ctx(), dana, doc.ID, "diagram.png", bytes.NewReader(pngOf(t, 5)))
	if err != nil || outcome != attachment.Added || a.Name != "diagram.png" {
		t.Fatalf("first: %+v %s %v", a, outcome, err)
	}
	_, outcome, err = svc.Import(ctx(), dana, doc.ID, "diagram.png", bytes.NewReader(pngOf(t, 5)))
	if err != nil || outcome != attachment.Unchanged {
		t.Errorf("again: %s %v", outcome, err)
	}
	// Files do not change.
	if _, _, err := svc.Import(ctx(), dana, doc.ID, "diagram.png", bytes.NewReader(pngOf(t, 9))); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("other bytes under the name: %v, want a conflict", err)
	}
	// A name the link could not reach as written.
	for _, name := range []string{"Diagram.png", "diagram.jpg", "../x.png", "my diagram.png"} {
		if _, _, err := svc.Import(ctx(), dana, doc.ID, name, bytes.NewReader(pngOf(t, 7))); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("Import(%q): %v, want invalid", name, err)
		}
	}

	// A raw page's owner restores its files; nobody else does.
	raw := rawPage(t, dana, "scan")
	if _, outcome, err := svc.Import(ctx(), dana, raw.ID, "page-1.pdf", bytes.NewReader(pdf)); err != nil || outcome != attachment.Added {
		t.Errorf("raw, by its owner: %s %v", outcome, err)
	}
	sam := person(t, "sam")
	shareWith(t, dana, raw, sam, domain.PermissionWrite)
	if _, _, err := svc.Import(ctx(), sam, raw.ID, "page-2.pdf", bytes.NewReader(pdf)); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("raw, by someone else: %v, want forbidden", err)
	}
}
