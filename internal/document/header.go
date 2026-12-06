package document

import (
	"encoding/json"
	"reflect"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// fromHeader is what a --- block at the top of a page's text said, and the
// text without it (docs/adr/0049).
type fromHeader struct {
	front markdown.Frontmatter
	body  string
}

// takeHeader takes a frontmatter block off the top of a page's text, or is
// nil when the text keeps what is at its top.
//
// A page's text never starts with its frontmatter: written there, by a person
// in the editor or by an AI tool, it is taken off and kept as the page's
// frontmatter, as an import does with a file's. Without strict, a block whose
// YAML does not read stays in the text: three dashes, a line and three dashes
// are also a rule, a sentence and a heading. With strict, the editor's way,
// the block is the frontmatter as the person wrote it, so a broken one is an
// error to show them, and no block is frontmatter with nothing in it.
//
// Raw is never touched: its text is evidence, kept as it came.
func takeHeader(space domain.Space, content string, strict bool) (*fromHeader, error) {
	if space.Immutable() {
		return nil, nil
	}
	fm, body, found, err := markdown.TakeHeader(content)
	switch {
	case found && err == nil:
		return &fromHeader{front: fm, body: body}, nil
	case found && strict:
		return nil, domain.Invalid("nothing was saved: the frontmatter at the top of the page %s", err)
	case strict:
		return &fromHeader{front: markdown.Frontmatter{Extra: map[string]any{}}, body: content}, nil
	}
	return nil, nil
}

// withHeader is a page's frontmatter when a block at its top was taken off
// and the frontmatter was also given on its own: the two together, the
// block's keys over the others.
func withHeader(given map[string]any, block map[string]any) map[string]any {
	out := make(map[string]any, len(given)+len(block))
	for k, v := range given {
		out[k] = v
	}
	for k, v := range block {
		out[k] = v
	}
	return out
}

// sameJSON says two encodings of frontmatter hold the same keys and values.
// The one read back from the database is Postgres's own spelling of it, so
// comparing the bytes would call every save a change.
func sameJSON(a, b json.RawMessage) bool {
	if string(a) == string(b) {
		return true
	}
	return reflect.DeepEqual(decodeJSONMap(a), decodeJSONMap(b))
}
