package domain

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"
)

// Address is a document's human-readable location: space, folder path, and
// slug. It is mutable -- documents move -- which is why links also carry a
// target id. See docs/linking.md.
type Address struct {
	Space Space
	Path  string // slash-separated folders, "" for the space root
	Slug  string
}

var (
	ErrInvalidAddress = errors.New("invalid address")
	// ErrNotInternal reports an href that does not name a document in CoDNA:
	// an external URL, a non-markdown file, or a path escaping the root.
	ErrNotInternal = errors.New("not an internal document link")
)

// String renders the canonical address form, "wiki:engineering/onboarding".
func (a Address) String() string {
	if a.Path == "" {
		return fmt.Sprintf("%s:%s", a.Space, a.Slug)
	}
	return fmt.Sprintf("%s:%s/%s", a.Space, a.Path, a.Slug)
}

// FilePath renders the address as it appears in an export tree,
// "wiki/engineering/onboarding.md".
func (a Address) FilePath() string {
	if a.Path == "" {
		return fmt.Sprintf("%s/%s.md", a.Space, a.Slug)
	}
	return fmt.Sprintf("%s/%s/%s.md", a.Space, a.Path, a.Slug)
}

// Dir is the folder containing the document, used as the base for resolving
// relative links written inside it.
func (a Address) Dir() string {
	if a.Path == "" {
		return string(a.Space)
	}
	return fmt.Sprintf("%s/%s", a.Space, a.Path)
}

func (a Address) Valid() bool {
	return a.Space.Valid() && a.Slug != ""
}

// ParseAddress reads the canonical form, "wiki:engineering/onboarding".
func ParseAddress(s string) (Address, error) {
	s = strings.TrimSpace(s)
	space, rest, found := strings.Cut(s, ":")
	if !found {
		return Address{}, fmt.Errorf("%w: %q has no space prefix", ErrInvalidAddress, s)
	}
	if !Space(space).Valid() {
		return Address{}, fmt.Errorf("%w: unknown space %q", ErrInvalidAddress, space)
	}

	segments := splitNonEmpty(rest)
	if len(segments) == 0 {
		return Address{}, fmt.Errorf("%w: %q has no slug", ErrInvalidAddress, s)
	}

	slug := segments[len(segments)-1]
	return Address{
		Space: Space(space),
		Path:  strings.Join(segments[:len(segments)-1], "/"),
		Slug:  slug,
	}, nil
}

// ResolveHref turns a markdown link href, as written inside source, into the
// address it names.
//
// CoDNA links are ordinary relative or root-relative markdown paths, so this is
// filesystem path resolution: the exported tree must behave the same way in
// Obsidian or on GitHub as it does here. See docs/adr/0006.
func ResolveHref(source Address, href string) (Address, error) {
	h := strings.TrimSpace(href)
	if h == "" {
		return Address{}, ErrNotInternal
	}

	// Strip the fragment and query. They are meaningful to a reader and are
	// preserved in the document text, but they do not select a document.
	if i := strings.IndexAny(h, "#?"); i >= 0 {
		h = h[:i]
	}
	if h == "" {
		return Address{}, ErrNotInternal // a bare "#anchor" points within this document
	}

	// Anything with a scheme, a protocol-relative prefix, or a windows drive
	// letter is somebody else's URL.
	if strings.HasPrefix(h, "//") || hasURLScheme(h) {
		return Address{}, ErrNotInternal
	}

	// The .md suffix is required: extensionless hrefs are ambiguous with
	// external site paths, and demanding it keeps the exported tree honest.
	if !strings.HasSuffix(strings.ToLower(h), ".md") {
		return Address{}, ErrNotInternal
	}

	var resolved string
	if strings.HasPrefix(h, "/") {
		// Root-relative: the export root, whose first segment names a space.
		resolved = path.Clean(strings.TrimPrefix(h, "/"))
	} else {
		resolved = path.Clean(path.Join(source.Dir(), h))
	}

	// path.Clean leaves leading "../" when a path escapes its base, which means
	// the link pointed outside the knowledge base entirely.
	if resolved == "." || resolved == ".." || strings.HasPrefix(resolved, "../") {
		return Address{}, fmt.Errorf("%w: %q escapes the document root", ErrNotInternal, href)
	}

	segments := splitNonEmpty(strings.TrimSuffix(resolved, path.Ext(resolved)))
	if len(segments) < 2 {
		// Needs at least a space and a slug.
		return Address{}, fmt.Errorf("%w: %q is too short to name a document", ErrNotInternal, href)
	}
	if !Space(segments[0]).Valid() {
		return Address{}, fmt.Errorf("%w: %q does not start with a space", ErrNotInternal, href)
	}

	return Address{
		Space: Space(segments[0]),
		Path:  strings.Join(segments[1:len(segments)-1], "/"),
		Slug:  segments[len(segments)-1],
	}, nil
}

// RelativeHref renders the href that source should contain to point at target,
// used when a user accepts a link suggestion or repoints a broken link.
func RelativeHref(source, target Address) string {
	from := splitNonEmpty(source.Dir())
	to := splitNonEmpty(target.Dir())

	common := 0
	for common < len(from) && common < len(to) && from[common] == to[common] {
		common++
	}

	segments := make([]string, 0, len(from)-common+len(to)-common+1)
	for range from[common:] {
		segments = append(segments, "..")
	}
	segments = append(segments, to[common:]...)
	segments = append(segments, target.Slug+".md")

	href := path.Join(segments...)
	// A same-folder link reads better with an explicit "./".
	if !strings.HasPrefix(href, ".") {
		href = "./" + href
	}
	return href
}

func hasURLScheme(s string) bool {
	for i, r := range s {
		switch {
		case r == ':':
			// A scheme needs at least one character before the colon, and a
			// bare "foo:bar" is not a path we want to chase.
			return i > 0
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '-' || r == '.':
			continue
		default:
			return false
		}
	}
	return false
}

func splitNonEmpty(s string) []string {
	parts := strings.Split(s, "/")
	out := parts[:0]
	for _, p := range parts {
		if p != "" && p != "." {
			out = append(out, p)
		}
	}
	return out
}

// Slugify produces a URL-safe name while keeping non-Latin scripts intact.
//
// CoDNA is built by and for teams that write in more than one alphabet -- the
// project is named ცოდნა -- so an ASCII-only slugifier that reduced that to an
// empty string would be actively wrong rather than merely limited.
func Slugify(input string) string {
	var b strings.Builder
	lastDash := true // suppresses a leading dash

	for _, r := range strings.ToLower(strings.TrimSpace(input)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == '\'' || r == '’' || r == '"' || r == '`':
			// Dropped rather than replaced, so "don't" becomes "dont".
		default:
			if !lastDash {
				b.WriteRune('-')
				lastDash = true
			}
		}
	}

	slug := strings.Trim(b.String(), "-")
	if len(slug) > 120 {
		slug = strings.Trim(truncateRunes(slug, 120), "-")
	}
	return slug
}

// NormalizePath cleans a folder path: slugified per segment, no leading or
// trailing slash, depth-limited.
func NormalizePath(input string) string {
	segments := splitNonEmpty(input)
	out := make([]string, 0, len(segments))
	for _, s := range segments {
		if s == ".." {
			continue
		}
		if slug := Slugify(s); slug != "" {
			out = append(out, slug)
		}
		if len(out) == 12 {
			break // deeper than this is a tagging problem wearing a folder costume
		}
	}
	return strings.Join(out, "/")
}

func truncateRunes(s string, max int) string {
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}
