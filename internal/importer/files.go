package importer

import (
	"bytes"
	"strings"

	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/markdown"
)

// plainFiles reads a folder as it is: an Obsidian vault, a docs repository,
// or files downloaded from Google Drive. Folders are folders, every file a
// converter reads is a page, and a page and a folder of the same name -- an
// Obsidian folder note -- are one node.
type plainFiles struct {
	// markdown says the folder holds markdown pages; otherwise it is files,
	// as Drive hands them over (.docx, .pdf).
	markdown bool
	// obsidian says links name pages by file name, and a page's title is its
	// file name rather than its first heading.
	obsidian bool
}

func (f *plainFiles) Name() string {
	if f.markdown {
		return "markdown"
	}
	return "files"
}

func (f *plainFiles) Build(a *Archive, r *Report) (*Node, error) {
	root := newRoot()
	for _, e := range a.Entries {
		if kindOf(e) != kindReadable {
			continue // attachments, listed once the import knows who uses them
		}
		parent := root
		if dir := e.Dir(); dir != "" {
			for _, seg := range strings.Split(dir, "/") {
				parent = parent.child(seg, seg)
			}
		}
		// Markdown pairs with a folder of the same name; any other file keeps
		// its extension in its key, so notes.md and notes.pdf are two pages.
		key := e.Name()
		if isMarkdown(e) {
			key = stem(e.Name())
		}
		n := parent.child(key, stem(e.Name()))
		if n.Page != nil {
			r.add(&r.Ignored, "ignored", Issue{Path: e.Path, Reason: "a second file with the same name"})
			continue
		}
		n.Page = &Page{Key: e.Path, Entry: e, Title: stem(e.Name()), Node: n}
	}
	sortTree(root)
	return root, nil
}

func (f *plainFiles) Convert(a *Archive, p *Page, data []byte) (ingest.Converted, error) {
	if !isMarkdown(p.Entry) {
		return convertFile(p.Entry, data, p.Title)
	}
	converted, err := ingest.Convert(data, p.Entry.Name())
	if err != nil {
		return converted, err
	}
	// In a vault the file name is the note's title, and its first heading is
	// often a section ("Summary"). Elsewhere the frontmatter's title or the
	// first heading names the page better than "getting-started.md" does.
	doc, _ := markdown.Parse(string(data))
	switch {
	case f.obsidian:
		converted.Title = p.Title
	case doc.Frontmatter.Title != "":
		converted.Title = doc.Frontmatter.Title
	default:
		if h := markdown.FirstHeading(converted.Markdown); h != "" {
			converted.Title = h
		} else {
			converted.Title = p.Title
		}
	}
	return converted, nil
}

func (f *plainFiles) PageID(string) string { return "" }

func (f *plainFiles) KeyFor(p string) string { return p }

func (f *plainFiles) DefaultFolder(a *Archive) string {
	if a.Root != "" {
		return a.Root
	}
	if f.markdown {
		return "Markdown"
	}
	return "Files"
}

// hasWikilinks looks at the first few markdown files for [[links]], which
// say a folder was written in Obsidian even when its settings folder was left
// out of the zip.
func hasWikilinks(a *Archive) bool {
	checked := 0
	for _, e := range a.Entries {
		if !isMarkdown(e) || checked == 10 {
			continue
		}
		checked++
		head, err := a.Peek(e, 32<<10)
		if err == nil && bytes.Contains(head, []byte("[[")) && bytes.Contains(head, []byte("]]")) {
			return true
		}
	}
	return false
}
