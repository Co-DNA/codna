package export_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/export"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st      *store.Store
	docs    *document.Service
	authSvc *auth.Service
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "export")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping export tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	docs = document.New(s)
	authSvc = auth.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

func newActor(t *testing.T, name string) domain.Actor {
	t.Helper()
	return newPerson(t, authSvc, name)
}

func newDoc(t *testing.T, a domain.Actor, space domain.Space, path, title, content string, tags ...string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: space, Path: path, Title: title, Content: content, Tags: tags,
	})
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	return d
}

func exportTo(t *testing.T, actor domain.Actor, opts export.Options) string {
	t.Helper()
	root := t.TempDir()
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}
	if _, err := export.New(st, docs, blobs).Export(ctx(), actor, root, opts); err != nil {
		t.Fatalf("export: %v", err)
	}
	return root
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

/* ----------------------------------------------------------------- shape -- */

// The tree has to work on its own. That is the entire reason links are stored
// as relative .md paths rather than as wikilinks or codna:// URIs.
func TestTheExportedTreeWorksWithoutCodna(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	newDoc(t, dana, domain.SpaceWiki, "engineering/onboarding", "Laptop Setup",
		"# Laptop Setup\n\nAsk IT first.\n")
	newDoc(t, dana, domain.SpaceWiki, "engineering", "Onboarding",
		"# Onboarding\n\nStart with [laptop setup](./onboarding/laptop-setup.md).\n")

	root := exportTo(t, dana, export.Options{})

	// An address becomes the path a reader would guess.
	body := read(t, root, "wiki/engineering/onboarding.md")
	if !strings.Contains(body, "](./onboarding/laptop-setup.md)") {
		t.Errorf("the link was rewritten or lost:\n%s", body)
	}

	// And the file it points at is actually there, relative to it.
	target := filepath.Join(root, "wiki/engineering/onboarding", "laptop-setup.md")
	if _, err := os.Stat(target); err != nil {
		t.Errorf("the link target does not exist at the path the link uses: %v", err)
	}
}

func TestFrontmatterCarriesWhatCodnaKnowsAndWhatItDoesNot(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	d, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Laptop Setup", Content: "# Laptop Setup\n",
		Tags: []string{"it", "onboarding"},
		// Someone else's key. A knowledge base that quietly drops metadata it
		// does not recognise is not one people trust with their files.
		FrontmatterExtra: map[string]any{"confluence_id": "12345", "reviewed_by": "dana"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	body := read(t, exportTo(t, dana, export.Options{}), "wiki/laptop-setup.md")

	for _, want := range []string{
		"id: " + d.ID.String(),
		"title: Laptop Setup",
		"space: wiki",
		"slug: laptop-setup",
		"confluence_id",
		"reviewed_by",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
}

// A wiki page's check is written as checked: (docs/adr/0056), and never read
// back: it is a person's word in the instance that kept it. An author's own
// checked: true is kept like any other key.
func TestACheckIsExportedAndNotReadBack(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	d := newDoc(t, dana, domain.SpaceWiki, "ops", "Deploy", "# Deploy\n\nRun it.\n")
	plain, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Checklist", Content: "# Checklist\n",
		FrontmatterExtra: map[string]any{"checked": true},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := check.New(st, docs).Mark(ctx(), dana, d.ID.String(), check.Input{State: check.Checked, Until: "30d"}); err != nil {
		t.Fatalf("check: %v", err)
	}

	root := exportTo(t, dana, export.Options{})
	body := read(t, root, "wiki/ops/deploy.md")
	for _, want := range []string{"checked:", "state: checked", "by: dana@", "until: ", "version: 1"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if own := read(t, root, "wiki/ops/checklist.md"); !strings.Contains(own, "checked: true") {
		t.Errorf("the author's own checked: was not kept:\n%s", own)
	}

	// Saved with the exported block at its top, the page drops the check.
	saved, err := docs.Update(ctx(), dana, d.ID.String(), document.UpdateInput{Content: &body})
	if err != nil {
		t.Fatalf("save the exported file: %v", err)
	}
	if _, ok := saved.FrontmatterExtra["checked"]; ok {
		t.Errorf("an exported check was read back as frontmatter: %v", saved.FrontmatterExtra)
	}
	again, err := docs.Get(ctx(), dana, plain.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if again.FrontmatterExtra["checked"] != true {
		t.Errorf("the author's own checked: was lost: %v", again.FrontmatterExtra)
	}
}

// Access control is a property of the deployment, not of a file. A tree that
// carried ACLs would imply the tree enforces them, and it cannot: anyone with
// the directory has everything in it.
func TestNoAccessControlLeaksIntoTheTree(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newDoc(t, dana, domain.SpaceWiki, "", "Laptop Setup", "# Laptop Setup\n")

	body := read(t, exportTo(t, dana, export.Options{}), "wiki/laptop-setup.md")
	for _, forbidden := range []string{"acl_read", "acl", "principal", "grant", "permission"} {
		if strings.Contains(strings.ToLower(body), forbidden) {
			t.Errorf("%q appears in an exported file:\n%s", forbidden, body)
		}
	}
}

/* ----------------------------------------------------------------- scope -- */

// An export contains exactly what the exporting actor can read. A member's
// export is their slice, and the manifest has to say so — an export that
// silently omitted documents would be mistaken for a complete backup, and the
// moment that matters is the moment nobody can check.
func TestAnExportContainsOnlyWhatTheActorCanRead(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")

	newDoc(t, dana, domain.SpaceWiki, "", "Dana's Notes", "# Dana's Notes\n")
	newDoc(t, sam, domain.SpaceWiki, "", "Sam's Notes", "# Sam's Notes\n")

	danaRoot := exportTo(t, dana, export.Options{})
	if _, err := os.Stat(filepath.Join(danaRoot, "wiki/danas-notes.md")); err != nil {
		t.Errorf("dana's own document is missing from her export: %v", err)
	}
	if _, err := os.Stat(filepath.Join(danaRoot, "wiki/sams-notes.md")); err == nil {
		t.Error("dana's export contains a document she cannot read")
	}

	var manifest export.Manifest
	if err := json.Unmarshal([]byte(read(t, danaRoot, export.ManifestName)), &manifest); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if manifest.Scope.Complete {
		t.Error("a person's export claims to be complete")
	}
	if manifest.ExportedBy != dana.Email {
		t.Errorf("exported_by = %q", manifest.ExportedBy)
	}
	if manifest.Counts.Documents != 1 {
		t.Errorf("counts.documents = %d, want 1", manifest.Counts.Documents)
	}

	// The complete export is the host's: `codna export --all`.
	allRoot := exportTo(t, domain.Management(domain.AuthCLI, uuid.Nil), export.Options{All: true})
	var allManifest export.Manifest
	if err := json.Unmarshal([]byte(read(t, allRoot, export.ManifestName)), &allManifest); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if !allManifest.Scope.Complete {
		t.Error("an export of everything does not report itself complete")
	}
	if allManifest.Counts.Documents != 2 {
		t.Errorf("an export of everything has %d documents, want 2", allManifest.Counts.Documents)
	}
}

// Nobody exports everything but the host. A management token -- which is what
// the API would hand an export request from a console -- is refused, and a
// person asking for All gets an error, never a quietly complete archive.
func TestOnlyTheHostExportsEverything(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newDoc(t, dana, domain.SpaceWiki, "", "Dana's Notes", "# Dana's Notes\n")

	for _, a := range []domain.Actor{dana, domain.Management(domain.AuthToken, uuid.New())} {
		if _, err := export.New(st, docs, nil).Export(ctx(), a, t.TempDir(), export.Options{All: true}); err == nil {
			t.Errorf("%s via %s exported everything", a.Kind, a.Via)
		}
	}
}

func TestTombstonesAreExcludedUnlessAskedFor(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doomed := newDoc(t, dana, domain.SpaceWiki, "", "Old Plan", "# Old Plan\n")
	if err := docs.Delete(ctx(), dana, doomed.ID.String()); err != nil {
		t.Fatalf("delete: %v", err)
	}

	root := exportTo(t, dana, export.Options{})
	if _, err := os.Stat(filepath.Join(root, "wiki/old-plan.md")); err == nil {
		t.Error("a deleted document was exported without being asked for")
	}

	withDeleted := exportTo(t, dana, export.Options{IncludeDeleted: true})
	if _, err := os.Stat(filepath.Join(withDeleted, "wiki/old-plan.md")); err != nil {
		t.Errorf("--include-deleted did not include the tombstone: %v", err)
	}
}

// The trash exports with its history, to whoever could restore it, which is
// whom the trash shows it to. Asking for both used to fail the whole export
// as soon as one deleted document was in it.
func TestTheTrashExportsWithItsHistory(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	stranger := newActor(t, "stranger")
	doomed := newDoc(t, dana, domain.SpaceWiki, "", "Old Plan", "# Old Plan\n")
	if err := docs.Delete(ctx(), dana, doomed.ID.String()); err != nil {
		t.Fatalf("delete: %v", err)
	}

	root := exportTo(t, dana, export.Options{IncludeDeleted: true, WithHistory: true})
	if _, err := os.Stat(filepath.Join(root, "wiki/old-plan.md")); err != nil {
		t.Errorf("the deleted document is missing: %v", err)
	}
	dir := filepath.Join(root, filepath.FromSlash(export.HistoryDir), doomed.ID.String())
	if entries, err := os.ReadDir(dir); err != nil || len(entries) < 2 {
		t.Errorf("its history = %d snapshots (%v), want its creation and its deletion", len(entries), err)
	}

	theirs := exportTo(t, stranger, export.Options{IncludeDeleted: true, WithHistory: true})
	if _, err := os.Stat(filepath.Join(theirs, "wiki/old-plan.md")); err == nil {
		t.Error("someone who could not restore it exported it")
	}
}

func TestHistoryIsExportedAsSnapshots(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	d := newDoc(t, dana, domain.SpaceWiki, "", "Laptop Setup", "# Laptop Setup\n\nFirst.\n")

	second := "# Laptop Setup\n\nSecond.\n"
	if _, err := docs.Update(ctx(), dana, d.ID.String(), document.UpdateInput{
		Content: &second, ChangeSummary: "revised",
	}); err != nil {
		t.Fatalf("update: %v", err)
	}

	root := exportTo(t, dana, export.Options{WithHistory: true})
	dir := filepath.Join(root, filepath.FromSlash(export.HistoryDir), d.ID.String())
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read history: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("%d snapshots, want 2", len(entries))
	}

	// Zero-padded and change-kind named, so `ls` sorts them in order and a
	// reader can see what each change was without opening it.
	if entries[0].Name() != "0001-create.md" {
		t.Errorf("first snapshot = %q", entries[0].Name())
	}
	first, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), "First.") {
		t.Errorf("the first snapshot does not hold the original body:\n%s", first)
	}
}

/* ------------------------------------------------------------ round trip -- */

// The case that matters: a deployment is gone and all that is left is the
// directory. Everything has to come back, raw included.
func TestAnExportRestoresIntoAnEmptyDeployment(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	newDoc(t, dana, domain.SpaceWiki, "engineering", "Onboarding",
		"# Onboarding\n\nSee [the handbook](../../raw/2026/09/handbook.md).\n", "onboarding")
	rawDoc := restoreRawFixture(t, dana, "2026/09", "handbook", "Employee Handbook")

	root := exportTo(t, dana, export.Options{})

	// Wipe everything and restore from the tree alone.
	reset(t)
	restored := newActor(t, "dana")
	result, err := export.NewImporter(st, docs).Import(ctx(), restored, root, export.ImportOptions{})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(result.Skipped) > 0 {
		t.Errorf("files were skipped on restore: %+v", result.Skipped)
	}
	if len(result.Created) != 2 {
		t.Fatalf("restored %d documents, want 2: %+v", len(result.Created), result)
	}

	back, err := docs.Get(ctx(), restored, "wiki:engineering/onboarding")
	if err != nil {
		t.Fatalf("the wiki document did not come back: %v", err)
	}
	if !strings.Contains(back.Content, "../../raw/2026/09/handbook.md") {
		t.Errorf("the link did not survive:\n%s", back.Content)
	}

	// Raw comes back too. Without it an export is not a backup: everything in
	// wiki cites evidence that would no longer exist.
	if _, err := docs.Get(ctx(), restored, "raw:2026/09/handbook"); err != nil {
		t.Errorf("raw was not restored: %v", err)
	}
	_ = rawDoc
}

// Re-importing an export must not rewrite the record of what was received.
func TestReimportingLeavesRawAlone(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newDoc(t, dana, domain.SpaceWiki, "", "Notes", "# Notes\n")
	restoreRawFixture(t, dana, "2026/09", "handbook", "Employee Handbook")

	root := exportTo(t, dana, export.Options{})

	result, err := export.NewImporter(st, docs).Import(ctx(), dana, root, export.ImportOptions{})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(result.Created) != 0 {
		t.Errorf("re-importing created %d documents: %+v", len(result.Created), result.Created)
	}
	if len(result.Unchanged) != 1 {
		t.Errorf("unchanged = %+v, want the one raw document", result.Unchanged)
	}
	if len(result.Skipped) != 0 {
		// Reported as unchanged rather than skipped-with-an-error: a clean
		// round trip should not read as a page of failures.
		t.Errorf("re-importing reported errors: %+v", result.Skipped)
	}
}

// A vault has no frontmatter and no space directories. It still has to import.
func TestAMarkdownDirectoryWithNoFrontmatterImports(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "projects"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vault, "projects", "codna.md"),
		[]byte("# Codna\n\nA knowledge base.\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	importer := export.NewImporter(st, docs)

	// Without a space it cannot tell where the file belongs, and says so
	// rather than guessing.
	result, err := importer.Import(ctx(), dana, vault, export.ImportOptions{})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(result.Skipped) != 1 {
		t.Fatalf("expected the file to be skipped for want of a space: %+v", result)
	}
	if !strings.Contains(result.Skipped[0].Reason, "--space") {
		t.Errorf("the reason does not say how to fix it: %q", result.Skipped[0].Reason)
	}

	result, err = importer.Import(ctx(), dana, vault, export.ImportOptions{
		DefaultSpace: domain.SpaceWiki,
	})
	if err != nil {
		t.Fatalf("import with a space: %v", err)
	}
	if len(result.Created) != 1 {
		t.Fatalf("created = %+v", result.Created)
	}

	doc, err := docs.Get(ctx(), dana, "wiki:projects/codna")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	// The title comes from the first heading, since nothing else supplies one.
	if doc.Title != "Codna" {
		t.Errorf("title = %q", doc.Title)
	}
}

func TestADryRunWritesNothing(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newDoc(t, dana, domain.SpaceWiki, "", "Notes", "# Notes\n")
	root := exportTo(t, dana, export.Options{})

	reset(t)
	fresh := newActor(t, "dana")

	result, err := export.NewImporter(st, docs).Import(ctx(), fresh, root, export.ImportOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(result.Created) != 1 {
		t.Errorf("the dry run reported %d creations, want 1", len(result.Created))
	}
	if _, err := docs.Get(ctx(), fresh, "wiki:notes"); err == nil {
		t.Error("a dry run created a document")
	}
}

// restoreRawFixture puts a document in raw without going through ingestion.
//
// document.Service refuses to create there -- nobody hand-writes evidence --
// so a test that needs raw content uses the same restore path the importer
// does. Exercising that path is also the point: it is how a rebuilt
// deployment gets its raw space back.
func restoreRawFixture(t *testing.T, actor domain.Actor, path, slug, title string) string {
	t.Helper()

	dir := t.TempDir()
	body := "---\ntitle: " + title + "\nspace: raw\n---\n\n# " + title + "\n\nThe original text.\n"
	target := filepath.Join(dir, "raw", filepath.FromSlash(path))
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, slug+".md"), []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}

	if _, err := export.NewImporter(st, docs).Import(ctx(), actor, dir, export.ImportOptions{}); err != nil {
		t.Fatalf("seed raw: %v", err)
	}
	return "raw:" + path + "/" + slug
}

// newPerson adds someone the way management does, and returns them as an
// actor with their groups -- Everyone included -- as they would sign in.
func newPerson(t *testing.T, svc *auth.Service, name string) domain.Actor {
	t.Helper()
	u, err := svc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := svc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return a
}

/* ---------------------------------------------------------------- files -- */

// A page's images go into <slug>.files/ beside it, where its own links point,
// and come back with it from the tree alone (docs/adr/0015).
func TestAPagesFilesRoundTripBesideIt(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := attachment.New(st, blobs, docs)

	page := newDoc(t, dana, domain.SpaceWiki, "engineering", "Onboarding",
		"![The pipeline](onboarding.files/pipeline.png)\n\nThe [contract](onboarding.files/contract.pdf).\n")
	shot := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), make([]byte, 24)...)
	contract := []byte("%PDF-1.4\nsigned\n%%EOF\n")
	for name, data := range map[string][]byte{"pipeline.png": shot, "contract.pdf": contract} {
		if _, err := files.Upload(ctx(), dana, page.ID.String(), name, bytes.NewReader(data)); err != nil {
			t.Fatalf("upload %s: %v", name, err)
		}
	}

	root := t.TempDir()
	result, err := export.New(st, docs, blobs).Export(ctx(), dana, root, export.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Files != 2 {
		t.Errorf("exported %d files, want 2", result.Files)
	}
	if got := read(t, root, "wiki/engineering/onboarding.files/pipeline.png"); got != string(shot) {
		t.Error("the image is not beside its page, byte for byte")
	}
	manifest := read(t, root, export.ManifestName)
	if !strings.Contains(manifest, `"wiki/engineering/onboarding.files/contract.pdf"`) || !strings.Contains(manifest, `"files": 2`) {
		t.Errorf("the manifest does not list the files:\n%s", manifest)
	}

	// Someone who cannot read the page gets neither it nor its files.
	other := t.TempDir()
	if _, err := export.New(st, docs, blobs).Export(ctx(), sam, other, export.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(other, "wiki/engineering/onboarding.files")); !os.IsNotExist(err) {
		t.Errorf("another person's export holds the files: %v", err)
	}

	// From the tree alone into an empty deployment, and the page's links
	// reach its files again.
	reset(t)
	restored := newActor(t, "dana")
	fresh, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files = attachment.New(st, fresh, docs)
	importer := export.NewImporter(st, docs, export.WithFiles(files))
	imported, err := importer.Import(ctx(), restored, root, export.ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(imported.Skipped) > 0 || len(imported.Files) != 2 {
		t.Fatalf("files %v, skipped %+v", imported.Files, imported.Skipped)
	}
	back, err := files.Find(ctx(), restored, "wiki/engineering/onboarding.files/pipeline.png")
	if err != nil {
		t.Fatalf("the image did not come back: %v", err)
	}
	rc, err := files.Open(ctx(), back)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(data, shot) {
		t.Error("the image came back different")
	}

	// What macOS leaves beside copied files is neither a page nor a file.
	for _, junk := range []string{"wiki/engineering/._onboarding.md", "wiki/engineering/onboarding.files/._pipeline.png"} {
		if err := os.WriteFile(filepath.Join(root, junk), []byte("\x00\x05\x16\x07"), 0o640); err != nil {
			t.Fatal(err)
		}
	}

	// Again: nothing new. And a file whose bytes changed in the tree is
	// reported, not swapped in.
	again, err := importer.Import(ctx(), restored, root, export.ImportOptions{})
	if err != nil || len(again.Files) != 0 || len(again.Skipped) != 0 {
		t.Errorf("re-import: files %v, skipped %+v, %v", again.Files, again.Skipped, err)
	}
	if err := os.WriteFile(filepath.Join(root, "wiki/engineering/onboarding.files/contract.pdf"), []byte("%PDF-1.4\nforged\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	changed, err := importer.Import(ctx(), restored, root, export.ImportOptions{})
	if err != nil || len(changed.Skipped) != 1 || !strings.Contains(changed.Skipped[0].Reason, "files do not change") {
		t.Errorf("a changed file: skipped %+v, %v", changed.Skipped, err)
	}
}
