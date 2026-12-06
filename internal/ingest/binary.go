package ingest

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
)

/* ----------------------------------------------------------------- docx -- */

// maxDocxXML is the most a .docx's document.xml may hold, uncompressed. A
// thousand-page report is a few megabytes of it, and a zip of a few hundred
// kilobytes can declare any size, so the limit is the memory one file may
// take: no more than the largest upload does (CODNA_MAX_UPLOAD's default).
const maxDocxXML = 64 << 20

type docxConverter struct{}

func (docxConverter) Name() string { return "docx" }

func (docxConverter) Handles(mime, filename string) bool {
	return strings.Contains(mime, "wordprocessingml") ||
		strings.ToLower(filepath.Ext(filename)) == ".docx"
}

// Convert extracts text and structure from a .docx.
//
// A .docx is a zip of XML, and pulling paragraphs and headings out of
// word/document.xml is about sixty lines. That is preferred here over a
// third-party library because this sits on the ingestion path for material
// people may not have another copy of, and the available Go options are young
// enough that a parsing bug would be ours to discover in production.
//
// Deliberately partial: headings, paragraphs, lists and tables survive;
// styling, images, footnotes and comments do not. Raw is evidence of what a
// document *said*, and the original is kept for anything more.
func (docxConverter) Convert(data []byte, filename string) (Converted, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Converted{}, fmt.Errorf("read docx: %w", err)
	}

	var body io.ReadCloser
	for _, f := range archive.File {
		if f.Name == "word/document.xml" {
			// A .docx is a zip, and a small one can claim an enormous
			// document. Go's reader stops at the size the entry declares, so
			// refusing a declared size this large bounds the whole read.
			if f.UncompressedSize64 > maxDocxXML {
				return Converted{}, fmt.Errorf("document.xml expands to %d MB, more than a document holds",
					f.UncompressedSize64>>20)
			}
			if body, err = f.Open(); err != nil {
				return Converted{}, fmt.Errorf("open document.xml: %w", err)
			}
			break
		}
	}
	if body == nil {
		return Converted{}, fmt.Errorf("not a word document: no word/document.xml")
	}
	defer body.Close()

	blocks, err := docxBlocks(body)
	if err != nil {
		return Converted{}, err
	}

	md := strings.Join(blocks, "\n\n")
	title := ""
	if len(blocks) > 0 {
		title = strings.TrimLeft(blocks[0], "# ")
	}
	if title == "" || len(title) > 200 {
		title = baseName(filename)
	}

	return Converted{Title: title, Markdown: md + "\n"}, nil
}

// docxBlocks walks the XML in document order.
//
// Token-walking rather than struct unmarshalling because a body interleaves
// paragraphs and tables, and unmarshalling into separate slices would silently
// reorder the document -- putting every table at the end.
func docxBlocks(r io.Reader) ([]string, error) {
	decoder := xml.NewDecoder(r)

	var (
		blocks      []string
		text        strings.Builder
		style       string
		inParagraph bool
		inCell      bool
		cells       []string
		rows        []string
		listLevel   = -1
	)

	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse document.xml: %w", err)
		}

		switch element := token.(type) {
		case xml.StartElement:
			switch element.Name.Local {
			case "p":
				inParagraph, style, listLevel = true, "", -1
				text.Reset()
			case "pStyle":
				style = attr(element, "val")
			case "ilvl":
				listLevel = 0 // any list level is rendered as a single level
			case "tc":
				inCell = true
			case "tr":
				cells = nil
			case "tbl":
				rows = nil
			case "tab":
				text.WriteByte('\t')
			case "br":
				text.WriteByte('\n')
			}

		case xml.CharData:
			if inParagraph {
				text.Write(element)
			}

		case xml.EndElement:
			switch element.Name.Local {
			case "p":
				inParagraph = false
				if block := renderDocxParagraph(text.String(), style, listLevel); block != "" {
					if inCell {
						cells = append(cells, block)
					} else {
						blocks = append(blocks, block)
					}
				}
			case "tc":
				inCell = false
			case "tr":
				if len(cells) > 0 {
					rows = append(rows, "| "+strings.Join(cells, " | ")+" |")
					if len(rows) == 1 {
						rows = append(rows, "|"+strings.Repeat("---|", len(cells)))
					}
				}
			case "tbl":
				if len(rows) > 0 {
					blocks = append(blocks, strings.Join(rows, "\n"))
					rows = nil
				}
			}
		}
	}
	return blocks, nil
}

func renderDocxParagraph(text, style string, listLevel int) string {
	// \u00a0 is a non-breaking space, which Word emits liberally and which
	// reads as an ordinary space everywhere it matters here.
	text = strings.TrimSpace(strings.ReplaceAll(text, "\u00a0", " "))
	if text == "" {
		return ""
	}

	if level := headingLevel(style); level > 0 {
		return strings.Repeat("#", level) + " " + text
	}
	if listLevel >= 0 {
		return "- " + text
	}
	return text
}

// headingLevel maps Word's style names onto markdown heading levels. Word uses
// "Heading1" or "heading 1" depending on where the document came from.
func headingLevel(style string) int {
	normalized := strings.ToLower(strings.ReplaceAll(style, " ", ""))
	if normalized == "title" {
		return 1
	}
	if !strings.HasPrefix(normalized, "heading") {
		return 0
	}
	switch strings.TrimPrefix(normalized, "heading") {
	case "1":
		return 1
	case "2":
		return 2
	case "3":
		return 3
	case "4":
		return 4
	case "5", "6", "7", "8", "9":
		return 5
	}
	return 0
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

/* ------------------------------------------------------------------ pdf -- */

type pdfConverter struct{}

func (pdfConverter) Name() string { return "pdf" }

func (pdfConverter) Handles(mime, filename string) bool {
	return strings.Contains(mime, "pdf") || strings.ToLower(filepath.Ext(filename)) == ".pdf"
}

// Convert extracts text from a PDF.
//
// Go has no equivalent of PyMuPDF, and this shows it: expect good results on
// text-native single-column PDFs, degraded results on multi-column layouts and
// heavy tables, and nothing at all from a scan. See docs/ingestion.md.
//
// The important behaviour is the warning below. Silently producing an empty
// raw document from a scanned contract is the worst outcome available -- it
// looks ingested, it is searchable, and it contains nothing.
//
// Once ReadPDFsApart names a program, the reading is done in a process of its
// own, which is killed if it runs past its time.
func (pdfConverter) Convert(data []byte, filename string) (Converted, error) {
	if exe := pdfChild.Load(); exe != nil {
		return readPDFApart(*exe, data, filename)
	}
	return convertPDF(data, filename, maxPDFPages, maxPDFTime)
}

// The most pages of one PDF that are read, and the longest reading may take.
const (
	maxPDFPages = 5000
	maxPDFTime  = 60 * time.Second
)

// How deep a PDF's page tree is followed, and how many of its nodes are
// looked at for each page wanted. A real tree is a few levels deep.
const (
	maxPDFTreeDepth = 32
	pdfNodesPerPage = 8
)

// pdfPages lists the first pages of a PDF, at most limit, in order, by
// walking its page tree here and not with the library's Page(n). The tree is
// the file's own: a node that lists itself among its kids sent Page(n) round
// for ever, on a core nothing gives back. Walked here, no branch is followed
// deeper than a real tree goes and no more nodes are looked at than the pages
// wanted account for, so a tree that loops or fans out without end yields
// what was found and stops.
func pdfPages(reader *pdf.Reader, limit int) []pdf.Page {
	var pages []pdf.Page
	budget := limit*pdfNodesPerPage + 1024
	var walk func(node pdf.Value, depth int)
	walk = func(node pdf.Value, depth int) {
		if depth > maxPDFTreeDepth {
			return
		}
		kids := node.Key("Kids")
		for i := 0; i < kids.Len() && len(pages) < limit && budget > 0; i++ {
			budget--
			kid := kids.Index(i)
			switch kid.Key("Type").Name() {
			case "Pages":
				walk(kid, depth+1)
			case "Page":
				pages = append(pages, pdf.Page{V: kid})
			}
		}
	}
	walk(reader.Trailer().Key("Root").Key("Pages"), 0)
	return pages
}

// pdfParentsEnd says a page's chain of parents ends. What a page does not
// say of itself (its fonts, its resources) the library looks for up that
// chain, and up a chain that comes back to itself it looks for ever.
func pdfParentsEnd(page pdf.Page) bool {
	v := page.V
	for i := 0; i <= maxPDFTreeDepth*2; i++ {
		if v = v.Key("Parent"); v.IsNull() {
			return true
		}
	}
	return false
}

func convertPDF(data []byte, filename string, pageLimit int, timeLimit time.Duration) (Converted, error) {
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Converted{}, fmt.Errorf("read pdf: %w", err)
	}

	var b strings.Builder
	// The count is what the file says of itself, and a malformed file can say
	// billions: read no more pages than a real document has, and for no
	// longer than a large one takes.
	pages := reader.NumPage()
	read, cutShort := pages, ""
	if read > pageLimit {
		read = pageLimit
		cutShort = fmt.Sprintf("Only the first %d of %d pages were read. ", read, pages)
	}
	started := time.Now()
	found := pdfPages(reader, read)
	for i := 1; i <= read; i++ {
		if time.Since(started) > timeLimit {
			read = i - 1
			cutShort = fmt.Sprintf("Reading stopped after %d of %d pages, because it took too long. ", read, pages)
			break
		}
		if i > len(found) {
			break
		}
		page := found[i-1]
		if page.V.IsNull() || !pdfParentsEnd(page) {
			continue
		}
		content, err := page.GetPlainText(nil)
		if err != nil {
			// One unreadable page should not lose the other forty.
			continue
		}
		if text := strings.TrimSpace(content); text != "" {
			b.WriteString(text)
			b.WriteString("\n\n")
		}
	}

	extracted := strings.TrimSpace(b.String())
	result := Converted{
		Title:    baseName(filename),
		Markdown: extracted,
		Meta:     map[string]any{"pages": pages, "extracted_characters": len(extracted)},
	}

	// Roughly a line of text per page. Below that, something is wrong: almost
	// always a scan, occasionally an encoding this extractor cannot read.
	if read > 0 && len(extracted) < read*40 {
		result.Warning = fmt.Sprintf(
			"Only %d characters were extracted from %d page(s). This is usually a scanned "+
				"PDF, which needs OCR that CoDNA does not have. The original is stored and "+
				"can be re-converted later.", len(extracted), read)
	}
	if cutShort != "" {
		result.Warning = strings.TrimSpace(cutShort + "The original is stored whole. " + result.Warning)
	}
	return result, nil
}
