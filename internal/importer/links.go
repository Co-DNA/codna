package importer

import (
	"context"
	"crypto/sha256"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/Co-DNA/codna/internal/domain"
)

// fileRef is a file in the archive that is not a page.
type fileRef struct {
	entry *Entry
	// name is what the export called it.
	name string
	// scaffolding is the export's own: an icon, a stylesheet. A reference to
	// one is dropped without a word in the report.
	scaffolding bool
	// page is the first page that used it and did not keep it, for the
	// report.
	page string

	// What the bytes are, once a page has referred to the file and they have
	// been looked at (pageFiles.look): their type and SHA-256, or why no page
	// can hold them.
	looked  bool
	mime    string
	sum     [sha256.Size]byte
	refused string
	// kept says a page that holds it was written.
	kept bool
}

// linker points the links between an export's pages at where they landed.
type linker struct {
	format   Format
	archive  *Archive
	obsidian bool

	byPath  map[string]*Page
	byFold  map[string]*Page
	byID    map[string]*Page
	byStem  map[string][]*Page
	byName  map[string][]*Page
	byTitle map[string][]*Page

	files       map[string]*fileRef
	filesFold   map[string]*fileRef
	filesByName map[string][]*fileRef

	// earlier are pages earlier imports into the folder brought, by key,
	// which this export may no longer hold.
	earlier map[string]domain.Address
}

// fileNamer is a format that knows files by names other than their paths.
type fileNamer interface {
	FileName(path string) (name string, scaffolding bool)
}

func newLinker(f Format, a *Archive, all []*Page, earlier map[string]existingDoc) *linker {
	l := &linker{
		format: f, archive: a, earlier: map[string]domain.Address{},
		byPath: map[string]*Page{}, byFold: map[string]*Page{}, byID: map[string]*Page{},
		byStem: map[string][]*Page{}, byName: map[string][]*Page{}, byTitle: map[string][]*Page{},
		files: map[string]*fileRef{}, filesFold: map[string]*fileRef{}, filesByName: map[string][]*fileRef{},
	}
	if pf, ok := f.(*plainFiles); ok {
		l.obsidian = pf.obsidian
	}
	isPage := map[*Entry]bool{}
	for _, p := range all {
		for _, e := range append([]*Entry{p.Entry}, p.Aliases...) {
			isPage[e] = true
			l.byPath[e.Path] = p
			l.byFold[strings.ToLower(e.Path)] = p
		}
		for _, id := range p.IDs {
			l.byID[id] = p
		}
		name := strings.ToLower(p.Entry.Name())
		l.byName[name] = append(l.byName[name], p)
		l.byStem[strings.ToLower(stem(name))] = append(l.byStem[strings.ToLower(stem(name))], p)
		l.byTitle[strings.ToLower(p.Title)] = append(l.byTitle[strings.ToLower(p.Title)], p)
	}
	for key, ex := range earlier {
		if !ex.deleted {
			l.earlier[key] = ex.addr
		}
	}
	namer, _ := f.(fileNamer)
	for _, e := range a.Entries {
		if isPage[e] {
			continue
		}
		ref := &fileRef{entry: e, name: e.Name()}
		if namer != nil {
			ref.name, ref.scaffolding = namer.FileName(e.Path)
		}
		l.files[e.Path] = ref
		l.filesFold[strings.ToLower(e.Path)] = ref
		key := strings.ToLower(e.Name())
		l.filesByName[key] = append(l.filesByName[key], ref)
		if ref.name != e.Name() {
			key = strings.ToLower(ref.name)
			l.filesByName[key] = append(l.filesByName[key], ref)
		}
	}
	return l
}

// target is what an href or a [[name]] turned out to name.
type target struct {
	page *Page
	file *fileRef
	// fragment is the part after #, kept: it names a place in the page.
	fragment string
	// leave says the href is not this import's to change: a web address, an
	// anchor within the page.
	leave bool
}

func (t target) found() bool { return t.page != nil || t.file != nil }

// resolve finds what an href written in from names.
func (l *linker) resolve(from *Page, raw string) target {
	h := strings.TrimSpace(raw)
	if h == "" || strings.HasPrefix(h, "#") {
		return target{leave: true}
	}

	// A link into the source system names a page by its id.
	if id := l.format.PageID(h); id != "" {
		if p := l.pageByID(id); p != nil {
			return target{page: p, fragment: fragmentOf(h)}
		}
	}
	if hasScheme(h) || strings.HasPrefix(h, "//") {
		return target{leave: true}
	}

	fragment := fragmentOf(h)
	if i := strings.IndexAny(h, "#?"); i >= 0 {
		h = h[:i]
	}
	if h == "" {
		return target{leave: true}
	}
	if decoded, err := url.PathUnescape(h); err == nil {
		h = decoded
	}

	var candidates []string
	if strings.HasPrefix(h, "/") {
		candidates = append(candidates, path.Clean(strings.TrimPrefix(h, "/")))
	} else {
		candidates = append(candidates, path.Clean(path.Join(from.Entry.Dir(), h)))
		// Some editors write links from the top of the folder.
		candidates = append(candidates, path.Clean(h))
	}
	for _, c := range candidates {
		if t := l.byFile(c); t.found() {
			t.fragment = fragment
			return t
		}
		if path.Ext(c) == "" {
			if t := l.byFile(c + ".md"); t.found() {
				t.fragment = fragment
				return t
			}
		}
	}
	// A page an earlier import brought, gone from this export, is still
	// here: the link reaches it where it is.
	for _, c := range candidates {
		if addr, ok := l.earlier[l.format.KeyFor(c)]; ok {
			return target{page: &Page{Address: addr, Title: stem(path.Base(c))}, fragment: fragment}
		}
	}

	// Obsidian writes a link as the file's name alone when that is enough to
	// find it anywhere in the vault.
	if l.obsidian || !strings.Contains(h, "/") {
		if t := l.byBaseName(from, path.Base(h)); t.found() {
			t.fragment = fragment
			return t
		}
	}
	return target{}
}

// resolveName finds what an Obsidian [[name]] names: a note by its name, or
// by its path, or a file by its name.
func (l *linker) resolveName(from *Page, name string) target {
	name = strings.TrimSpace(name)
	if name == "" {
		return target{}
	}
	for _, c := range []string{path.Clean(path.Join(from.Entry.Dir(), name)), path.Clean(name)} {
		if t := l.byFile(c); t.found() {
			return t
		}
		if t := l.byFile(c + ".md"); t.found() {
			return t
		}
	}
	if t := l.byBaseName(from, path.Base(name)); t.found() {
		return t
	}
	if ps := l.byTitle[strings.ToLower(name)]; len(ps) > 0 {
		return target{page: nearest(from, ps)}
	}
	return target{}
}

func (l *linker) byFile(p string) target {
	if strings.HasPrefix(p, "../") || p == ".." || p == "." {
		return target{}
	}
	if pg := l.byPath[p]; pg != nil {
		return target{page: pg}
	}
	if f := l.files[p]; f != nil {
		return target{file: f}
	}
	if pg := l.byFold[strings.ToLower(p)]; pg != nil {
		return target{page: pg}
	}
	if f := l.filesFold[strings.ToLower(p)]; f != nil {
		return target{file: f}
	}
	return target{}
}

// byBaseName finds a page or file by its name alone, the nearest one when
// several share it.
func (l *linker) byBaseName(from *Page, name string) target {
	key := strings.ToLower(name)
	if ps := l.byName[key]; len(ps) > 0 {
		return target{page: nearest(from, ps)}
	}
	if path.Ext(key) == "" || !readableExts[path.Ext(key)] {
		if ps := l.byStem[key]; len(ps) > 0 {
			var md []*Page
			for _, p := range ps {
				if isMarkdown(p.Entry) {
					md = append(md, p)
				}
			}
			if len(md) > 0 {
				return target{page: nearest(from, md)}
			}
		}
	}
	if fs := l.filesByName[key]; len(fs) > 0 {
		return target{file: fs[0]}
	}
	return target{}
}

func (l *linker) pageByID(id string) *Page {
	if title, ok := strings.CutPrefix(id, "title:"); ok {
		if ps := l.byTitle[strings.ToLower(title)]; len(ps) == 1 {
			return ps[0]
		}
		return nil
	}
	return l.byID[id]
}

// nearest picks, of several pages sharing a name, the one in the same folder
// as from, then the one nearest the top, as Obsidian does.
func nearest(from *Page, ps []*Page) *Page {
	if len(ps) == 1 {
		return ps[0]
	}
	sorted := append([]*Page(nil), ps...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		as, bs := a.Entry.Dir() == from.Entry.Dir(), b.Entry.Dir() == from.Entry.Dir()
		if as != bs {
			return as
		}
		if da, db := strings.Count(a.Entry.Path, "/"), strings.Count(b.Entry.Path, "/"); da != db {
			return da < db
		}
		return a.Entry.Path < b.Entry.Path
	})
	return sorted[0]
}

/* ------------------------------------------------------------ rewriting -- */

// rewritten is what rewriting one page's links did.
type rewritten struct {
	body       string
	links      int
	unresolved []LinkIssue
	// missing are images the page showed that the export does not hold.
	missing []string
	// web are images the page showed from the web, left showing from there.
	web []string
}

type edit struct {
	start, end int
	text       string
}

var parser = goldmark.New()

// imageSize is what Obsidian writes after the bar of an embedded image to
// size it: 320, or 320x200.
var imageSize = regexp.MustCompile(`^\d+(x\d+)?$`)

// wikilink is an Obsidian link: [[name]], [[name#heading]], [[name|words]],
// or ![[name]] to show it in place.
var wikilink = regexp.MustCompile(`(!?)\[\[([^\[\]\n]+?)\]\]`)

// rewrite points every link in a page's markdown at where its target landed.
//
// The body is edited where the links are rather than rendered again, so
// everything else in the page stays exactly as the export had it. A link to
// another page of the export becomes a relative link to that page's address.
// An image the export holds, or a link to one, points at the page's own copy
// of it, which files keeps; an image it cannot keep becomes a note of its
// name. A link to nothing the export holds keeps its words and loses its
// markup, and the report lists it. Links to the web stay as they are, and
// nothing inside code is touched.
func (l *linker) rewrite(ctx context.Context, from *Page, body string, files *pageFiles) (rewritten, error) {
	src := []byte(body)
	doc := parser.Parser().Parse(text.NewReader(src))

	var (
		out       rewritten
		edits     []edit
		protected [][2]int
		seen      = map[int]bool{}
		walkErr   error
	)

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.HTMLBlock:
			if lines := n.Lines(); lines.Len() > 0 {
				protected = append(protected, [2]int{lines.At(0).Start, lines.At(lines.Len() - 1).Stop})
			}
			return ast.WalkSkipChildren, nil
		case *ast.CodeSpan:
			if span, ok := inlineSpan(node, src); ok {
				protected = append(protected, span)
			}
			return ast.WalkSkipChildren, nil

		case *ast.Link:
			start, ok := offsetIn(src, node.Destination)
			if !ok || seen[start] {
				return ast.WalkContinue, nil
			}
			seen[start] = true
			destEnd := start + len(node.Destination)
			span, hasSpan := linkSpan(src, start, destEnd, false)
			if hasSpan {
				protected = append(protected, [2]int{span.start, span.end})
			}

			t := l.resolve(from, string(node.Destination))
			switch {
			case t.leave:
			case t.page != nil:
				edits = append(edits, edit{start, destEnd, l.href(from, t)})
				out.links++
			case t.file != nil:
				href, err := files.keep(ctx, t.file)
				if err != nil {
					walkErr = err
					return ast.WalkStop, nil
				}
				if href != "" {
					edits = append(edits, edit{start, destEnd, href})
				} else if hasSpan {
					edits = append(edits, span.unwrap()...)
					unkept(from, t.file)
				}
			default:
				if hasSpan {
					edits = append(edits, span.unwrap()...)
					out.unresolved = append(out.unresolved, LinkIssue{
						Page: from.Address.String(), Href: string(node.Destination),
						Text: strings.TrimSpace(string(src[span.textStart:span.textEnd])),
					})
				}
			}
			return ast.WalkContinue, nil

		case *ast.Image:
			start, ok := offsetIn(src, node.Destination)
			if !ok || seen[start] {
				return ast.WalkSkipChildren, nil
			}
			seen[start] = true
			destEnd := start + len(node.Destination)
			span, hasSpan := linkSpan(src, start, destEnd, true)
			if hasSpan {
				protected = append(protected, [2]int{span.start, span.end})
			}
			t := l.resolve(from, string(node.Destination))
			switch {
			case t.leave:
				if dest := string(node.Destination); isWebAddress(dest) {
					out.web = append(out.web, dest)
				}
			case t.page != nil:
				// A picture of a page is a link to it.
				if hasSpan {
					edits = append(edits, edit{span.start, span.end,
						"[" + escapeText(t.page.Title) + "](" + l.href(from, t) + ")"})
					out.links++
				}
			case t.file != nil:
				href, err := files.keep(ctx, t.file)
				if err != nil {
					walkErr = err
					return ast.WalkStop, nil
				}
				switch {
				case href != "":
					edits = append(edits, edit{start, destEnd, href})
				case hasSpan && t.file.scaffolding:
					edits = append(edits, edit{span.start, span.end, escapeText(string(src[span.textStart:span.textEnd]))})
				case hasSpan:
					edits = append(edits, edit{span.start, span.end, imageNote(t.file.name)})
					unkept(from, t.file)
				}
			default:
				if hasSpan {
					edits = append(edits, edit{span.start, span.end, imageNote(path.Base(string(node.Destination)))})
					out.missing = append(out.missing, string(node.Destination))
				}
			}
			return ast.WalkSkipChildren, nil

		case *ast.AutoLink:
			label := node.Label(src)
			start, ok := offsetIn(src, label)
			if !ok || start == 0 || start+len(label) >= len(src) {
				return ast.WalkContinue, nil
			}
			protected = append(protected, [2]int{start - 1, start + len(label) + 1})
			if t := l.resolve(from, string(node.URL(src))); t.page != nil {
				edits = append(edits, edit{start - 1, start + len(label) + 1,
					"[" + escapeText(t.page.Title) + "](" + l.href(from, t) + ")"})
				out.links++
			}
		}
		return ast.WalkContinue, nil
	})
	if walkErr != nil {
		return out, walkErr
	}

	// Obsidian's [[links]] are not markdown, so goldmark leaves them as text.
	// They are found by pattern, everywhere but in code and inside links
	// already handled.
	for _, m := range wikilink.FindAllSubmatchIndex(src, -1) {
		if overlaps(protected, m[0], m[1]) {
			continue
		}
		embed := m[3] > m[2]
		inner := string(src[m[4]:m[5]])
		name, words := inner, ""
		if i := strings.Index(name, "|"); i >= 0 {
			name, words = name[:i], strings.TrimSpace(name[i+1:])
		}
		heading := ""
		if i := strings.IndexAny(name, "#^"); i >= 0 {
			name, heading = name[:i], strings.TrimLeft(name[i:], "#^")
		}
		if words == "" {
			words = strings.TrimSpace(name)
			if heading != "" {
				words += " › " + heading
			}
		}

		t := l.resolveName(from, name)
		switch {
		case t.page != nil:
			if heading != "" {
				t.fragment = "#" + domain.Slugify(heading)
			}
			edits = append(edits, edit{m[0], m[1], "[" + escapeText(words) + "](" + l.href(from, t) + ")"})
			out.links++
		case t.file != nil:
			href, err := files.keep(ctx, t.file)
			if err != nil {
				return out, err
			}
			if embed && imageSize.MatchString(words) {
				words = t.file.name // ![[diagram.png|320]] sizes the picture; it is no caption
			}
			switch {
			case href != "" && embed:
				edits = append(edits, edit{m[0], m[1], "![" + escapeText(words) + "](" + href + ")"})
			case href != "":
				edits = append(edits, edit{m[0], m[1], "[" + escapeText(words) + "](" + href + ")"})
			case embed && kindOf(t.file.entry) == kindImage:
				edits = append(edits, edit{m[0], m[1], imageNote(t.file.name)})
				unkept(from, t.file)
			default:
				edits = append(edits, edit{m[0], m[1], escapeText(words)})
				unkept(from, t.file)
			}
		default:
			edits = append(edits, edit{m[0], m[1], escapeText(words)})
			out.unresolved = append(out.unresolved, LinkIssue{
				Page: from.Address.String(), Href: string(src[m[0]:m[1]]), Text: words,
			})
		}
	}

	out.body = applyEdits(body, edits)
	return out, nil
}

// href is the relative link from one page's address to a target's.
func (l *linker) href(from *Page, t target) string {
	return domain.RelativeHref(from.Address, t.page.Address) + t.fragment
}

// reportUnkept lists every file that is not a page and that no page kept,
// referred to or not: an attachment nobody linked to is still something the
// export held.
func (l *linker) reportUnkept(r *Report) {
	for _, e := range l.archive.Entries {
		f, ok := l.files[e.Path]
		if !ok || f.scaffolding || f.kept {
			continue
		}
		issue := Issue{Path: e.Path, Reason: f.refused, Page: f.page}
		if issue.Reason == "" {
			issue.Reason = skipReason(e)
		}
		if f.name != e.Name() {
			issue.Name = f.name
		}
		r.add(&r.Skipped, "skipped", issue)
	}
}

// unkept notes the first page that referred to a file without keeping it,
// for the report.
func unkept(from *Page, f *fileRef) {
	if f.page == "" {
		f.page = from.Address.String()
	}
}

// span is where a link or image sits in the source: its whole extent, and its
// words between the brackets.
type span struct {
	start, end         int
	textStart, textEnd int
}

// unwrap turns a link into its words: the markup either side goes, and what
// is between the brackets stays, edits inside it included.
func (s span) unwrap() []edit {
	return []edit{{s.start, s.textStart, ""}, {s.textEnd, s.end, ""}}
}

// linkSpan finds an inline link's extent from its destination's position.
// goldmark keeps no position for a link, but its destination is a slice of
// the source, and the brackets and parentheses around it can be walked to.
// A link written by reference has no parentheses to walk to; it is left
// alone.
func linkSpan(src []byte, destStart, destEnd int, image bool) (span, bool) {
	i := destStart - 1
	if i >= 0 && src[i] == '<' {
		i--
	}
	if i < 1 || src[i] != '(' || src[i-1] != ']' {
		return span{}, false
	}
	textEnd := i - 1
	depth := 0
	open := -1
	for j := textEnd - 1; j >= 0; j-- {
		if j > 0 && src[j-1] == '\\' {
			continue
		}
		switch src[j] {
		case ']':
			depth++
		case '[':
			if depth == 0 {
				open = j
			} else {
				depth--
			}
		}
		if open >= 0 {
			break
		}
	}
	if open < 0 {
		return span{}, false
	}
	start := open
	if image {
		if start == 0 || src[start-1] != '!' {
			return span{}, false
		}
		start--
	}

	k := destEnd
	if k < len(src) && src[k] == '>' {
		k++
	}
	for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\n') {
		k++
	}
	if k < len(src) && (src[k] == '"' || src[k] == '\'' || src[k] == '(') {
		closer := src[k]
		if closer == '(' {
			closer = ')'
		}
		k++
		for k < len(src) && !(src[k] == closer && src[k-1] != '\\') {
			k++
		}
		k++
		for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\n') {
			k++
		}
	}
	if k >= len(src) || src[k] != ')' {
		return span{}, false
	}
	return span{start: start, end: k + 1, textStart: open + 1, textEnd: textEnd}, true
}

// inlineSpan is the extent of a code span, backticks included.
func inlineSpan(n ast.Node, src []byte) ([2]int, bool) {
	first, last := -1, -1
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			if first < 0 {
				first = t.Segment.Start
			}
			last = t.Segment.Stop
		}
	}
	if first < 0 {
		return [2]int{}, false
	}
	for first > 0 && src[first-1] == '`' {
		first--
	}
	for last < len(src) && src[last] == '`' {
		last++
	}
	return [2]int{first, last}, true
}

// offsetIn reports where b starts within src, when b is a slice of src; the
// same check internal/markdown makes before it rewrites a destination.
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

func overlaps(ranges [][2]int, start, end int) bool {
	for _, r := range ranges {
		if start < r[1] && r[0] < end {
			return true
		}
	}
	return false
}

// applyEdits makes the edits, in source order. One that overlaps an earlier
// one is dropped rather than garbling the text.
func applyEdits(body string, edits []edit) string {
	if len(edits) == 0 {
		return body
	}
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var b strings.Builder
	last := 0
	for _, e := range edits {
		if e.start < last {
			continue
		}
		b.WriteString(body[last:e.start])
		b.WriteString(e.text)
		last = e.end
	}
	b.WriteString(body[last:])
	return b.String()
}

// imageNote is what an image CoDNA could not keep leaves in the text: its
// name, so a reader knows something was there.
func imageNote(name string) string {
	return "*[image: " + escapeText(name) + "]*"
}

func escapeText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '[', ']', '*', '_', '`', '<', '>':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func fragmentOf(h string) string {
	if i := strings.Index(h, "#"); i >= 0 {
		return h[i:]
	}
	return ""
}

// isWebAddress is an href that reaches out to the web rather than into the
// export.
func isWebAddress(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	return strings.HasPrefix(h, "https:") || strings.HasPrefix(h, "http:") || strings.HasPrefix(h, "//")
}

// hasScheme reports an href that starts with a URL scheme: https:, mailto:.
func hasScheme(s string) bool {
	for i, r := range s {
		switch {
		case r == ':':
			return i > 1 // one letter is a drive, not a scheme
		case unicode.IsLetter(r) || (i > 0 && (unicode.IsDigit(r) || r == '+' || r == '-' || r == '.')):
			continue
		default:
			return false
		}
	}
	return false
}
