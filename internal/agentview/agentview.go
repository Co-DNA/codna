// Package agentview is how CoDNA hands a page to an AI tool: the short header
// get_document gives -- address, title, version, owner, whether the reader
// may edit, when it changed, its tags, frontmatter and files -- then a blank
// line, then the markdown exactly as stored.
//
// The MCP tool and the web's "As AI reads it" both write it from here, so what
// a person is shown is what their AI tools receive, byte for byte
// (internal/api's parity test holds them to it).
package agentview

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/people"
)

// Page is what the header says about a page, for the one reading it.
type Page struct {
	Address string
	Title   string
	Version int32
	// Owner is who created it, when they can be named.
	Owner   *people.Person
	CanEdit bool
	Updated time.Time
	Tags    []string
	// Files are its images and PDFs, which get_file shows (docs/adr/0015).
	Files []attachment.Attachment
	// Frontmatter is what the page says about itself besides its title and
	// tags: kept apart from its text, so said here (docs/adr/0049).
	Frontmatter map[string]any
	// Check is a wiki page's check: line (docs/adr/0056), or "" when it has
	// none. The caller sets it, from the check service.
	Check string
}

// For gathers the header of a page the actor has read: its owner by name and
// its files as the actor may see them. A name or a file list that cannot be
// had is left out rather than failing the read.
func For(ctx context.Context, actor domain.Actor, d document.Document, names *people.Service, files *attachment.Service) Page {
	p := Page{
		Address: d.Address.String(), Title: d.Title, Version: d.Version,
		CanEdit: d.Access.CanWrite, Updated: d.UpdatedAt, Tags: d.Tags,
		Frontmatter: d.FrontmatterExtra,
	}
	if names != nil {
		if found, err := names.Lookup(ctx, []uuid.UUID{d.CreatedBy}); err == nil {
			if owner, ok := found[d.CreatedBy]; ok {
				p.Owner = &owner
			}
		}
	}
	if files != nil {
		if list, err := files.List(ctx, actor, d.ID.String()); err == nil {
			p.Files = list
		}
	}
	return p
}

// Header is the lines before the page's text, each ending in a newline.
func Header(p Page) string {
	var b strings.Builder
	fmt.Fprintf(&b, "address: %s\ntitle: %s\nversion: %d\n", p.Address, p.Title, p.Version)
	if p.Owner != nil {
		fmt.Fprintf(&b, "owner: %s <%s>\n", p.Owner.Name, p.Owner.Email)
	}
	fmt.Fprintf(&b, "can_edit: %t\nupdated_at: %s\n", p.CanEdit, p.Updated.Format(time.RFC3339))
	if len(p.Tags) > 0 {
		fmt.Fprintf(&b, "tags: %s\n", strings.Join(p.Tags, ", "))
	}
	b.WriteString(FrontmatterLines(p.Frontmatter))
	b.WriteString(p.Check)
	b.WriteString(FilesLine(p.Files))
	return b.String()
}

// FrontmatterLines is a page's frontmatter as YAML under a frontmatter:
// line, indented, or nothing when it has none. Written at the top of new
// content between --- lines, the same YAML replaces it (docs/adr/0049).
func FrontmatterLines(extra map[string]any) string {
	y := markdown.ExtraYAML(extra)
	if y == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("frontmatter:\n")
	for _, line := range strings.SplitAfter(y, "\n") {
		if line != "" {
			b.WriteString("  " + line)
		}
	}
	return b.String()
}

// Text is the whole page as get_document returns it: the header, a blank
// line, and the markdown as stored.
func Text(p Page, content string) string {
	return Header(p) + "\n" + content
}

// FilesLine names a page's files and where get_file finds them, or is empty.
func FilesLine(files []attachment.Attachment) string {
	if len(files) == 0 {
		return ""
	}
	parts := make([]string, 0, len(files))
	for _, f := range files {
		parts = append(parts, fmt.Sprintf("%s (%s, %s)", f.Href(), f.MIMEType, Size(f.Size)))
	}
	return "files: " + strings.Join(parts, "; ") + " -- look at one with get_file\n"
}

// Size is a byte count as a reader says it.
func Size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}
