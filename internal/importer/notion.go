package importer

import (
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/markdown"
)

// notion reads Notion's "Markdown & CSV" export.
//
// Every page is a file named for its title and its id, "Plans 1a2b…6f.md",
// and its subpages sit in a folder of the same name. A database is a CSV of
// its rows -- twice, once as the view showed it and once whole, "_all.csv" --
// and a folder of the rows' own pages. Links between pages are relative paths
// to those files, with the spaces escaped; a link pasted from the browser is
// a notion.so URL ending in the page's id.
type notion struct{}

// notionName is a file or folder name ending in a Notion page id.
var notionName = regexp.MustCompile(`^(.*?)\s*([0-9a-f]{32})$`)

// notionURLID is the page id at the end of a notion.so link, with or without
// the dashes of a UUID.
var notionURLID = regexp.MustCompile(`([0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12})$`)

func isNotion(a *Archive) bool {
	pages, ided := 0, 0
	for _, e := range a.Entries {
		if e.Ext() != ".md" && e.Ext() != ".csv" {
			continue
		}
		pages++
		if _, id := notionSplit(strings.TrimSuffix(stem(e.Name()), "_all")); id != "" {
			ided++
		}
	}
	return ided > 0 && ided*2 >= pages
}

// notionSplit separates a name from the id Notion appended to it.
func notionSplit(name string) (title, id string) {
	m := notionName.FindStringSubmatch(name)
	if m == nil {
		return name, ""
	}
	title = strings.TrimSpace(m[1])
	if title == "" {
		title = "Untitled"
	}
	return title, m[2]
}

func (notion) Name() string { return "notion" }

func (notion) Build(a *Archive, r *Report) (*Node, error) {
	root := newRoot()
	for _, e := range a.Entries {
		parent := root
		if dir := e.Dir(); dir != "" {
			for _, seg := range strings.Split(dir, "/") {
				name, _ := notionSplit(seg)
				parent = parent.child(seg, name)
			}
		}

		name := stem(e.Name())
		switch {
		case e.Ext() == ".md":
			title, id := notionSplit(name)
			n := parent.child(name, title)
			if n.Page != nil {
				r.add(&r.Ignored, "ignored", Issue{Path: e.Path, Reason: "a second copy of a page"})
				continue
			}
			n.Page = &Page{Key: keyOr(id, e.Path), Entry: e, Title: title, IDs: nonEmpty(id), Node: n}

		case e.Ext() == ".csv":
			// A database comes as two tables. The one ending in _all holds
			// every row; the other only what the view showed. The whole one
			// is kept, and the page key is the database's either way.
			base := strings.TrimSuffix(name, "_all")
			whole := base != name
			title, id := notionSplit(base)
			n := parent.child(base, title)
			switch {
			case n.Page == nil:
				n.Page = &Page{Key: keyOr(id, e.Path), Entry: e, Title: title, IDs: nonEmpty(id), Node: n}
			case whole && n.Page.Entry.Ext() == ".csv":
				r.add(&r.Ignored, "ignored", Issue{Path: n.Page.Entry.Path,
					Reason: "the database as its view showed it; the whole table was imported"})
				n.Page.Aliases = append(n.Page.Aliases, n.Page.Entry)
				n.Page.Entry = e
			case n.Page.Entry.Ext() == ".csv":
				r.add(&r.Ignored, "ignored", Issue{Path: e.Path,
					Reason: "the database as its view showed it; the whole table was imported"})
				n.Page.Aliases = append(n.Page.Aliases, e)
			default:
				// A page and a database of the same name and id: keep both.
				c := parent.child(base+".csv", title)
				c.Page = &Page{Key: keyOr(id, e.Path) + ".csv", Entry: e, Title: title, Node: c}
			}

		case kindOf(e) == kindReadable:
			// A file attached to a page that a converter can read -- a PDF,
			// a Word document -- is a page in its own right.
			n := parent.child(e.Name(), stem(e.Name()))
			n.Page = &Page{Key: e.Path, Entry: e, Title: stem(e.Name()), Node: n}
		}
		// Images and other files are attachments, which the import lists
		// once it knows which pages use them.
	}
	sortTree(root)
	return root, nil
}

func (notion) Convert(a *Archive, p *Page, data []byte) (ingest.Converted, error) {
	if p.Entry.Ext() != ".md" {
		return convertFile(p.Entry, data, p.Title)
	}
	converted, err := ingest.Convert(data, p.Entry.Name())
	if err != nil {
		return converted, err
	}
	// The heading carries the title exactly; the file name has lost what a
	// file name cannot hold, and may be cut short.
	if h := markdown.FirstHeading(converted.Markdown); h != "" {
		converted.Title = h
	} else {
		converted.Title = p.Title
	}
	return converted, nil
}

func (notion) PageID(href string) string {
	u, err := url.Parse(href)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "notion.so" && !strings.HasSuffix(host, ".notion.so") && !strings.HasSuffix(host, ".notion.site") {
		return ""
	}
	if m := notionURLID.FindStringSubmatch(strings.ToLower(strings.TrimRight(u.Path, "/"))); m != nil {
		return strings.ReplaceAll(m[1], "-", "")
	}
	// A link to a block names the page in the query: notion.so/x?p=<id>.
	if p := u.Query().Get("p"); p != "" {
		if m := notionURLID.FindStringSubmatch(strings.ToLower(p)); m != nil {
			return strings.ReplaceAll(m[1], "-", "")
		}
	}
	return ""
}

// DefaultFolder names the import after the workspace's one top page, when
// there is one, and "notion" otherwise.
func (notion) DefaultFolder(a *Archive) string {
	tops := map[string]bool{}
	for _, e := range a.Entries {
		first, _, _ := strings.Cut(e.Path, "/")
		first = strings.TrimSuffix(strings.TrimSuffix(first, ".md"), ".csv")
		tops[first] = true
	}
	if len(tops) == 1 {
		for t := range tops {
			name, _ := notionSplit(t)
			return name
		}
	}
	if a.Root != "" {
		if name, _ := notionSplit(a.Root); !strings.HasPrefix(strings.ToLower(name), "export-") {
			return name
		}
	}
	return "Notion"
}

func (notion) KeyFor(p string) string {
	base := strings.TrimSuffix(stem(path.Base(p)), "_all")
	_, id := notionSplit(base)
	return keyOr(id, p)
}

func keyOr(id, fallback string) string {
	if id != "" {
		return id
	}
	return fallback
}

func nonEmpty(ids ...string) []string {
	var out []string
	for _, id := range ids {
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}
