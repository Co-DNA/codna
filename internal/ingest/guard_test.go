package ingest

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

type panicking struct{}

func (panicking) Name() string                { return "panicking" }
func (panicking) Handles(string, string) bool { return true }
func (panicking) Convert([]byte, string) (Converted, error) {
	var m map[string]int
	m["x"]++ // a nil map write, as a parsing library might do on a bad file
	return Converted{}, nil
}

// A converter that panics on a malformed file fails that file, and no more:
// in the import worker there is no request around it to catch the panic.
func TestAConverterThatPanicsFailsTheFile(t *testing.T) {
	out, err := convertSafely(panicking{}, []byte("x"), "x.pdf")
	if err == nil {
		t.Fatalf("no error from a converter that panicked: %+v", out)
	}
	if !strings.Contains(err.Error(), "malformed") {
		t.Errorf("error = %q, want it to say the file is malformed", err)
	}
}

// The page count is the file's own claim. One that claims more pages than
// the limit is read up to the limit, and says so.
func TestAPDFIsReadOnlyUpToThePageLimit(t *testing.T) {
	data, err := os.ReadFile("testdata/sample.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("/Count 1")) {
		t.Fatal("the fixture no longer says /Count 1")
	}
	claims := bytes.Replace(data, []byte("/Count 1"), []byte("/Count 9"), 1)

	out, err := convertSafely(converterFunc(func(d []byte, name string) (Converted, error) {
		return convertPDF(d, name, 3, time.Minute)
	}), claims, "claims.pdf")
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if !strings.HasPrefix(out.Warning, "Only the first 3 of 9 pages were read.") {
		t.Errorf("warning = %q", out.Warning)
	}
	if !strings.Contains(out.Markdown, "Deploy") {
		t.Errorf("the page that is there was not read: %q", out.Markdown)
	}
}

// Reading stops once it has taken too long, and says how far it got.
func TestAPDFThatTakesTooLongIsCutShort(t *testing.T) {
	data, err := os.ReadFile("testdata/sample.pdf")
	if err != nil {
		t.Fatal(err)
	}
	out, err := convertPDF(data, "slow.pdf", maxPDFPages, -time.Second)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if !strings.HasPrefix(out.Warning, "Reading stopped after 0 of 1 pages, because it took too long. The original is stored whole.") {
		t.Errorf("warning = %q", out.Warning)
	}
}

// pdfOf writes a PDF holding the given objects, numbered from 1, the first
// being the catalog.
func pdfOf(objects ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, at := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", at)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

const (
	pdfHello = "<< /Length 31 >>\nstream\nBT /F1 12 Tf (Hello) Tj ET    \nendstream"
	pdfFont  = "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
)

// within fails the test if reading a file has not come back in time: what
// these files did was never come back.
func within(t *testing.T, d time.Duration, read func() (Converted, error)) (Converted, error) {
	t.Helper()
	type result struct {
		out Converted
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := read()
		done <- result{out, err}
	}()
	select {
	case r := <-done:
		return r.out, r.err
	case <-time.After(d):
		t.Fatalf("reading had not ended after %s", d)
		return Converted{}, nil
	}
}

// A PDF's page tree is the file's own, and one whose node lists itself among
// its kids has no end to walk to. Its pages are still read, and reading ends.
func TestAPDFWhosePageTreeListsItselfIsStillRead(t *testing.T) {
	looping := pdfOf(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [2 0 R 3 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		pdfHello, pdfFont,
	)
	out, err := within(t, 20*time.Second, func() (Converted, error) {
		return convertSafely(pdfConverter{}, looping, "looping.pdf")
	})
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if !strings.Contains(out.Markdown, "Hello") {
		t.Errorf("the page that is there was not read: %q (%s)", out.Markdown, out.Warning)
	}

	// The same file with a tree that ends reads the same page: the fixture is
	// a PDF the reader understands, and the loop is all that differs.
	plain := bytes.Replace(looping, []byte("[2 0 R 3 0 R]"), []byte("[3 0 R]      "), 1)
	if out, err := convertSafely(pdfConverter{}, plain, "plain.pdf"); err != nil || !strings.Contains(out.Markdown, "Hello") {
		t.Fatalf("the fixture without its loop: %q, %v", out.Markdown, err)
	}

	// A tree that fans out into itself without end is cut off too.
	fanning := bytes.Replace(looping, []byte("[2 0 R 3 0 R]"), []byte("[2 0 R 2 0 R]"), 1)
	if _, err := within(t, 20*time.Second, func() (Converted, error) {
		return convertSafely(pdfConverter{}, fanning, "fanning.pdf")
	}); err != nil {
		t.Fatalf("convert: %v", err)
	}
}

// What a page does not say of itself is looked for up its parents, and a
// chain of parents that comes back to itself has no top. Such a page is
// passed over, and reading ends.
func TestAPDFPageWhoseParentsNeverEndIsPassedOver(t *testing.T) {
	data := pdfOf(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 /Parent 2 0 R >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		pdfHello, pdfFont,
	)
	out, err := within(t, 20*time.Second, func() (Converted, error) {
		return convertSafely(pdfConverter{}, data, "parents.pdf")
	})
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if out.Markdown != "" || out.Warning == "" {
		t.Errorf("markdown %q, warning %q; want nothing read and a warning", out.Markdown, out.Warning)
	}
}

// A .docx is a zip, and a small one can declare a document far larger than
// any real one. It is refused by what it declares, before any of it is read.
func TestADocxThatExpandsBeyondADocumentIsRefused(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte(" "), 1<<20)
	for i := 0; i <= maxDocxXML>>20; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if b.Len() > 1<<20 {
		t.Fatalf("the fixture is %d bytes, not a small file", b.Len())
	}
	_, err = convertSafely(docxConverter{}, b.Bytes(), "bomb.docx")
	if err == nil || !strings.Contains(err.Error(), "more than a document holds") {
		t.Errorf("err = %v, want it refused for its size", err)
	}
}

type converterFunc func([]byte, string) (Converted, error)

func (converterFunc) Name() string                                    { return "test" }
func (converterFunc) Handles(string, string) bool                     { return true }
func (f converterFunc) Convert(d []byte, n string) (Converted, error) { return f(d, n) }
