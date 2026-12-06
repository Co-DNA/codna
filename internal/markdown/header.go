package markdown

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
)

// A page's frontmatter can be written at the top of its text, between two
// --- lines, as an Obsidian note or a Jekyll page has it (docs/adr/0049).
// CoDNA keeps it apart from the text: the block is taken off when the page
// is saved and kept as the page's frontmatter, and the editor puts it back
// at the top while the page is written. These are the two halves of that.

// ErrNotProperties is a block between --- lines whose YAML is not a list of
// keys and values: a lone sentence, or a list.
var ErrNotProperties = errors.New("is not a list of keys and values (key: value, one to a line)")

// yamlAt is where the YAML library says an error is, "[line:column] what".
var yamlAt = regexp.MustCompile(`^\[(\d+):\d+\]\s*(.*)$`)

// SplitHeader finds a frontmatter block at the very top of text: a first
// line that is ---, and the next line that is --- too. It returns the YAML
// between them and the text after, less the one blank line that usually
// follows. Without such a block, ok is false and body is text as it was.
//
// It says nothing of whether the YAML is any good; TakeHeader does.
func SplitHeader(text string) (yamlText, body string, ok bool) {
	open := strings.TrimPrefix(text, utf8BOM)
	nl := strings.IndexByte(open, '\n')
	if nl < 0 || !isHeaderFence(open[:nl]) {
		return "", text, false
	}
	start := nl + 1
	for at := start; at < len(open); {
		end := strings.IndexByte(open[at:], '\n')
		line, next := open[at:], len(open)
		if end >= 0 {
			line, next = open[at:at+end], at+end+1
		}
		if isHeaderFence(line) {
			body = open[next:]
			if strings.HasPrefix(body, "\r\n") {
				body = body[2:]
			} else {
				body = strings.TrimPrefix(body, "\n")
			}
			return open[start:at], body, true
		}
		at = next
	}
	return "", text, false
}

// isHeaderFence is a line that is --- and nothing else but trailing space.
func isHeaderFence(line string) bool { return strings.TrimRight(line, " \t\r") == fence }

// ParseHeader reads the YAML of a frontmatter block. It has to be keys and
// values, or nothing at all, which is frontmatter with nothing in it.
//
// The line numbers in an error are the page's own, counting the --- line
// above the YAML as line 1, so a person can find the line it means.
func ParseHeader(yamlText string) (Frontmatter, error) {
	return ParseProperties("\n" + yamlText)
}

// ParseProperties is ParseHeader for YAML given on its own, not in a page,
// whose line numbers are its own.
func ParseProperties(yamlText string) (Frontmatter, error) {
	var v any
	if err := readYAML(yamlText, &v); err != nil {
		var refused *notPlainError
		if errors.As(err, &refused) {
			return Frontmatter{}, refused
		}
		msg := yaml.FormatError(err, false, false)
		if m := yamlAt.FindStringSubmatch(msg); m != nil {
			return Frontmatter{}, fmt.Errorf("is not valid YAML on line %s: %s", m[1], m[2])
		}
		return Frontmatter{}, fmt.Errorf("is not valid YAML: %s", msg)
	}
	switch m := v.(type) {
	case nil:
		return Frontmatter{Extra: map[string]any{}}, nil
	case map[string]any:
		return fromMap(m), nil
	case map[any]any:
		named := make(map[string]any, len(m))
		for k, val := range m {
			named[fmt.Sprint(k)] = val
		}
		return fromMap(named), nil
	}
	return Frontmatter{}, ErrNotProperties
}

// TakeHeader takes a frontmatter block off the top of text. found says text
// opens with --- lines; err that the YAML between them could not be read as
// frontmatter, and then body is text as it was.
func TakeHeader(text string) (fm Frontmatter, body string, found bool, err error) {
	yamlText, rest, ok := SplitHeader(text)
	if !ok {
		return Frontmatter{}, text, false, nil
	}
	fm, err = ParseHeader(yamlText)
	if err != nil {
		return Frontmatter{}, text, true, err
	}
	return fm, rest, true, nil
}

// HeaderBlock writes a page's frontmatter as the block TakeHeader takes off:
// a --- line, the YAML, a --- line and a blank line, so that the block and
// the text after it are taken apart again exactly. A page with no
// frontmatter has no block.
//
// It is CoDNA's own form of the YAML, not what was typed: keys in order and
// no comments, since only the values are kept. It keeps to how frontmatter is
// usually written, though: a short list on its key's line, a date as a date.
func HeaderBlock(extra map[string]any) string {
	y := ExtraYAML(extra)
	if y == "" {
		return ""
	}
	return fence + "\n" + y + fence + "\n\n"
}

// ExtraYAML is a page's frontmatter as YAML, keys in order so it reads the
// same every time, or "" when it has none.
func ExtraYAML(extra map[string]any) string {
	var b strings.Builder
	for _, k := range sortedKeys(extra) {
		v := plain(extra[k])
		if line, ok := shortLine(k, v); ok {
			b.WriteString(line)
			continue
		}
		out, err := yaml.MarshalWithOptions(yaml.MapSlice{{Key: k, Value: v}}, yaml.IndentSequence(true))
		if err != nil {
			continue
		}
		b.Write(out)
	}
	return b.String()
}

var (
	// plainKey is a key YAML needs no quotes for.
	plainKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	// plainDate is a date, or a date and time, as people write them.
	plainDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}([Tt ]\d{2}:\d{2}(:\d{2}(\.\d+)?)?([Zz]|[+-]\d{2}:?\d{2})?)?$`)
)

// shortLine writes the two values the library writes otherwise than people
// do: a date, which it quotes lest another reader take it for a date (the
// one people meant), and a short list of plain values, which it puts an item
// to a line. Both read back the same here, as text and as a list.
func shortLine(k string, v any) (string, bool) {
	if !plainKey.MatchString(k) {
		return "", false
	}
	switch t := v.(type) {
	case string:
		if plainDate.MatchString(t) {
			return k + ": " + t + "\n", true
		}
	case []any:
		if len(t) == 0 || len(t) > 8 {
			return "", false
		}
		for _, item := range t {
			switch item.(type) {
			case string, int64, uint64, float64, bool:
			default:
				return "", false
			}
		}
		out, err := yaml.MarshalWithOptions(t, yaml.Flow(true))
		if err != nil || len(out) > 80 || strings.Count(string(out), "\n") > 1 {
			return "", false
		}
		return k + ": " + string(out), true
	}
	return "", false
}

// plain readies a value decoded from JSON for YAML: maps with their keys in
// order, and whole numbers as whole numbers. JSON hands back every number as
// a float, which YAML would write as 2026.0.
func plain(v any) any {
	switch t := v.(type) {
	case map[string]any:
		ordered := make(yaml.MapSlice, 0, len(t))
		for _, k := range sortedKeys(t) {
			ordered = append(ordered, yaml.MapItem{Key: k, Value: plain(t[k])})
		}
		return ordered
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = plain(item)
		}
		return out
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1<<53 {
			return int64(t)
		}
		return t
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n
		}
		if n, err := strconv.ParseUint(string(t), 10, 64); err == nil {
			return n
		}
		if f, err := t.Float64(); err == nil {
			return f
		}
		return string(t)
	}
	return v
}
