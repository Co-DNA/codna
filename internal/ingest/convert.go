// Package ingest turns uploaded files into markdown in the raw space.
//
// It produces evidence, not knowledge. Conversion aims to preserve what the
// document said, in an order a reader and an agent can follow; making sense of
// it is a separate step that a person asks an agent to do.
package ingest

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	htmltomd "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/gabriel-vasile/mimetype"

	"github.com/Co-DNA/codna/internal/markdown"
)

// Converted is the result of turning a file into markdown.
type Converted struct {
	Title    string
	Markdown string
	// Warning is set when the conversion succeeded but produced something a
	// person should look at -- most often a PDF that yielded almost no text,
	// which usually means it is a scan.
	Warning string
	Meta    map[string]any
}

// Converter turns one family of files into markdown.
type Converter interface {
	Name() string
	Handles(mime, filename string) bool
	Convert(data []byte, filename string) (Converted, error)
}

// Converters in priority order. The first that Handles a file wins.
func defaultConverters() []Converter {
	return []Converter{
		markdownConverter{},
		htmlConverter{},
		docxConverter{},
		pdfConverter{},
		csvConverter{},
		jsonConverter{},
		plainTextConverter{}, // last: accepts anything that looks like text
	}
}

// DetectMIME sniffs content rather than trusting the extension, because an
// uploaded file's name is whatever the uploader's machine called it.
func DetectMIME(data []byte, filename string) string {
	detected := mimetype.Detect(data).String()
	// Sniffing cannot tell markdown from any other plain text, so the
	// extension is the better signal in that one case.
	if strings.HasPrefix(detected, "text/plain") {
		switch strings.ToLower(filepath.Ext(filename)) {
		case ".md", ".markdown":
			return "text/markdown"
		case ".csv":
			return "text/csv"
		case ".json":
			return "application/json"
		case ".html", ".htm":
			return "text/html"
		}
	}
	return detected
}

/* ------------------------------------------------------------- markdown -- */

type markdownConverter struct{}

func (markdownConverter) Name() string { return "markdown" }

func (markdownConverter) Handles(mime, filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	return strings.HasPrefix(mime, "text/markdown") || ext == ".md" || ext == ".markdown"
}

// Convert passes markdown through, lifting any frontmatter into metadata
// rather than leaving it in the body where it would render as a table.
func (markdownConverter) Convert(data []byte, filename string) (Converted, error) {
	doc, err := markdown.Parse(string(data))
	if err != nil {
		return Converted{}, fmt.Errorf("parse markdown: %w", err)
	}

	title := doc.Frontmatter.Title
	if title == "" {
		title = markdown.InferTitle(doc.Body, baseName(filename))
	}

	meta := map[string]any{}
	for k, v := range doc.Frontmatter.Extra {
		meta[k] = v
	}
	if len(doc.Frontmatter.Tags) > 0 {
		meta["tags"] = doc.Frontmatter.Tags
	}
	return Converted{Title: title, Markdown: doc.Body, Meta: meta}, nil
}

/* ----------------------------------------------------------------- html -- */

type htmlConverter struct{}

func (htmlConverter) Name() string { return "html" }

func (htmlConverter) Handles(mime, filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	return strings.HasPrefix(mime, "text/html") || ext == ".html" || ext == ".htm"
}

func (htmlConverter) Convert(data []byte, filename string) (Converted, error) {
	converted, err := htmltomd.ConvertString(string(data))
	if err != nil {
		return Converted{}, fmt.Errorf("convert html: %w", err)
	}
	title := htmlTitle(string(data))
	if title == "" {
		title = markdown.InferTitle(converted, baseName(filename))
	}
	return Converted{Title: title, Markdown: converted}, nil
}

func htmlTitle(html string) string {
	lower := strings.ToLower(html)
	start := strings.Index(lower, "<title>")
	if start < 0 {
		return ""
	}
	end := strings.Index(lower[start:], "</title>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(html[start+len("<title>") : start+end])
}

/* ------------------------------------------------------------------ csv -- */

type csvConverter struct{}

func (csvConverter) Name() string { return "csv" }

func (csvConverter) Handles(mime, filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	return strings.HasPrefix(mime, "text/csv") || ext == ".csv" || ext == ".tsv"
}

// Convert renders a CSV as a markdown table, so the content is searchable as
// text rather than sitting in a fenced block nothing can read.
func (csvConverter) Convert(data []byte, filename string) (Converted, error) {
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1 // ragged rows are common in the wild
	if strings.HasSuffix(strings.ToLower(filename), ".tsv") {
		reader.Comma = '\t'
	}

	rows, err := reader.ReadAll()
	if err != nil {
		return Converted{}, fmt.Errorf("parse csv: %w", err)
	}
	if len(rows) == 0 {
		return Converted{Title: baseName(filename), Markdown: ""}, nil
	}

	var b strings.Builder
	writeRow := func(cells []string) {
		b.WriteString("| ")
		for i, cell := range cells {
			if i > 0 {
				b.WriteString(" | ")
			}
			b.WriteString(strings.ReplaceAll(strings.TrimSpace(cell), "|", "\\|"))
		}
		b.WriteString(" |\n")
	}

	writeRow(rows[0])
	b.WriteString("|" + strings.Repeat("---|", len(rows[0])) + "\n")
	for _, row := range rows[1:] {
		writeRow(row)
	}

	return Converted{
		Title:    baseName(filename),
		Markdown: b.String(),
		Meta:     map[string]any{"rows": len(rows) - 1, "columns": len(rows[0])},
	}, nil
}

/* ----------------------------------------------------------------- json -- */

type jsonConverter struct{}

func (jsonConverter) Name() string { return "json" }

func (jsonConverter) Handles(mime, filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	return strings.HasPrefix(mime, "application/json") || ext == ".json"
}

func (jsonConverter) Convert(data []byte, filename string) (Converted, error) {
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, data, "", "  "); err != nil {
		// Malformed JSON is stored as it arrived rather than refused. It is
		// still exactly what somebody sent, which is what raw is for, and
		// refusing it would lose the one copy that shows what was wrong.
		return Converted{
			Title:    baseName(filename),
			Markdown: "```\n" + strings.ReplaceAll(string(data), "\r\n", "\n") + "\n```\n",
			Warning:  fmt.Sprintf("%s is not valid JSON (%v); stored as plain text.", filepath.Base(filename), err),
		}, nil
	}
	return Converted{
		Title:    baseName(filename),
		Markdown: "```json\n" + pretty.String() + "\n```\n",
	}, nil
}

/* ------------------------------------------------------------ plain text -- */

type plainTextConverter struct{}

func (plainTextConverter) Name() string { return "text" }

func (plainTextConverter) Handles(mime, filename string) bool {
	return strings.HasPrefix(mime, "text/")
}

func (plainTextConverter) Convert(data []byte, filename string) (Converted, error) {
	body := strings.ReplaceAll(string(data), "\r\n", "\n")
	return Converted{
		Title:    markdown.InferTitle(body, baseName(filename)),
		Markdown: body,
	}, nil
}

func baseName(filename string) string {
	name := filepath.Base(filename)
	return strings.TrimSuffix(name, filepath.Ext(name))
}

// Convert picks a converter for the data and runs it.
//
// Exported so converters can be exercised without a database, which is what
// the format-specific tests do.
func Convert(data []byte, filename string) (Converted, error) {
	mime := DetectMIME(data, filename)
	for _, c := range defaultConverters() {
		if c.Handles(mime, filename) {
			return convertSafely(c, data, filename)
		}
	}
	return Converted{}, fmt.Errorf("no converter for %s (%s)", filename, mime)
}

// convertSafely runs a converter and turns a panic into an error. A converter
// reads files people were sent, and a parsing library may panic on a
// malformed one: in a request that is one failed upload, but in the import
// worker, which has no request around it, it would end the whole process.
func convertSafely(c Converter, data []byte, filename string) (out Converted, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = Converted{}, fmt.Errorf("the file is malformed and could not be read (%s converter)", c.Name())
		}
	}()
	return c.Convert(data, filename)
}
