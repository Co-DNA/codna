package ingest_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/ingest"
)

// The binary fixtures are real files, generated once on macOS with
// `cupsfilter` and `textutil -convert docx` and committed. Constructing a
// valid PDF or docx in code would test a synthetic shape rather than what
// these formats look like in the wild, which is where the extractors break.

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func convert(t *testing.T, data []byte, filename string) ingest.Converted {
	t.Helper()
	out, err := ingest.Convert(data, filename)
	if err != nil {
		t.Fatalf("convert %s: %v", filename, err)
	}
	return out
}

func TestMarkdownPassesThroughAndLiftsFrontmatter(t *testing.T) {
	raw := "---\ntitle: Laptop Setup\ntags: [it, onboarding]\nreviewed_by: dana\n---\n\n# Laptop Setup\n\nSteps.\n"
	got := convert(t, []byte(raw), "laptop.md")

	if got.Title != "Laptop Setup" {
		t.Errorf("title = %q", got.Title)
	}
	// Frontmatter is lifted out rather than left in the body, where it would
	// render as a stray table.
	if strings.Contains(got.Markdown, "reviewed_by") {
		t.Errorf("frontmatter leaked into the body:\n%s", got.Markdown)
	}
	if got.Meta["reviewed_by"] != "dana" {
		t.Errorf("unknown frontmatter keys were dropped: %v", got.Meta)
	}
}

// A markdown file whose frontmatter would unfold to gigabytes is a file that
// could not be read, said at once, as one with broken YAML is.
func TestMarkdownWhoseFrontmatterUnfoldsIsRefused(t *testing.T) {
	raw := "---\na: &a [x, x, x, x, x, x, x, x, x, x]\nb: [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]\n---\n\nText.\n"
	_, err := ingest.Convert([]byte(raw), "notes.md")
	if err == nil || !strings.Contains(err.Error(), "names a value to use it again on line 2") {
		t.Fatalf("got %v, want a refusal that names the line", err)
	}
}

func TestHTMLBecomesMarkdown(t *testing.T) {
	got := convert(t, fixtureHTML, "runbook.html")

	if got.Title != "Deploy Runbook" {
		t.Errorf("title = %q, want the <title>", got.Title)
	}
	for _, want := range []string{"# Deploy Runbook", "## Rollback", "Scale down"} {
		if !strings.Contains(got.Markdown, want) {
			t.Errorf("missing %q in:\n%s", want, got.Markdown)
		}
	}
}

var fixtureHTML = []byte(`<html><head><title>Deploy Runbook</title></head><body>
<h1>Deploy Runbook</h1><p>Rolling restart.</p><h2>Rollback</h2>
<ul><li>Scale down</li><li>Restore the previous image</li></ul></body></html>`)

func TestCSVBecomesATable(t *testing.T) {
	got := convert(t, []byte("Step,Owner\nDrain,ops\nDeploy,eng\n"), "plan.csv")

	// A table rather than a fenced block: the point of ingesting a CSV is that
	// its contents become searchable prose, not an opaque blob.
	if !strings.Contains(got.Markdown, "| Step | Owner |") {
		t.Errorf("not a markdown table:\n%s", got.Markdown)
	}
	if !strings.Contains(got.Markdown, "| Drain | ops |") {
		t.Errorf("rows missing:\n%s", got.Markdown)
	}
	if got.Meta["rows"] != 2 {
		t.Errorf("rows = %v, want 2", got.Meta["rows"])
	}
}

func TestDocxKeepsStructure(t *testing.T) {
	got := convert(t, fixture(t, "sample.docx"), "runbook.docx")

	if got.Title != "Deploy Runbook" {
		t.Errorf("title = %q, want the first heading", got.Title)
	}
	for _, want := range []string{
		"# Deploy Runbook",             // h1 from pStyle Heading1
		"## Rollback",                  // h2 from pStyle Heading2
		"- Scale down",                 // list item from numPr
		"- Restore the previous image", //
		"| Step | Owner |",             // table from w:tbl
		"| Drain | ops |",
	} {
		if !strings.Contains(got.Markdown, want) {
			t.Errorf("missing %q in:\n%s", want, got.Markdown)
		}
	}

	// Order is the part that breaks silently. Unmarshalling a docx body into
	// separate paragraph and table slices reads fine and puts every table at
	// the end of the document, which no assertion on content alone would catch.
	if i, j := strings.Index(got.Markdown, "## Rollback"), strings.Index(got.Markdown, "| Step | Owner |"); i > j {
		t.Errorf("the table was hoisted above the heading that introduces it:\n%s", got.Markdown)
	}
}

// Not every .docx carries styles. Anything routed through macOS textutil, and
// plenty of exporters besides, emits paragraphs with direct formatting only --
// no pStyle, no numPr, no w:tbl. There is no structure to recover there, but
// the text still has to come out, in order.
func TestDocxWithoutStylesStillYieldsText(t *testing.T) {
	got := convert(t, fixture(t, "flat.docx"), "flat.docx")

	want := []string{"Deploy Runbook", "Rolling restart", "Rollback", "Scale down", "Drain", "ops"}
	at := -1
	for _, w := range want {
		i := strings.Index(got.Markdown, w)
		if i < 0 {
			t.Fatalf("missing %q in:\n%s", w, got.Markdown)
		}
		if i < at {
			t.Errorf("%q appears out of document order:\n%s", w, got.Markdown)
		}
		at = i
	}
}

func TestPDFExtractsText(t *testing.T) {
	got := convert(t, fixture(t, "sample.pdf"), "runbook.pdf")

	if !strings.Contains(got.Markdown, "Deploy Runbook") {
		t.Errorf("text not extracted:\n%q", got.Markdown)
	}
	if got.Warning != "" {
		t.Errorf("a text-native PDF should not warn: %s", got.Warning)
	}
	if got.Meta["pages"] != 1 {
		t.Errorf("pages = %v", got.Meta["pages"])
	}
}

// The worst available outcome is a scanned PDF that ingests silently as an
// empty document: it looks ingested, it is searchable, and it contains
// nothing. A near-empty extraction has to say so.
//
// scan.pdf is a valid one-page PDF whose content stream draws a rectangle and
// holds no text operators -- structurally what a page of scanned paper is.
func TestScannedPDFWarnsRatherThanSilentlyEmpty(t *testing.T) {
	got := convert(t, fixture(t, "scan.pdf"), "scan.pdf")

	if strings.TrimSpace(got.Markdown) != "" {
		t.Fatalf("expected no extractable text, got %q", got.Markdown)
	}
	if got.Warning == "" {
		t.Fatal("a PDF yielding no text must warn, not ingest silently as empty")
	}
	if !strings.Contains(strings.ToLower(got.Warning), "scan") {
		t.Errorf("the warning should name the likely cause: %q", got.Warning)
	}
}

// A file that does not parse is still what somebody sent. Raw keeps it and
// says what was wrong, rather than refusing the one copy that shows it.
func TestMalformedJSONIsKeptWithAWarning(t *testing.T) {
	got := convert(t, []byte(`{"customer": "acme", truncated`), "export.json")

	if !strings.Contains(got.Markdown, "truncated") {
		t.Errorf("the content was not preserved:\n%s", got.Markdown)
	}
	if got.Warning == "" {
		t.Error("stored without saying it did not parse")
	}
	if !strings.Contains(got.Warning, "export.json") {
		t.Errorf("the warning does not name the file: %q", got.Warning)
	}
}

func TestUnknownTypeIsRejected(t *testing.T) {
	// A binary that is not a document at all.
	_, err := ingest.Convert([]byte{0x00, 0x01, 0x02, 0xff, 0xfe}, "mystery.bin")
	if err == nil {
		t.Error("an unconvertible file was accepted")
	}
}
