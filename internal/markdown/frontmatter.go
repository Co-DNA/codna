// Package markdown parses and composes CoDNA documents: YAML frontmatter plus
// a markdown body, with the internal links extracted from a real AST.
package markdown

import (
	"fmt"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
)

// reservedKeys are the frontmatter keys CoDNA owns. On import they populate
// columns; on export they are rewritten from columns. Everything else is
// preserved verbatim in Extra -- a knowledge base that silently drops metadata
// it does not recognise is not one people will trust with their existing files.
var reservedKeys = map[string]bool{
	"id": true, "title": true, "space": true, "path": true, "slug": true,
	"tags": true, "status": true, "version": true, "created": true,
	"updated": true, "author": true, "source": true,
}

// isExportedCheck says a checked: value is a check an export wrote (a map
// with a state), not a key of the author's own, such as checked: true,
// which is kept like any other.
func isExportedCheck(v any) bool {
	switch m := v.(type) {
	case map[string]any:
		_, ok := m["state"]
		return ok
	case map[any]any:
		_, ok := m["state"]
		return ok
	}
	return false
}

// Frontmatter is the parsed header of a document.
type Frontmatter struct {
	ID      string
	Title   string
	Space   string
	Path    string
	Slug    string
	Tags    []string
	Status  string
	Version int
	Created time.Time
	Updated time.Time
	Author  string
	Source  string
	// Checked is a wiki page's check, written on export (docs/adr/0056). It
	// is a person's word in the instance that kept it, so it is never read
	// back: a page saved or imported with one drops it.
	Checked yaml.MapSlice

	// Extra holds every key CoDNA does not own, round-tripped unchanged.
	Extra map[string]any
}

// Document is a parsed file: its frontmatter and the body beneath.
type Document struct {
	Frontmatter Frontmatter
	Body        string
}

const (
	fence = "---"
	// Written as hex bytes so the source file cannot itself acquire a BOM.
	utf8BOM = "\xef\xbb\xbf"
)

// Parse splits a file into frontmatter and body.
//
// A file with no frontmatter is not an error: importing a plain markdown file
// from a docs repository or an Obsidian vault has to work, and those rarely
// carry any.
func Parse(raw string) (Document, error) {
	// TrimPrefix, not TrimLeft: TrimLeft takes a cutset and would strip any
	// leading run of those bytes rather than one BOM.
	body := strings.TrimPrefix(raw, utf8BOM)
	body = strings.ReplaceAll(body, "\r\n", "\n")

	if !strings.HasPrefix(body, fence+"\n") {
		return Document{Body: body}, nil
	}

	rest := body[len(fence)+1:]
	end := strings.Index(rest, "\n"+fence)
	if end < 0 {
		// An opening fence with no closing one is far more likely to be a
		// horizontal rule at the top of a document than a truncated header.
		return Document{Body: body}, nil
	}

	header := rest[:end]
	remainder := rest[end+len(fence)+1:]
	remainder = strings.TrimPrefix(remainder, "\n")

	raw2 := map[string]any{}
	// The line numbers of a refusal are the file's own: the --- line is 1.
	if err := plainYAML("\n" + header); err != nil {
		return Document{}, fmt.Errorf("parse frontmatter: it %w", err)
	}
	if err := yaml.Unmarshal([]byte(header), &raw2); err != nil {
		return Document{}, fmt.Errorf("parse frontmatter: %w", err)
	}

	return Document{Frontmatter: fromMap(raw2), Body: remainder}, nil
}

func fromMap(m map[string]any) Frontmatter {
	fm := Frontmatter{Extra: map[string]any{}}
	for k, v := range m {
		if strings.EqualFold(k, "checked") && isExportedCheck(v) {
			continue
		}
		if !reservedKeys[strings.ToLower(k)] {
			fm.Extra[k] = v
			continue
		}
		switch strings.ToLower(k) {
		case "id":
			fm.ID = asString(v)
		case "title":
			fm.Title = asString(v)
		case "space":
			fm.Space = asString(v)
		case "path":
			fm.Path = asString(v)
		case "slug":
			fm.Slug = asString(v)
		case "status":
			fm.Status = asString(v)
		case "author":
			fm.Author = asString(v)
		case "source":
			fm.Source = asString(v)
		case "version":
			if n, ok := v.(int); ok {
				fm.Version = n
			} else if n, ok := v.(uint64); ok {
				fm.Version = int(n)
			}
		case "tags":
			fm.Tags = asStrings(v)
		case "created":
			fm.Created = asTime(v)
		case "updated":
			fm.Updated = asTime(v)
		}
	}
	return fm
}

// Compose renders frontmatter and body back into a file.
//
// Reserved keys are written in a fixed order so an exported tree diffs cleanly
// between runs; extras follow, sorted, for the same reason. A map's iteration
// order would make every export produce spurious changes.
func Compose(fm Frontmatter, body string) (string, error) {
	ordered := yaml.MapSlice{}
	add := func(k string, v any) {
		ordered = append(ordered, yaml.MapItem{Key: k, Value: v})
	}

	if fm.ID != "" {
		add("id", fm.ID)
	}
	add("title", fm.Title)
	if fm.Space != "" {
		add("space", fm.Space)
	}
	add("path", fm.Path)
	if fm.Slug != "" {
		add("slug", fm.Slug)
	}
	if len(fm.Tags) > 0 {
		add("tags", fm.Tags)
	}
	if fm.Status != "" {
		add("status", fm.Status)
	}
	if fm.Version > 0 {
		add("version", fm.Version)
	}
	if !fm.Created.IsZero() {
		add("created", fm.Created.UTC().Format(time.RFC3339))
	}
	if !fm.Updated.IsZero() {
		add("updated", fm.Updated.UTC().Format(time.RFC3339))
	}
	if fm.Author != "" {
		add("author", fm.Author)
	}
	if fm.Source != "" {
		add("source", fm.Source)
	}
	if len(fm.Checked) > 0 {
		add("checked", fm.Checked)
	}

	for _, k := range sortedKeys(fm.Extra) {
		add(k, fm.Extra[k])
	}

	header, err := yaml.Marshal(ordered)
	if err != nil {
		return "", fmt.Errorf("render frontmatter: %w", err)
	}

	var b strings.Builder
	b.WriteString(fence + "\n")
	b.Write(header)
	b.WriteString(fence + "\n\n")
	b.WriteString(strings.TrimLeft(body, "\n"))
	if !strings.HasSuffix(body, "\n") {
		b.WriteString("\n")
	}
	return b.String(), nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// Simple insertion sort: frontmatter has a handful of keys at most.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

func asStrings(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s := asString(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return t
	case string:
		// "tags: a, b" is common enough in hand-written files to accept.
		parts := strings.Split(t, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	default:
		return nil
	}
}

func asTime(v any) time.Time {
	switch t := v.(type) {
	case time.Time:
		return t
	case string:
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
			if parsed, err := time.Parse(layout, t); err == nil {
				return parsed
			}
		}
	}
	return time.Time{}
}
