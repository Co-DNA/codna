package markdown_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

func TestSplitHeader(t *testing.T) {
	cases := []struct {
		name, text, yaml, body string
		ok                     bool
	}{
		{"a block and a body", "---\nowner: ops\n---\n\n# Title\n", "owner: ops\n", "# Title\n", true},
		{"no blank line after", "---\nowner: ops\n---\n# Title\n", "owner: ops\n", "# Title\n", true},
		{"only one blank line is the block's", "---\na: 1\n---\n\n\nText", "a: 1\n", "\nText", true},
		{"an empty block", "---\n---\nText", "", "Text", true},
		{"nothing after", "---\na: 1\n---", "a: 1\n", "", true},
		{"windows line endings", "---\r\na: 1\r\n---\r\n\r\nText\r\n", "a: 1\r\n", "Text\r\n", true},
		{"trailing spaces on a fence", "--- \na: 1\n---  \nText", "a: 1\n", "Text", true},
		{"a byte order mark", "\xef\xbb\xbf---\na: 1\n---\nText", "a: 1\n", "Text", true},
		{"no closing fence", "---\nText under a rule\n", "", "---\nText under a rule\n", false},
		{"not at the top", "Text\n---\na: 1\n---\n", "", "Text\n---\na: 1\n---\n", false},
		{"a longer rule is not a fence", "----\na: 1\n----\n", "", "----\na: 1\n----\n", false},
		{"a lone rule", "---", "", "---", false},
		{"the closing fence is the first one", "---\na: 1\n---\nb\n---\n", "a: 1\n", "b\n---\n", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			y, body, ok := markdown.SplitHeader(c.text)
			if ok != c.ok || y != c.yaml || body != c.body {
				t.Errorf("SplitHeader(%q) = %q, %q, %t; want %q, %q, %t", c.text, y, body, ok, c.yaml, c.body, c.ok)
			}
		})
	}
}

func TestTakeHeader(t *testing.T) {
	t.Run("keys CoDNA owns go to their fields, the rest is kept", func(t *testing.T) {
		fm, body, found, err := markdown.TakeHeader("---\ntitle: Laptop setup\ntags: [it, onboarding]\nstatus: draft\nowner: ops\nreviewed: 2026-01-02\n---\n\nBody\n")
		if err != nil || !found {
			t.Fatalf("found %t, err %v", found, err)
		}
		if body != "Body\n" {
			t.Errorf("body = %q", body)
		}
		if fm.Title != "Laptop setup" || fm.Status != "draft" || !reflect.DeepEqual(fm.Tags, []string{"it", "onboarding"}) {
			t.Errorf("fields = %q %q %v", fm.Title, fm.Status, fm.Tags)
		}
		want := map[string]any{"owner": "ops", "reviewed": "2026-01-02"}
		if !reflect.DeepEqual(fm.Extra, want) {
			t.Errorf("extra = %#v, want %#v", fm.Extra, want)
		}
	})

	t.Run("an empty block is frontmatter with nothing in it", func(t *testing.T) {
		fm, body, found, err := markdown.TakeHeader("---\n---\nBody")
		if err != nil || !found || body != "Body" || len(fm.Extra) != 0 || fm.Extra == nil {
			t.Errorf("fm %#v, body %q, found %t, err %v", fm, body, found, err)
		}
	})

	t.Run("a rule, a sentence and a rule are not frontmatter", func(t *testing.T) {
		text := "---\nA sentence under a rule.\n---\nMore"
		_, body, found, err := markdown.TakeHeader(text)
		if !found || !errors.Is(err, markdown.ErrNotProperties) || body != text {
			t.Errorf("found %t, err %v, body %q", found, err, body)
		}
	})

	t.Run("broken YAML says which line of the page", func(t *testing.T) {
		_, body, found, err := markdown.TakeHeader("---\nowner: ops\nlist: [unclosed\n---\nBody")
		if !found || err == nil {
			t.Fatalf("found %t, err %v", found, err)
		}
		// The --- line is the page's line 1, so the broken line is 3.
		if !strings.Contains(err.Error(), "on line 3:") {
			t.Errorf("error %q does not name line 3", err)
		}
		if body != "---\nowner: ops\nlist: [unclosed\n---\nBody" {
			t.Errorf("body = %q, want the text as it was", body)
		}
	})

	t.Run("no block", func(t *testing.T) {
		_, body, found, err := markdown.TakeHeader("# Title\n")
		if found || err != nil || body != "# Title\n" {
			t.Errorf("found %t, err %v, body %q", found, err, body)
		}
	})
}

// The editor puts the block back at the top of the text and saves it again:
// whatever the frontmatter holds has to come back the same, including what
// it held as JSON in the database.
func TestHeaderBlockRoundTrip(t *testing.T) {
	stored := `{"owner":"ops","reviewed":2026,"ratio":1.5,"code":"007","flag":true,"on":"yes",` +
		`"when":"2026-01-02","at":"2026-01-02T10:00:00Z","none":null,"aliases":["x","y"],` +
		`"nested":{"b":"two","a":1},"long":["one","two","three","four","five","six","seven","eight","nine"],` +
		`"mixed":[1,{"a":"b"}],"note":"two\nlines","big":9007199254740993,"empty":"","odd key":"v"}`
	extra := map[string]any{}
	if err := json.Unmarshal([]byte(stored), &extra); err != nil {
		t.Fatal(err)
	}

	block := markdown.HeaderBlock(extra)
	if !strings.HasPrefix(block, "---\n") || !strings.HasSuffix(block, "---\n\n") {
		t.Fatalf("block = %q", block)
	}
	if !strings.Contains(block, "reviewed: 2026\n") {
		t.Errorf("a whole number came back as %q", block)
	}
	if strings.Index(block, "aliases") > strings.Index(block, "owner") {
		t.Errorf("keys are not in order:\n%s", block)
	}
	// Written as people write frontmatter: a short list on its line, a date
	// as a date, quotes only where the value would read as something else.
	for _, line := range []string{"aliases: [x, \"y\"]\n", "when: 2026-01-02\n", "code: \"007\"\n", "\"on\": \"yes\"\n"} {
		if !strings.Contains(block, line) {
			t.Errorf("block has no %q:\n%s", line, block)
		}
	}

	fm, body, found, err := markdown.TakeHeader(block + "Body")
	if err != nil || !found || body != "Body" {
		t.Fatalf("found %t, err %v, body %q", found, err, body)
	}
	again, _ := json.Marshal(fm.Extra)
	var a, b map[string]any
	_ = json.Unmarshal([]byte(stored), &a)
	_ = json.Unmarshal(again, &b)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("round trip changed it:\n%s\n%s", stored, again)
	}

	if markdown.HeaderBlock(nil) != "" || markdown.HeaderBlock(map[string]any{}) != "" {
		t.Error("no frontmatter should write no block")
	}
}

// Links in a page's frontmatter are its links too (docs/adr/0049).
func TestExtractPageLinks(t *testing.T) {
	src := domain.Address{Space: domain.SpaceWiki, Path: "sales/contacts", Slug: "ia"}
	front := map[string]any{
		"company": []any{"[Evex](../../evex.md)", "[New Hospitals](../../new-hospitals.md)"},
		"email":   "ia@example.com",
		"nested":  map[string]any{"see": "the [runbook](../../ops/runbook.md) first"},
		"site":    "https://example.com",
	}
	links := markdown.InternalLinks(markdown.ExtractPageLinks(src, "Met at [Evex](../../evex.md).\n", front))
	got := map[string]int{}
	for _, l := range links {
		got[l.Target.String()] = l.Occurrences
	}
	want := map[string]int{"wiki:evex": 2, "wiki:new-hospitals": 1, "wiki:ops/runbook": 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("links = %v, want %v", got, want)
	}
	if len(markdown.ExtractPageLinks(src, "No links.", nil)) != 0 {
		t.Error("links out of nothing")
	}
}

func TestMapFrontmatterStrings(t *testing.T) {
	front := map[string]any{"a": "[x](x.md)", "b": []any{"[x](x.md)", 2.0}, "c": map[string]any{"d": "plain"}}
	out, changed, err := markdown.MapFrontmatterStrings(front, func(s string) (string, error) {
		return markdown.ReplaceLinkHref(s, "x.md", "y.md"), nil
	})
	if err != nil || !changed {
		t.Fatalf("changed %t, err %v", changed, err)
	}
	want := map[string]any{"a": "[x](y.md)", "b": []any{"[x](y.md)", 2.0}, "c": map[string]any{"d": "plain"}}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("out = %#v", out)
	}
	if front["a"] != "[x](x.md)" {
		t.Error("the input was changed")
	}
	if _, changed, _ := markdown.MapFrontmatterStrings(front, func(s string) (string, error) { return s, nil }); changed {
		t.Error("nothing changed, but it says something did")
	}
}
