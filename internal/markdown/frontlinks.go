package markdown

import (
	"sort"

	"github.com/Co-DNA/codna/internal/domain"
)

// A page's frontmatter can hold links, as an Obsidian note's often does
// (company: "[Evex](../evex.md)"). They are the page's links as much as the
// ones in its text: they make edges and backlinks, a move rebases them, and
// a link fixed or dropped after its target moved is fixed there too
// (docs/adr/0049). Each string value, at any depth, is read as markdown.

// ExtractPageLinks is ExtractLinks over a page's text and every string in its
// frontmatter, one entry an href, sorted.
func ExtractPageLinks(source domain.Address, body string, front map[string]any) []Link {
	links := ExtractLinks(source, body)
	var texts []string
	collectStrings(front, &texts)
	if len(texts) == 0 {
		return links
	}
	byHref := make(map[string]*Link, len(links))
	for i := range links {
		byHref[links[i].Href] = &links[i]
	}
	for _, s := range texts {
		for _, l := range ExtractLinks(source, s) {
			if seen, ok := byHref[l.Href]; ok {
				seen.Occurrences += l.Occurrences
				continue
			}
			l := l
			byHref[l.Href] = &l
		}
	}
	out := make([]Link, 0, len(byHref))
	for _, l := range byHref {
		out = append(out, *l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Href < out[j].Href })
	return out
}

// MapFrontmatterStrings is front with f applied to every string value, at
// any depth, and whether any came out different. front is not changed.
func MapFrontmatterStrings(front map[string]any, f func(string) (string, error)) (map[string]any, bool, error) {
	if len(front) == 0 {
		return front, false, nil
	}
	changed := false
	var walk func(v any) (any, error)
	walk = func(v any) (any, error) {
		switch t := v.(type) {
		case string:
			out, err := f(t)
			if err != nil {
				return nil, err
			}
			if out != t {
				changed = true
			}
			return out, nil
		case map[string]any:
			m := make(map[string]any, len(t))
			for k, item := range t {
				out, err := walk(item)
				if err != nil {
					return nil, err
				}
				m[k] = out
			}
			return m, nil
		case []any:
			list := make([]any, len(t))
			for i, item := range t {
				out, err := walk(item)
				if err != nil {
					return nil, err
				}
				list[i] = out
			}
			return list, nil
		}
		return v, nil
	}
	out, err := walk(front)
	if err != nil {
		return nil, false, err
	}
	return out.(map[string]any), changed, nil
}

// collectStrings gathers every string value, in key order so the result is
// the same every time.
func collectStrings(v any, out *[]string) {
	switch t := v.(type) {
	case string:
		*out = append(*out, t)
	case map[string]any:
		for _, k := range sortedKeys(t) {
			collectStrings(t[k], out)
		}
	case []any:
		for _, item := range t {
			collectStrings(item, out)
		}
	}
}
