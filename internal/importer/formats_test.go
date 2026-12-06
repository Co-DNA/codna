package importer

import (
	"archive/zip"
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/domain"
)

// zipFixture zips a fixture folder the way the export tool hands it over,
// adding extra files by name. The folder's own name is the archive's root.
func zipFixture(t *testing.T, dir string, extra map[string][]byte) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "export.zip")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	if dir != "" {
		err = walkFiles(filepath.Join("testdata", dir), func(rel string, data []byte) {
			w, err := zw.Create(rel)
			if err == nil {
				_, err = w.Write(data)
			}
			if err != nil {
				t.Fatal(err)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	names := make([]string, 0, len(extra))
	for name := range extra {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(extra[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

// walkFiles hands over every file under root, by its slash-separated path
// beneath root, in order.
func walkFiles(root string, each func(rel string, data []byte)) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		each(filepath.ToSlash(rel), data)
		return nil
	})
}

// dryPage is one page as an import would file it.
type dryPage struct {
	title, body, path string
	meta              map[string]any
	// files are the files it would bring with it, by name.
	files map[string]string
}

// dryRun reads an archive the way an import does, filing nothing: what each
// page would be, at which address, and the report.
func dryRun(t *testing.T, archive, folder string) (map[string]dryPage, *Report, Format) {
	t.Helper()
	return dryRunWith(t, archive, folder, attachment.New(nil, nil, nil))
}

// dryRunWith is dryRun under the page-file rules files sets. Checking a
// file's bytes needs no database, and a page new to the import holds nothing
// to look up.
func dryRunWith(t *testing.T, archive, folder string, files *attachment.Service) (map[string]dryPage, *Report, Format) {
	t.Helper()
	a, err := OpenArchive(archive, DefaultLimits, t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(a.Close)

	format := Detect(a)
	r := &Report{}
	root, err := format.Build(a, r)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	all := plan(root, domain.SpaceRaw, folder, nil, map[string]uuid.UUID{})
	l := newLinker(format, a, all, nil)
	out := map[string]dryPage{}
	for _, p := range all {
		pf := &pageFiles{page: p.Address, files: files, archive: a}
		title, body, meta, err := readPage(context.Background(), a, format, l, p, r, pf)
		if err != nil {
			continue
		}
		dry := dryPage{title: title, body: body, meta: meta, path: p.Entry.Path, files: map[string]string{}}
		for _, f := range pf.added {
			data, err := f.Read()
			if err != nil {
				t.Fatalf("read %s: %v", f.Name, err)
			}
			dry.files[f.Name] = string(data)
		}
		pf.written(r)
		out[p.Address.String()] = dry
	}
	l.reportUnkept(r)
	return out, r, format
}

func addresses(pages map[string]dryPage) []string {
	out := make([]string, 0, len(pages))
	for a := range pages {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

func mustPage(t *testing.T, pages map[string]dryPage, address string) dryPage {
	t.Helper()
	p, ok := pages[address]
	if !ok {
		t.Fatalf("no page at %s; have %v", address, addresses(pages))
	}
	return p
}

func assertContains(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("body lacks %q:\n%s", w, body)
		}
	}
}

func assertLacks(t *testing.T, body string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(body, w) {
			t.Errorf("body still has %q:\n%s", w, body)
		}
	}
}

// assertLinksResolve checks that every relative link a page now holds names
// a page of the import, the way CoDNA's link graph will read it.
func assertLinksResolve(t *testing.T, pages map[string]dryPage, address string) {
	t.Helper()
	from, err := domain.ParseAddress(address)
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range extractHrefs(pages[address].body) {
		// Only what the import wrote: a link still as the export had it
		// sits in code, where nothing is rewritten.
		if !strings.HasPrefix(link, "./") && !strings.HasPrefix(link, "../") {
			continue
		}
		target, err := domain.ResolveHref(from, link)
		if err != nil {
			continue // not a link to a document
		}
		if _, ok := pages[target.String()]; !ok {
			t.Errorf("%s links to %s (%s), which no page holds", address, link, target)
		}
	}
}

func extractHrefs(body string) []string {
	var out []string
	for _, part := range strings.Split(body, "](")[1:] {
		end := strings.IndexAny(part, ") ")
		if end > 0 {
			out = append(out, part[:end])
		}
	}
	return out
}

func issuePaths(issues []Issue) []string {
	var out []string
	for _, i := range issues {
		out = append(out, i.Path)
	}
	sort.Strings(out)
	return out
}

// notionDeploying is the Notion fixture's folder of files for its page
// "Deploying: the whole story".
const notionDeploying = "testdata/notion/Export-7c9a2b1e-0000-4000-8000-123456789abc/Acme Wiki 0a1b2c3d4e5f60718293a4b5c6d7e8f9/" +
	"Engineering 1b2c3d4e5f60718293a4b5c6d7e8f90a/Deploying the whole story 2c3d4e5f60718293a4b5c6d7e8f90a1b"

func TestNotionExport(t *testing.T) {
	pages, r, format := dryRun(t, zipFixture(t, "notion", nil), "imports/acme-wiki")
	if format.Name() != "notion" {
		t.Fatalf("read as %s", format.Name())
	}

	// The tree is the export's, the ids are gone from every name, and the
	// workspace's one top page introduces the folder.
	want := []string{
		"raw:imports/acme-wiki/engineering",
		"raw:imports/acme-wiki/engineering/deploying-the-whole-story",
		"raw:imports/acme-wiki/engineering/deploying-the-whole-story/incident-review",
		"raw:imports/acme-wiki/index",
		"raw:imports/acme-wiki/meetings",
		"raw:imports/acme-wiki/meetings/kickoff",
		"raw:imports/acme-wiki/untitled",
	}
	if got := addresses(pages); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("addresses:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	home := mustPage(t, pages, "raw:imports/acme-wiki/index")
	if home.title != "Acme Wiki" {
		t.Errorf("home title %q", home.title)
	}
	assertContains(t, home.body,
		"[Engineering](./engineering.md)",
		"[Meetings](./meetings.md)",
		// The web is left alone, a notion.so link to a page outside the
		// export included: it still works for whoever can open Notion.
		"[the old intranet](https://intranet.acme.example/home)",
		"(https://www.notion.so/acme/Old-Roadmap-9f8e7d6c5b4a39281706f5e4d3c2b1a0)")

	eng := mustPage(t, pages, "raw:imports/acme-wiki/engineering")
	assertContains(t, eng.body,
		"[deploy](./engineering/deploying-the-whole-story.md#rollback)",
		"[wiki home](./index.md)",
		// A link pasted from the browser names the page by its id.
		"[Kickoff notes](./meetings/kickoff.md)",
		// Code is not touched.
		"not a link: [deploy](Engineering%201b2c3d4e5f60718293a4b5c6d7e8f90a/",
		// A page the export does not hold keeps its words.
		"A page deleted before the export: Old process")
	assertLacks(t, eng.body, "[Old process]")
	assertLinksResolve(t, pages, "raw:imports/acme-wiki/engineering")

	// The heading keeps what the file name could not: the colon.
	dep := mustPage(t, pages, "raw:imports/acme-wiki/engineering/deploying-the-whole-story")
	if dep.title != "Deploying: the whole story" {
		t.Errorf("deploying title %q", dep.title)
	}
	assertContains(t, dep.body,
		// The image is the page's own now, beside it; so is a link to it,
		// and both name one file.
		"![architecture.png](deploying-the-whole-story.files/architecture.png)",
		"looks like [the diagram](deploying-the-whole-story.files/architecture.png) again",
		"The runbook has the steps",
		"[incident review](./deploying-the-whole-story/incident-review.md)",
		// What a page cannot hold is a note of its name; the web still
		// shows what it shows.
		"*[image: flow.svg]*",
		"![Status board](https://status.acme.example/board.png)")
	assertLinksResolve(t, pages, "raw:imports/acme-wiki/engineering/deploying-the-whole-story")
	png, _ := os.ReadFile(notionDeploying + "/architecture.png")
	if len(dep.files) != 1 || dep.files["architecture.png"] != string(png) {
		t.Errorf("files: %d %v", len(dep.files), mapKeys(dep.files))
	}
	if r.Files != 1 {
		t.Errorf("%d files kept", r.Files)
	}

	kickoff := mustPage(t, pages, "raw:imports/acme-wiki/meetings/kickoff")
	assertContains(t, kickoff.body, "[Engineering](../engineering.md)")
	assertLinksResolve(t, pages, "raw:imports/acme-wiki/meetings/kickoff")

	// The database is its whole table, not the view.
	meetings := mustPage(t, pages, "raw:imports/acme-wiki/meetings")
	assertContains(t, meetings.body, "Attendees", "Ana, Beka")

	if len(r.Unresolved) != 1 || r.Unresolved[0].Text != "Old process" {
		t.Errorf("unresolved: %+v", r.Unresolved)
	}
	// Everything no page kept is listed, with why and where.
	reasons := map[string]string{}
	for _, s := range r.Skipped {
		reasons[path.Base(s.Path)] = s.Reason
		if s.Page != "raw:imports/acme-wiki/engineering/deploying-the-whole-story" {
			t.Errorf("%s: used by %q", s.Path, s.Page)
		}
	}
	if len(reasons) != 3 || !strings.Contains(reasons["flow.svg"], "SVG") ||
		!strings.Contains(reasons["runbook.xlsx"], ".xlsx file") ||
		!strings.Contains(reasons["board.png"], "on the web") {
		t.Errorf("skipped: %+v", r.Skipped)
	}
	if len(r.Ignored) != 1 || !strings.HasSuffix(r.Ignored[0].Path, "Meetings 3d4e5f60718293a4b5c6d7e8f90a1b2c.csv") {
		t.Errorf("ignored: %+v", r.Ignored)
	}
}

func TestNotionExportInParts(t *testing.T) {
	// A large Notion export arrives as parts zipped into one download.
	part := zipFixture(t, "notion", nil)
	data, err := os.ReadFile(part)
	if err != nil {
		t.Fatal(err)
	}
	outer := zipFixture(t, "", map[string][]byte{"Export-7c9a2b1e-Part-1.zip": data})
	pages, _, format := dryRun(t, outer, "imports/acme-wiki")
	if format.Name() != "notion" || len(pages) != 7 {
		t.Fatalf("read as %s with %d pages", format.Name(), len(pages))
	}
}

func TestConfluenceExport(t *testing.T) {
	pages, r, format := dryRun(t, zipFixture(t, "confluence", nil), "imports/engineering")
	if format.Name() != "confluence" {
		t.Fatalf("read as %s", format.Name())
	}
	want := []string{
		"raw:imports/engineering/deploying",
		"raw:imports/engineering/deploying/checklist",
		"raw:imports/engineering/deploying/rollback",
		"raw:imports/engineering/index",
	}
	if got := addresses(pages); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("addresses:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// The space's name is gone from the title, and Confluence's own header,
	// breadcrumbs and footer from the page.
	dep := mustPage(t, pages, "raw:imports/engineering/deploying")
	if dep.title != "Deploying" {
		t.Errorf("title %q", dep.title)
	}
	assertLacks(t, dep.body, "Document generated by Confluence", "Engineering : Deploying", "Attachments:")
	assertContains(t, dep.body,
		"[Rollback](./deploying/rollback.md)",
		// By title, and by id in a link to the site.
		"[the rollback page by title](./deploying/rollback.md)",
		"[home](./index.md)",
		// An attachment a converter reads is a page, called by its name.
		"[checklist.txt](./deploying/checklist.md)",
		// An attachment is filed under a number; the page keeps it under
		// the name it had.
		"![](deploying.files/pipeline.png)",
		// Another space is somewhere else, and stays a link to it.
		"[pager page](https://acme.atlassian.net/wiki/spaces/OPS/pages/99999/Pager)",
		"the old process was archived")
	assertLinksResolve(t, pages, "raw:imports/engineering/deploying")

	rollback := mustPage(t, pages, "raw:imports/engineering/deploying/rollback")
	assertContains(t, rollback.body, "[Deploying](../deploying.md#Deploying-Steps)", "kubectl rollout undo")
	assertLinksResolve(t, pages, "raw:imports/engineering/deploying/rollback")

	// An emoticon is Confluence's own picture: it leaves its words, and is
	// not reported as something lost.
	home := mustPage(t, pages, "raw:imports/engineering/index")
	if home.title != "Engineering Home" {
		t.Errorf("home title %q", home.title)
	}
	assertContains(t, home.body, "(smile)", "[Deploying](./deploying.md)")
	assertLacks(t, home.body, "smile.svg")

	checklist := mustPage(t, pages, "raw:imports/engineering/deploying/checklist")
	if checklist.title != "checklist" {
		t.Errorf("checklist title %q", checklist.title)
	}

	if len(r.Unresolved) != 1 || r.Unresolved[0].Href != "Old-Process_70000.html" {
		t.Errorf("unresolved: %+v", r.Unresolved)
	}
	png, _ := os.ReadFile("testdata/confluence/ENG/attachments/65540/65545.png")
	if len(dep.files) != 1 || dep.files["pipeline.png"] != string(png) {
		t.Errorf("deploying's files: %v", mapKeys(dep.files))
	}
	if len(r.Skipped) != 1 || r.Skipped[0].Name != "capacity.xlsx" {
		t.Errorf("skipped: %+v", r.Skipped)
	}
	var ignored []string
	for _, i := range r.Ignored {
		ignored = append(ignored, i.Path)
	}
	sort.Strings(ignored)
	if strings.Join(ignored, ",") != "images/,index.html,styles/" {
		t.Errorf("ignored: %v", ignored)
	}
}

func TestObsidianVault(t *testing.T) {
	pages, r, format := dryRun(t, zipFixture(t, "obsidian", map[string][]byte{
		"__MACOSX/Field Notes/._Home.md": []byte("resource fork"),
	}), "imports/field-notes")
	if format.Name() != "markdown" {
		t.Fatalf("read as %s", format.Name())
	}
	want := []string{
		"raw:imports/field-notes/home",
		"raw:imports/field-notes/projects",
		"raw:imports/field-notes/projects/alpha",
		"raw:imports/field-notes/projects/beta",
	}
	if got := addresses(pages); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("addresses:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// A note is called by its file name, not its first heading.
	home := mustPage(t, pages, "raw:imports/field-notes/home")
	if home.title != "Home" {
		t.Errorf("title %q", home.title)
	}
	assertContains(t, home.body,
		"[Alpha](./projects/alpha.md)",
		"[the beta project](./projects/beta.md)",
		"[Alpha › Open questions](./projects/alpha.md#open-questions)",
		// An embed sized with |320 is the picture, captioned by its name.
		"![diagram.png](home.files/diagram.png)",
		"Gamma was never written",
		"`[[Alpha]]`",
		"[Beta](./projects/beta.md)")
	assertLinksResolve(t, pages, "raw:imports/field-notes/home")

	// A folder note and its folder are one: projects, and projects/alpha.
	projects := mustPage(t, pages, "raw:imports/field-notes/projects")
	assertContains(t, projects.body, "[Alpha](./projects/alpha.md) and [Beta](./projects/beta.md)")
	alpha := mustPage(t, pages, "raw:imports/field-notes/projects/alpha")
	assertContains(t, alpha.body, "See [Home](../home.md).")

	// Links in a note's frontmatter are rewritten as its text's are (adr/0049).
	beta := mustPage(t, pages, "raw:imports/field-notes/projects/beta")
	if beta.meta["depends_on"] != "[Alpha](./alpha.md)" || beta.meta["see"] != "[Home](../home.md)" || beta.meta["status_note"] != "plain words" {
		t.Errorf("beta's frontmatter: %#v", beta.meta)
	}
	assertContains(t, beta.body, "Beta depends on [Alpha](./alpha.md).")

	if len(r.Unresolved) != 1 || r.Unresolved[0].Text != "Gamma" {
		t.Errorf("unresolved: %+v", r.Unresolved)
	}
	if len(home.files) != 1 || home.files["diagram.png"] == "" || len(r.Skipped) != 0 || r.Files != 1 {
		t.Errorf("files %v, skipped %+v", mapKeys(home.files), r.Skipped)
	}
	// The trash, the settings and the Mac's leftovers are nobody's writing.
	if len(r.Ignored) != 0 {
		t.Errorf("ignored: %+v", r.Ignored)
	}
}

func TestDriveDownload(t *testing.T) {
	docx, err := os.ReadFile("../ingest/testdata/sample.docx")
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := os.ReadFile("../ingest/testdata/sample.pdf")
	if err != nil {
		t.Fatal(err)
	}
	pages, r, format := dryRun(t, zipFixture(t, "", map[string][]byte{
		"Q3 Planning/Plan.docx":                docx,
		"Q3 Planning/Contracts/Acme MSA.pdf":   pdf,
		"Q3 Planning/Budget.xlsx":              []byte("PK not a spreadsheet"),
		"Q3 Planning/Contracts/signature.jpeg": []byte("\xff\xd8\xff not a photo"),
	}), "imports/q3-planning")
	if format.Name() != "files" {
		t.Fatalf("read as %s", format.Name())
	}
	want := []string{"raw:imports/q3-planning/contracts/acme-msa", "raw:imports/q3-planning/plan"}
	if got := addresses(pages); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("addresses: %v", got)
	}
	// A file from Drive is called what its name says.
	if p := pages["raw:imports/q3-planning/plan"]; p.title != "Plan" || p.body == "" {
		t.Errorf("plan: %+v", p)
	}
	if p := pages["raw:imports/q3-planning/contracts/acme-msa"]; p.title != "Acme MSA" {
		t.Errorf("msa title %q", p.title)
	}
	// A file from Drive that is not a document belongs to no page.
	if got := issuePaths(r.Skipped); strings.Join(got, ",") != "Budget.xlsx,Contracts/signature.jpeg" {
		t.Errorf("skipped: %v", got)
	}
	for _, s := range r.Skipped {
		if s.Path == "Contracts/signature.jpeg" && s.Reason != "an image no page shows" {
			t.Errorf("signature: %q", s.Reason)
		}
	}
}

func TestSlugsNeverCollide(t *testing.T) {
	// Notion lets two pages share a title; their ids tell them apart, and so
	// must their addresses -- and each one's subpages follow it.
	pages, _, _ := dryRun(t, zipFixture(t, "", map[string][]byte{
		"Notes 11111111111111111111111111111111.md":                                        []byte("# Notes\n\nfirst"),
		"Notes 11111111111111111111111111111111/Child 33333333333333333333333333333333.md": []byte("# Child\n\nof the first"),
		"Notes 22222222222222222222222222222222.md":                                        []byte("# Notes\n\nsecond"),
		"Notes 22222222222222222222222222222222/Child 44444444444444444444444444444444.md": []byte("# Child\n\nof the second, [up](../Notes%2022222222222222222222222222222222.md)"),
	}), "imports/x")
	want := []string{
		"raw:imports/x/notes", "raw:imports/x/notes-2",
		"raw:imports/x/notes-2/child", "raw:imports/x/notes/child",
	}
	if got := addresses(pages); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("addresses: %v", got)
	}
	if !strings.Contains(pages["raw:imports/x/notes-2/child"].body, "of the second, [up](../notes-2.md)") {
		t.Errorf("second child: %s", pages["raw:imports/x/notes-2/child"].body)
	}
}

func TestPlanKeepsEarlierAddressesAndAvoidsTakenOnes(t *testing.T) {
	root := newRoot()
	for _, name := range []string{"Alpha", "Beta", "Gamma"} {
		n := root.child(name, name)
		n.Page = &Page{Key: name, Entry: &Entry{Path: name + ".md"}, Title: name, Node: n}
	}
	moved := domain.Address{Space: domain.SpaceRaw, Path: "elsewhere", Slug: "alpha-renamed"}
	existing := map[string]existingDoc{"Alpha": {id: uuid.New(), addr: moved}}
	// Somebody else's private page already holds where Beta would go.
	taken := map[string]uuid.UUID{
		"raw:imports/x/beta": uuid.New(),
		moved.String():       existing["Alpha"].id,
	}
	all := plan(root, domain.SpaceRaw, "imports/x", existing, taken)
	got := map[string]string{}
	for _, p := range all {
		got[p.Key] = p.Address.String()
	}
	if got["Alpha"] != moved.String() || got["Beta"] != "raw:imports/x/beta-2" || got["Gamma"] != "raw:imports/x/gamma" {
		t.Errorf("plan: %v", got)
	}
}

func TestEscapedAndUnusualLinks(t *testing.T) {
	pages, r, _ := dryRun(t, zipFixture(t, "", map[string][]byte{
		"docs/a.md": []byte("# A\n\n" +
			"[angle](<b page.md>) [titled](b%20page.md \"B's page\") [ref][b] [anchor](#top) " +
			"[mail](mailto:x@example.com) ![remote](https://example.com/x.png) " +
			"[![badge](missing.png)](b%20page.md) [empty]() [up](../outside.md)\n\n" +
			"[b]: b%20page.md\n"),
		"docs/b page.md": []byte("# B\n"),
	}), "imports/docs")
	a := mustPage(t, pages, "raw:imports/docs/a")
	assertContains(t, a.body,
		"[angle](<./b-page.md>)",
		"[titled](./b-page.md \"B's page\")",
		"[b]: ./b-page.md",
		"[anchor](#top)",
		"[mail](mailto:x@example.com)",
		"![remote](https://example.com/x.png)",
		"[*[image: missing.png]*](./b-page.md)",
		"[empty]()",
		"up")
	assertLacks(t, a.body, "[up]")
	if len(r.Unresolved) != 1 || r.Unresolved[0].Href != "../outside.md" {
		t.Errorf("unresolved: %+v", r.Unresolved)
	}
	if got := issuePaths(r.Skipped); strings.Join(got, ",") != "https://example.com/x.png,missing.png" {
		t.Errorf("skipped: %+v", r.Skipped)
	}
}

func mapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestImageNamesOnAPage(t *testing.T) {
	pngA := "\x89PNG\r\n\x1a\nthe first screenshot"
	pngB := "\x89PNG\r\n\x1a\nthe second screenshot"
	gif := "GIF89a a picture with no extension"
	pages, r, _ := dryRun(t, zipFixture(t, "", map[string][]byte{
		"docs/a.md": []byte("# A\n\n" +
			"![one](img/Screen%20Shot.png) ![two](img/screen-shot.png) ![again](<img/Screen Shot.png>) " +
			"![blank](img/blank.png) [the picture](img/picture) ![[odd.bmp]]\n"),
		"docs/img/Screen Shot.png": []byte(pngA),
		"docs/img/screen-shot.png": []byte(pngB),
		"docs/img/blank.png":       {},
		"docs/img/picture":         []byte(gif),
		"docs/odd.bmp":             []byte("BM not a png"),
	}), "imports/docs")
	a := mustPage(t, pages, "raw:imports/docs/a")
	assertContains(t, a.body,
		// Two images whose names come out the same are two files; the same
		// bytes twice are one.
		"![one](a.files/screen-shot.png)",
		"![two](a.files/screen-shot-2.png)",
		"![again](<a.files/screen-shot.png>)",
		// The type is what the bytes are, whatever the name says.
		"[the picture](a.files/picture.gif)",
		"*[image: blank.png]*",
		"*[image: odd.bmp]*")
	if got := mapKeys(a.files); strings.Join(got, ",") != "picture.gif,screen-shot-2.png,screen-shot.png" ||
		a.files["screen-shot.png"] != pngA || a.files["screen-shot-2.png"] != pngB {
		t.Errorf("files: %v", got)
	}
	reasons := map[string]string{}
	for _, s := range r.Skipped {
		reasons[s.Path] = s.Reason
	}
	if len(reasons) != 2 || reasons["img/blank.png"] != "an empty file" ||
		!strings.Contains(reasons["odd.bmp"], "not a PNG, JPEG, GIF or WebP") {
		t.Errorf("skipped: %+v", r.Skipped)
	}
	if r.Files != 3 {
		t.Errorf("%d files kept", r.Files)
	}
}

func TestAnImageLargerThanAPageHoldsIsReported(t *testing.T) {
	pages, r, _ := dryRunWith(t, zipFixture(t, "obsidian", nil), "imports/field-notes",
		attachment.New(nil, nil, nil, attachment.WithMaxBytes(100)))
	assertContains(t, mustPage(t, pages, "raw:imports/field-notes/home").body, "*[image: diagram.png]*")
	if len(r.Skipped) != 1 || !strings.Contains(r.Skipped[0].Reason, "the most a page holds") ||
		r.Skipped[0].Page != "raw:imports/field-notes/home" {
		t.Errorf("skipped: %+v", r.Skipped)
	}
}

func TestACodnaExportKeepsItsFilesWhereTheyWere(t *testing.T) {
	// An export from another CoDNA writes each page's files into
	// <slug>.files/ beside it. Imported, the page's links need no change.
	png := "\x89PNG\r\n\x1a\nthe pipeline"
	pages, r, _ := dryRun(t, zipFixture(t, "", map[string][]byte{
		"wiki/engineering/onboarding.md":                   []byte("# Onboarding\n\n![The deploy pipeline](onboarding.files/diagram.png)\n"),
		"wiki/engineering/onboarding.files/diagram.png":    []byte(png),
		"wiki/engineering/onboarding.files/unused-old.png": []byte(png + " as it was"),
	}), "imports/old-codna")
	var page dryPage
	for addr, p := range pages {
		if strings.HasSuffix(addr, "/onboarding") {
			page = p
		}
	}
	assertContains(t, page.body, "![The deploy pipeline](onboarding.files/diagram.png)")
	if page.files["diagram.png"] != png || len(page.files) != 1 {
		t.Errorf("files: %v", mapKeys(page.files))
	}
	// One no version of the page names is not brought: nothing refers to it.
	if len(r.Skipped) != 1 || !strings.HasSuffix(r.Skipped[0].Path, "unused-old.png") ||
		r.Skipped[0].Reason != "an image no page shows" {
		t.Errorf("skipped: %+v", r.Skipped)
	}
}
