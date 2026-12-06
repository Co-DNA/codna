package domain

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// A page keeps its files in a folder beside it named after its slug: the page
// at wiki:engineering/onboarding keeps them in onboarding.files/, and refers
// to one as onboarding.files/diagram.png. See docs/adr/0015.
//
// Slugs and folder names never contain a dot, so a "<slug>.files" folder is
// never a page or a folder of pages.

// FilesSuffix ends the name of a page's folder of files.
const FilesSuffix = ".files"

// ErrNotAFile reports an href or a path that does not name a page's file.
var ErrNotAFile = errors.New("not a page's file")

// FileRef names one file of one page.
type FileRef struct {
	Page Address
	Name string
}

// FilesDir is the folder a page's files are in, relative to the page's own
// folder: "onboarding.files".
func FilesDir(slug string) string { return slug + FilesSuffix }

// Path is where the file sits in an export, and what follows /api/files/:
// "wiki/engineering/onboarding.files/diagram.png".
func (f FileRef) Path() string {
	return f.Page.Dir() + "/" + FilesDir(f.Page.Slug) + "/" + f.Name
}

// Href is how the page itself refers to the file: "onboarding.files/diagram.png".
func (f FileRef) Href() string { return FilesDir(f.Page.Slug) + "/" + f.Name }

// ParseFilePath reads a file's place in an export tree, as Path writes it.
func ParseFilePath(p string) (FileRef, error) {
	clean := path.Clean(strings.TrimPrefix(strings.TrimSpace(p), "/"))
	if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." {
		return FileRef{}, fmt.Errorf("%w: %q", ErrNotAFile, p)
	}
	segments := strings.Split(clean, "/")
	// A space, the page's folder of files, and the file at the least.
	if len(segments) < 3 {
		return FileRef{}, fmt.Errorf("%w: %q", ErrNotAFile, p)
	}
	space := Space(segments[0])
	dir := segments[len(segments)-2]
	name := segments[len(segments)-1]
	slug, ok := strings.CutSuffix(dir, FilesSuffix)
	if !space.Valid() || !ok || slug == "" || !ValidFileName(name) {
		return FileRef{}, fmt.Errorf("%w: %q", ErrNotAFile, p)
	}
	return FileRef{
		Page: Address{Space: space, Path: strings.Join(segments[1:len(segments)-2], "/"), Slug: slug},
		Name: name,
	}, nil
}

// ResolveFileHref turns an href written inside source into the file it
// names, resolving it from source's folder exactly as ResolveHref resolves a
// link to a page. It answers ErrNotAFile for anything else: a page, an
// external URL, a relative path that names no page's files.
func ResolveFileHref(source Address, href string) (FileRef, error) {
	h := strings.TrimSpace(href)
	if i := strings.IndexAny(h, "#?"); i >= 0 {
		h = h[:i]
	}
	// An editor may have percent-encoded the href; a name never holds a %.
	if unescaped, err := url.PathUnescape(h); err == nil {
		h = unescaped
	}
	if h == "" || strings.HasPrefix(h, "//") || hasURLScheme(h) {
		return FileRef{}, fmt.Errorf("%w: %q", ErrNotAFile, href)
	}
	var resolved string
	if strings.HasPrefix(h, "/") {
		resolved = path.Clean(strings.TrimPrefix(h, "/"))
	} else {
		resolved = path.Clean(path.Join(source.Dir(), h))
	}
	if resolved == "." || resolved == ".." || strings.HasPrefix(resolved, "../") {
		return FileRef{}, fmt.Errorf("%w: %q escapes the document root", ErrNotAFile, href)
	}
	return ParseFilePath(resolved)
}

// RelativeFileHref is the href source should contain to reach a file: from
// the page that owns it, "onboarding.files/diagram.png"; from anywhere else,
// the relative path to the owner's folder of files.
func RelativeFileHref(source Address, f FileRef) string {
	page := RelativeHref(source, f.Page)
	dir, _ := path.Split(page)
	href := dir + FilesDir(f.Page.Slug) + "/" + f.Name
	return strings.TrimPrefix(href, "./")
}

// ValidFileName says whether a name can be a file of a page: one path segment
// that names nothing special and that markdown can write as a link without
// escaping.
func ValidFileName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") || len(name) > 255 {
		return false
	}
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == '%' || r == '(' || r == ')' || r == '<' || r == '>':
			return false
		case r <= ' ' || r == 0x7f:
			return false
		}
	}
	return true
}

// FileName is the name a page gives a file uploaded as filename, whose bytes
// are of the kind ext says (".png"): the uploaded stem slugified as a page's
// would be, so "Screenshot 2026-10-15 at 18.30.png" becomes
// "screenshot-2026-10-15-at-18-30.png". A stem that slugifies to nothing
// becomes fallback.
func FileName(filename, ext, fallback string) string {
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if dot := strings.LastIndex(base, "."); dot >= 0 {
		base = base[:dot]
	}
	stem := Slugify(base)
	if stem == "" {
		stem = fallback
	}
	return stem + ext
}
