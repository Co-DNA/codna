package ingest

import (
	"os"
	"strings"
	"testing"
	"time"
)

// readApart has PDFs read by this test binary in a process of its own, as
// serve has them read by the codna binary, with mode telling the child to
// read, hang or fail (TestMain in service_test.go).
func readApart(t *testing.T, mode string, limit time.Duration) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	was, wasTime, wasEnv := pdfChild.Load(), pdfChildTime, pdfChildEnv
	t.Cleanup(func() { pdfChild.Store(was); pdfChildTime = wasTime; pdfChildEnv = wasEnv })
	ReadPDFsApart(exe)
	pdfChildTime = limit
	pdfChildEnv = []string{"CODNA_TEST_PDF_CHILD=" + mode}
}

// A PDF read in a process of its own reads as it does in the server's.
func TestAPDFReadApartReadsTheSame(t *testing.T) {
	readApart(t, "read", time.Minute)
	data, err := os.ReadFile("testdata/sample.pdf")
	if err != nil {
		t.Fatal(err)
	}
	out, err := (pdfConverter{}).Convert(data, "runbook.pdf")
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if !strings.Contains(out.Markdown, "Deploy") || out.Title != "runbook" {
		t.Errorf("read apart: title %q, markdown %q", out.Title, out.Markdown)
	}
}

// A PDF that sends the reader round for ever is stopped when its time is up,
// and the file fails with a reason, instead of holding a core of the server
// for good.
func TestAPDFThatNeverFinishesIsStopped(t *testing.T) {
	readApart(t, "hang", 2*time.Second)
	data, err := os.ReadFile("testdata/sample.pdf")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = (pdfConverter{}).Convert(data, "loops.pdf")
	if err == nil || !strings.Contains(err.Error(), "took longer than") {
		t.Fatalf("err = %v, want it stopped for taking too long", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("stopping it took %s", took)
	}
}

// A reader that dies (out of memory, or a crash the library's own recovery
// missed) fails that one file.
func TestAPDFReaderThatDiesFailsTheFile(t *testing.T) {
	readApart(t, "fail", time.Minute)
	_, err := (pdfConverter{}).Convert([]byte("%PDF-1.4\n"), "broken.pdf")
	if err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("err = %v, want the file failed as malformed", err)
	}
}
