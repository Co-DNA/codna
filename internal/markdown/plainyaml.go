package markdown

import (
	"fmt"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/token"
)

// The limits on what frontmatter's YAML may be, beyond being YAML. What
// people write is nowhere near either.
const (
	// maxYAMLDepth is how deep it may nest: a list in a map in a list.
	maxYAMLDepth = 64
	// maxYAMLKeys is how many keys one map may hold.
	maxYAMLKeys = 1000
)

// readYAML reads frontmatter's YAML into v, after checking it is plain.
//
// Frontmatter arrives from anyone: a person, an AI tool, a file in an import.
// Three things YAML allows make a little of it cost the server all it has,
// so none is read:
//
//   - A value named once (&name) and used again (*name, or merged with <<).
//     Each use can hold two uses of another, so nine lines unfold to tens of
//     gigabytes: cheap to read, since the values are shared, and fatal to
//     write out as JSON, which the page's frontmatter is kept as. Merging
//     copies instead of sharing, and costs as much while reading.
//   - Nesting without end. The library refuses past ten thousand levels, but
//     the time it takes to get there grows with the square of the depth:
//     seconds for a hundred kilobytes, hours for a page of the largest size.
//   - One map of a great many keys, which the library also reads in time
//     that grows with the square of their number: five seconds for eighty
//     thousand keys, minutes for a page of the largest size. Many maps, or
//     a list of any length, are read in proportion to their size.
//
// The check reads the tokens, which takes time in proportion to the text and
// knows a quoted "&" from an anchor. What passes it is read in proportion to
// its size too.
func readYAML(text string, v any) error {
	if err := plainYAML(text); err != nil {
		return err
	}
	return yaml.Unmarshal([]byte(text), v)
}

// PlainValues holds frontmatter given as values, not as YAML, to the limits
// readYAML holds YAML to: nesting and the keys of one map. Values cannot name
// one another, so the first of readYAML's three does not arise; the other two
// cost as much when the values are written out as YAML as when YAML is read,
// since each level is indented under the last. Its error's text follows "the
// frontmatter".
func PlainValues(extra map[string]any) error {
	return plainValue(extra, 1)
}

func plainValue(v any, depth int) error {
	switch v := v.(type) {
	case map[string]any:
		if depth > maxYAMLDepth {
			return &notPlainError{fmt.Sprintf("nests more than %d levels deep", maxYAMLDepth)}
		}
		if len(v) > maxYAMLKeys {
			return &notPlainError{fmt.Sprintf("holds more than %d keys in one map", maxYAMLKeys)}
		}
		for _, item := range v {
			if err := plainValue(item, depth+1); err != nil {
				return err
			}
		}
	case []any:
		if depth > maxYAMLDepth {
			return &notPlainError{fmt.Sprintf("nests more than %d levels deep", maxYAMLDepth)}
		}
		for _, item := range v {
			if err := plainValue(item, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// notPlainError is frontmatter readYAML refused before reading it. Its text
// follows "the frontmatter", as the errors of ParseProperties do.
type notPlainError struct{ msg string }

func (e *notPlainError) Error() string { return e.msg }

// plainYAML says whether YAML names a value to use again, nests deeper than
// maxYAMLDepth, or holds more than maxYAMLKeys keys in one map.
//
// It follows the structure by the tokens alone, which is rougher than the
// parser and errs towards counting more: a map's keys are the keys at one
// column until something to their left ends it, and a flow collection ([ ],
// { }) is counted by its brackets.
func plainYAML(text string) error {
	// The blocks the current line is in: for each, the column of its keys or
	// of its "-", and how many keys it has had. A list written at its key's
	// own column shares that key's level.
	type block struct{ col, keys int }
	var blocks []block
	// The flow collections it is in: the keys so far of a { }, or -1 for [ ].
	var flows []int

	at := func(col int) *block {
		for len(blocks) > 0 && blocks[len(blocks)-1].col > col {
			blocks = blocks[:len(blocks)-1]
		}
		if len(blocks) == 0 || blocks[len(blocks)-1].col != col {
			blocks = append(blocks, block{col: col})
		}
		return &blocks[len(blocks)-1]
	}
	key := func(tk *token.Token) int {
		if len(flows) > 0 {
			if top := len(flows) - 1; flows[top] >= 0 {
				flows[top]++
				return flows[top]
			}
			return 0
		}
		// The key is what stands before the ":" on its line, back to the
		// "-" or the ":" before it: one word, or several tokens ("[a, b]:").
		first := tk
		if tk.Type == token.MappingValueType {
			for p := tk.Prev; p != nil && p.Position.Line == tk.Position.Line &&
				p.Type != token.SequenceEntryType && p.Type != token.MappingValueType; p = p.Prev {
				first = p
			}
		}
		b := at(first.Position.Column)
		b.keys++
		return b.keys
	}

	for _, tk := range lexer.Tokenize(text) {
		keys := 0
		switch tk.Type {
		case token.AnchorType, token.AliasType:
			return &notPlainError{fmt.Sprintf("names a value to use it again on line %d (%s%s): "+
				"anchors and aliases are not read here, so write the value out where it is used, "+
				"or put it in quotes if the %s is part of some text",
				tk.Position.Line, tk.Value, nextValue(tk), tk.Value)}
		case token.MergeKeyType:
			return &notPlainError{fmt.Sprintf("merges another value in on line %d (<<): "+
				"merge keys are not read here, so write the keys out", tk.Position.Line)}
		case token.SequenceStartType:
			flows = append(flows, -1)
		case token.MappingStartType:
			flows = append(flows, 0)
		case token.SequenceEndType, token.MappingEndType:
			if len(flows) > 0 {
				flows = flows[:len(flows)-1]
			}
		case token.SequenceEntryType:
			if len(flows) == 0 {
				at(tk.Position.Column)
			}
		case token.MappingValueType, token.MappingKeyType:
			keys = key(tk)
		}
		if keys > maxYAMLKeys {
			return &notPlainError{fmt.Sprintf("holds more than %d keys in one map, on line %d", maxYAMLKeys, tk.Position.Line)}
		}
		if len(blocks)+len(flows) > maxYAMLDepth {
			return &notPlainError{fmt.Sprintf("nests more than %d levels deep on line %d", maxYAMLDepth, tk.Position.Line)}
		}
	}
	return nil
}

// nextValue is the name after an anchor's & or an alias's *, to show.
func nextValue(tk *token.Token) string {
	if tk.Next == nil || tk.Next.Position.Line != tk.Position.Line {
		return "…"
	}
	name := []rune(tk.Next.Value)
	if len(name) > 20 {
		return string(name[:20]) + "…"
	}
	return string(name)
}
