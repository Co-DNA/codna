package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync/atomic"
	"time"
)

// PDFChildArg is the argument CoDNA runs itself with to read one PDF in a
// process of its own (ReadPDFsApart). It is not a command: nothing lists it,
// and it reads a PDF on standard input and writes what it found on standard
// output.
const PDFChildArg = "__read-pdf"

// pdfChild is the program that reads PDFs apart, once ReadPDFsApart names it.
var pdfChild atomic.Pointer[string]

// ReadPDFsApart has every PDF read from now on by exe, run with PDFChildArg,
// in a process of its own: the PDF library parses files people were sent,
// and a malformed one can send it round a loop no limit inside the process
// can stop, holding a core for good, or have it take memory without end. A
// process can be killed. serve and the ingest command name their own binary;
// until something does, PDFs are read in the calling process.
func ReadPDFsApart(exe string) { pdfChild.Store(&exe) }

// How long one PDF's process may take before it is killed: the reading's own
// limit, and time to start and answer.
var pdfChildTime = maxPDFTime + 15*time.Second

// The most a child's answer may be, and how many PDFs are read at once. A
// child runs on one core and asks the runtime to keep its heap under
// pdfChildMemory, so a few at once cannot take the server's.
const (
	maxPDFAnswer   = 64 << 20
	pdfChildMemory = "512MiB"
)

var pdfChildren = make(chan struct{}, 4)

// pdfChildEnv is added to a child's environment, which otherwise holds
// nothing of the server's: it reads a file and needs no secret. Tests set it.
var pdfChildEnv []string

// pdfAnswer is what a child writes: what it read, or why it could not.
type pdfAnswer struct {
	Converted Converted `json:"converted"`
	Error     string    `json:"error,omitempty"`
}

// readPDFApart reads a PDF in a child process run from exe, and kills it if
// it takes longer than pdfChildTime.
func readPDFApart(exe string, data []byte, filename string) (Converted, error) {
	pdfChildren <- struct{}{}
	defer func() { <-pdfChildren }()

	ctx, cancel := context.WithTimeout(context.Background(), pdfChildTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, PDFChildArg)
	cmd.Stdin = bytes.NewReader(data)
	out := &capped{max: maxPDFAnswer}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	cmd.Env = append([]string{"GOMAXPROCS=1", "GOMEMLIMIT=" + pdfChildMemory}, pdfChildEnv...)
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Converted{}, fmt.Errorf("reading the PDF took longer than %s and was stopped; the original is stored", pdfChildTime.Round(time.Second))
	}
	if err != nil || out.over {
		return Converted{}, errors.New("the file is malformed and could not be read (pdf converter)")
	}
	var ans pdfAnswer
	if err := json.Unmarshal(out.buf.Bytes(), &ans); err != nil {
		return Converted{}, errors.New("the file is malformed and could not be read (pdf converter)")
	}
	if ans.Error != "" {
		return Converted{}, errors.New(ans.Error)
	}
	ans.Converted.Title = baseName(filename)
	return ans.Converted, nil
}

// ServePDFChild is the child's side: it reads the PDF on in, reads its text
// as the server would, and writes the answer to out.
func ServePDFChild(in io.Reader, out io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(in, 1<<30))
	if err != nil {
		return fmt.Errorf("read the pdf: %w", err)
	}
	var ans pdfAnswer
	ans.Converted, err = convertSafely(pdfReading{}, data, "document.pdf")
	if err != nil {
		ans.Error = err.Error()
	}
	return json.NewEncoder(out).Encode(ans)
}

// pdfReading reads a PDF in this process, as the child does.
type pdfReading struct{}

func (pdfReading) Name() string                { return "pdf" }
func (pdfReading) Handles(string, string) bool { return true }
func (pdfReading) Convert(data []byte, filename string) (Converted, error) {
	return convertPDF(data, filename, maxPDFPages, maxPDFTime)
}

// capped keeps at most max bytes of what is written to it, and says when
// there was more.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.max {
		c.over = true
		return 0, errors.New("too much")
	}
	return c.buf.Write(p)
}
