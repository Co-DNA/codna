package markdown

import (
	"sort"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/Co-DNA/codna/internal/domain"
)

// RebaseLinks rewrites the relative links in the body of a document moving
// from one address to another, so that read from the new address each still
// reaches what it reached from the old one. It returns the new body and how
// many links it rewrote.
//
// A relative href is resolved against the folder of the document containing
// it, so moving the document changes what "../notes/y.md" means even though
// the body did not change. Only the links the move would break are touched:
// root-relative hrefs, external URLs, and anything inside a code block or code
// span are left exactly as written, and so is a relative href that still names
// the same address from the new folder.
//
// A page's files are linked the same way (docs/adr/0015), image or link: an
// href to the moving page's own files follows it, so a new slug turns
// onboarding.files/x.png into setup.files/x.png, and one to another page's
// files is rebased like a link to that page. An image that names no page's
// file is left alone.
//
// locate says where the document an address named lives now. A link whose
// target has itself moved away is pointed at the target's current address
// rather than its old one, since it is being rewritten anyway; an address with
// no document behind it comes back unchanged, and the link keeps naming it. A
// link to the moving document itself follows it to its new address.
func RebaseLinks(body string, from, to domain.Address, locate func(domain.Address) (domain.Address, error)) (string, int, error) {
	src := []byte(body)
	doc := parser.Parser().Parse(text.NewReader(src))

	type edit struct {
		start, end int
		href       string
	}
	var (
		edits   []edit
		seen    = map[int]bool{}
		walkErr error
	)
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var (
			destination []byte
			image       bool
		)
		switch node := n.(type) {
		case *ast.Link:
			destination = node.Destination
		case *ast.Image:
			// An image is never a link to a page, only ever to a file.
			destination, image = node.Destination, true
		default:
			return ast.WalkContinue, nil
		}
		start, ok := offsetIn(src, destination)
		// Links written by reference share their definition's destination,
		// which is rewritten once.
		if !ok || seen[start] {
			return ast.WalkContinue, nil
		}
		seen[start] = true

		rebase := rebaseHref
		if image {
			rebase = rebaseFileHref
		}
		href, changed, err := rebase(string(destination), from, to, locate)
		if err != nil {
			walkErr = err
			return ast.WalkStop, nil
		}
		if changed {
			edits = append(edits, edit{start: start, end: start + len(destination), href: href})
		}
		return ast.WalkContinue, nil
	})
	if walkErr != nil {
		return "", 0, walkErr
	}
	if len(edits) == 0 {
		return body, 0, nil
	}

	// A reference definition can sit before or after the links that use it,
	// so the walk does not visit destinations in source order.
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })

	var out strings.Builder
	last := 0
	for _, e := range edits {
		out.WriteString(body[last:e.start])
		out.WriteString(e.href)
		last = e.end
	}
	out.WriteString(body[last:])
	return out.String(), len(edits), nil
}

// rebaseHref decides what one href should become after the move, and whether
// it changes at all.
func rebaseHref(href string, from, to domain.Address, locate func(domain.Address) (domain.Address, error)) (string, bool, error) {
	if strings.HasPrefix(strings.TrimSpace(href), "/") {
		return "", false, nil // root-relative: the same from anywhere
	}
	before, err := domain.ResolveHref(from, href)
	if err != nil {
		return rebaseFileHref(href, from, to, locate)
	}
	self := before == from
	if after, err := domain.ResolveHref(to, href); err == nil && after == before && !self {
		return "", false, nil // still names the same address
	}

	target := to
	if !self {
		if target, err = locate(before); err != nil {
			return "", false, err
		}
	}
	rebased := domain.RelativeHref(to, target)
	// The fragment and query select something within the target, which has
	// not changed.
	if i := strings.IndexAny(href, "#?"); i >= 0 {
		rebased += href[i:]
	}
	// A link to a document that already went where this one is going can
	// come out spelled as it was.
	return rebased, rebased != href, nil
}

// rebaseFileHref is rebaseHref for an href to a page's file: the moving
// page's own follow it, and another page's are reached from the new folder
// wherever that page is now.
func rebaseFileHref(href string, from, to domain.Address, locate func(domain.Address) (domain.Address, error)) (string, bool, error) {
	before, err := domain.ResolveFileHref(from, href)
	if err != nil {
		return "", false, nil // not a link to a page's file either
	}
	owner := to
	if before.Page != from {
		if owner, err = locate(before.Page); err != nil {
			return "", false, err
		}
	}
	target := domain.FileRef{Page: owner, Name: before.Name}
	if after, err := domain.ResolveFileHref(to, href); err == nil && after == target {
		return "", false, nil // still names the same file
	}
	rebased := domain.RelativeFileHref(to, target)
	if i := strings.IndexAny(href, "#?"); i >= 0 {
		rebased += href[i:]
	}
	return rebased, rebased != href, nil
}

// offsetIn reports where b starts within src, when b is a slice of src.
//
// goldmark keeps no position for a link's destination, but it hands the
// destination back as a slice of the source it parsed rather than a copy, so
// its position can be recovered exactly. Comparing the addresses confirms that
// rather than assuming it: were goldmark ever to copy, the link would be left
// alone instead of a wrong range being rewritten.
func offsetIn(src, b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, false
	}
	off := cap(src) - cap(b)
	if off < 0 || off+len(b) > len(src) || &src[off] != &b[0] {
		return 0, false
	}
	return off, true
}
