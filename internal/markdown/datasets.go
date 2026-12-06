package markdown

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// A dashboard's data and drawing, as its page writes them (docs/adr/0036).
// Each dataset is a fenced block at the top level of the page whose info
// string is json and the dataset's name:
//
//	```json stats
//	[
//	{"day":"2026-11-05","spend":120.5},
//	{"day":"2026-11-06","spend":98}
//	]
//	```
//
// and the drawing is a page file shown with an image's markdown,
// ![Campaigns](campaigns.files/dashboard.html). Found from the AST, as
// headings are, so a block quoted inside another is not one.

// Dataset is one of a page's datasets, as the page has it.
type Dataset struct {
	Name string
	// Value is the block's text: JSON, unless someone wrote it wrong.
	Value string
	// from and to bound the block in the body, its fences included.
	from, to int
}

// Block is the fenced block the page holds the dataset in, its value as the
// page has it.
func (d Dataset) Block() string {
	fence := strings.Repeat("`", max(3, longestRun(d.Value, '`')+1))
	return fence + "json " + d.Name + "\n" + d.Value + "\n" + fence + "\n"
}

// DatasetChange is a dataset to write: Value replaces the block of that name,
// or is added at the end of the page; a nil Value takes the block out.
type DatasetChange struct {
	Name  string
	Value json.RawMessage
}

// DatasetChanges reads datasets to write from a JSON object of name to
// value, in the order it gives them, a null value taking one out:
// {"stats": [...], "old": null}.
func DatasetChanges(raw json.RawMessage) ([]DatasetChange, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, fmt.Errorf("data is an object of datasets by name, such as {\"stats\": [...]}")
	}
	var out []DatasetChange
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("data is not JSON: %w", err)
		}
		name, _ := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("the dataset %s is not JSON: %w", name, err)
		}
		if string(bytes.TrimSpace(value)) == "null" {
			value = nil
		}
		out = append(out, DatasetChange{Name: name, Value: value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("data is not JSON: %w", err)
	}
	return out, nil
}

var scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

var datasetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidDatasetName says whether name can name a dataset: letters, digits,
// - and _, up to 64, not starting with a mark.
func ValidDatasetName(name string) bool { return datasetName.MatchString(name) }

// DataHeading is the heading a page's datasets are put under when the first
// one is added.
const DataHeading = "## Data"

// Datasets are the page's datasets, in the order it has them. A name written
// twice is its first block.
func Datasets(body string) []Dataset {
	src := []byte(body)
	doc := parser.Parser().Parse(text.NewReader(src))
	var out []Dataset
	seen := map[string]bool{}
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		block, ok := n.(*ast.FencedCodeBlock)
		if !ok || block.Info == nil {
			continue
		}
		info := strings.Fields(string(block.Info.Segment.Value(src)))
		if len(info) != 2 || !strings.EqualFold(info[0], "json") || !ValidDatasetName(info[1]) || seen[info[1]] {
			continue
		}
		seen[info[1]] = true
		from := strings.LastIndexByte(body[:block.Info.Segment.Start], '\n') + 1
		start := lineEnd(body, block.Info.Segment.Stop)
		var value strings.Builder
		end := start
		for i := 0; i < block.Lines().Len(); i++ {
			line := block.Lines().At(i)
			value.Write(line.Value(src))
			end = line.Stop
		}
		to := end
		if end < len(body) && isFence(body[end:lineEnd(body, end)]) {
			to = lineEnd(body, end)
		}
		out = append(out, Dataset{
			Name: info[1], Value: strings.TrimSuffix(value.String(), "\n"),
			from: from, to: to,
		})
	}
	return out
}

// isFence says whether a line closes a fenced block: three or more backticks
// or tildes, indented by at most three spaces.
func isFence(line string) bool {
	t := strings.TrimRight(strings.TrimLeft(line, " "), " \t\n")
	if len(line)-len(strings.TrimLeft(line, " ")) > 3 || len(t) < 3 {
		return false
	}
	return strings.Trim(t, "`") == "" || strings.Trim(t, "~") == ""
}

// SetDatasets writes changes into body: each replaces the block of its name,
// in place, or is added at the end, under DataHeading when the page has no
// dataset yet. A nil Value takes the block out. Everything else in the page
// stays as it is.
func SetDatasets(body string, changes []DatasetChange) (string, error) {
	have := Datasets(body)
	byName := make(map[string]Dataset, len(have))
	for _, d := range have {
		byName[d.Name] = d
	}
	type cut struct {
		from, to int
		with     string
	}
	var cuts []cut
	var added []string
	remaining := len(have)
	done := map[string]bool{}
	for _, c := range changes {
		if !ValidDatasetName(c.Name) {
			return "", fmt.Errorf("%q cannot name a dataset: letters, digits, - and _, up to 64", c.Name)
		}
		if done[c.Name] {
			return "", fmt.Errorf("the dataset %s is given twice", c.Name)
		}
		done[c.Name] = true
		existing, ok := byName[c.Name]
		if c.Value == nil {
			if ok {
				// The blank line after it goes with it, or before it when it
				// ends the page.
				from, to := existing.from, existing.to
				switch {
				case strings.HasPrefix(body[to:], "\n"):
					to++
				case to == len(body) && strings.HasSuffix(body[:from], "\n\n"):
					from--
				}
				cuts = append(cuts, cut{from, to, ""})
				remaining--
			}
			continue
		}
		block, err := DatasetBlock(c.Name, c.Value)
		if err != nil {
			return "", err
		}
		if ok {
			cuts = append(cuts, cut{existing.from, existing.to, block})
		} else {
			added = append(added, block)
		}
	}

	// Made from the end, so each cut's offsets still hold.
	sort.Slice(cuts, func(i, j int) bool { return cuts[i].from < cuts[j].from })
	out := body
	for i := len(cuts) - 1; i >= 0; i-- {
		out = out[:cuts[i].from] + cuts[i].with + out[cuts[i].to:]
	}
	if len(added) == 0 {
		return out, nil
	}
	out = strings.TrimRight(out, "\n")
	if remaining == 0 && !hasDataHeading(out) {
		out += "\n\n" + DataHeading
	}
	if out != "" {
		out += "\n\n"
	}
	return out + strings.Join(added, "\n"), nil
}

func hasDataHeading(body string) bool {
	for _, h := range headings(body) {
		if normalizeHeading(h.Text) == normalizeHeading(DataHeading) {
			return true
		}
	}
	return false
}

// DatasetBlock is the fenced block a page holds a dataset in. Its fence is
// longer than any run of backticks in the value, so a string holding ```
// cannot close it early.
func DatasetBlock(name string, value json.RawMessage) (string, error) {
	formatted, err := FormatDataset(value)
	if err != nil {
		return "", fmt.Errorf("the dataset %s: %w", name, err)
	}
	fence := strings.Repeat("`", max(3, longestRun(formatted, '`')+1))
	return fence + "json " + name + "\n" + formatted + "\n" + fence + "\n", nil
}

// FormatDataset writes a dataset as its block holds it: an array one element
// to a line, so the page's history shows which rows changed, and anything
// else indented. The order of an object's keys is the order given.
func FormatDataset(value json.RawMessage) (string, error) {
	value = bytes.TrimSpace(value)
	if len(value) == 0 || !json.Valid(value) {
		return "", fmt.Errorf("it is not JSON")
	}
	if value[0] == '[' {
		var rows []json.RawMessage
		if err := json.Unmarshal(value, &rows); err != nil {
			return "", fmt.Errorf("it is not JSON: %w", err)
		}
		if len(rows) == 0 {
			return "[]", nil
		}
		lines := make([]string, len(rows))
		for i, row := range rows {
			var b bytes.Buffer
			if err := json.Compact(&b, row); err != nil {
				return "", err
			}
			lines[i] = b.String()
		}
		return "[\n" + strings.Join(lines, ",\n") + "\n]", nil
	}
	var b bytes.Buffer
	if err := json.Indent(&b, value, "", "  "); err != nil {
		return "", err
	}
	return b.String(), nil
}

func longestRun(s string, c byte) int {
	longest, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

/* -------------------------------------------------------------- drawing -- */

// Drawing is where a page shows a dashboard: an image whose href is an HTML
// file, on a line of its own.
type Drawing struct {
	Alt  string
	Href string
	// hrefAt is where Href is written in the body.
	hrefAt int
}

// Drawings are the dashboards a page shows, in order: images at its top
// level whose href ends in .html, with nothing else in their paragraph.
func Drawings(body string) []Drawing {
	src := []byte(body)
	doc := parser.Parser().Parse(text.NewReader(src))
	var out []Drawing
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		p, ok := n.(*ast.Paragraph)
		if !ok || p.Lines().Len() == 0 {
			continue
		}
		img, ok := p.FirstChild().(*ast.Image)
		if !ok || img.NextSibling() != nil {
			continue
		}
		href := string(img.Destination)
		if !IsDrawingHref(href) {
			continue
		}
		from, to := p.Lines().At(0).Start, p.Lines().At(p.Lines().Len()-1).Stop
		// The href as written follows the alt text's "](" .
		at := strings.Index(body[from:to], "]("+href)
		if at < 0 {
			at = strings.Index(body[from:to], "](<"+href+">")
			if at >= 0 {
				at++
			}
		}
		if at < 0 {
			continue
		}
		out = append(out, Drawing{Alt: inlineText(img, src), Href: href, hrefAt: from + at + 2})
	}
	return out
}

// IsDrawingHref says whether an image's href names an HTML file of a page,
// which a page shows as a dashboard: a relative href, ending in .html.
func IsDrawingHref(href string) bool {
	h := strings.TrimSpace(href)
	if h == "" || strings.HasPrefix(h, "//") || scheme.MatchString(h) {
		return false
	}
	if cut := strings.IndexAny(h, "?#"); cut >= 0 {
		h = h[:cut]
	}
	return strings.HasSuffix(strings.ToLower(h), ".html")
}

// SetDrawing points the page's first dashboard at href, or, on a page that
// shows none, adds it: before its datasets, or at the end.
func SetDrawing(body, alt, href string) string {
	if drawings := Drawings(body); len(drawings) > 0 {
		d := drawings[0]
		return body[:d.hrefAt] + href + body[d.hrefAt+len(d.Href):]
	}
	line := DrawingLine(alt, href)
	if sets := Datasets(body); len(sets) > 0 {
		at := sets[0].from
		for _, h := range headings(body) {
			if normalizeHeading(h.Text) == normalizeHeading(DataHeading) && h.lineStart < at {
				at = h.lineStart
			}
		}
		return body[:at] + line + "\n\n" + body[at:]
	}
	trimmed := strings.TrimRight(body, "\n")
	if trimmed == "" {
		return line + "\n"
	}
	return trimmed + "\n\n" + line + "\n"
}

// RepointDrawing points the page's dashboard that shows old at href, and
// leaves every other one as it is. A page that shows no such drawing is
// returned unchanged.
func RepointDrawing(body, old, href string) string {
	for _, d := range Drawings(body) {
		if d.Href == old {
			return body[:d.hrefAt] + href + body[d.hrefAt+len(d.Href):]
		}
	}
	return body
}

// DrawingLine is the markdown that shows a dashboard: its title as the
// image's alt text.
func DrawingLine(alt, href string) string {
	alt = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "\n", " ").Replace(strings.TrimSpace(alt))
	return "![" + alt + "](" + href + ")"
}
