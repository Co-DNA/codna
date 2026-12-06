package markdown_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/markdown"
)

// bomb is frontmatter of n lines whose every line holds ten uses of the line
// before: 343 bytes of it are 47 MB as JSON, and each line more is ten times
// that.
func bomb(lines int) string {
	var b strings.Builder
	b.WriteString("a: &a [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i < lines; i++ {
		prev, name := string(rune('a'+i-1)), string(rune('a'+i))
		fmt.Fprintf(&b, "%s: &%s [%s]\n", name, name, strings.TrimSuffix(strings.Repeat("*"+prev+", ", 10), ", "))
	}
	return b.String()
}

// within fails the test when f takes longer than limit, which for these is
// the difference between a refusal and a server that has stopped answering.
func within(t *testing.T, limit time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	start := time.Now()
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("still reading after %v", limit)
	}
	if took := time.Since(start); took > limit/4 {
		t.Logf("took %v of %v", took, limit)
	}
}

// Frontmatter comes from anyone, so YAML's two ways to make a few bytes cost
// everything are not read: a value named and used again, and nesting without
// end.
func TestFrontmatterNamesNoValueToUseAgain(t *testing.T) {
	t.Run("a page of nine lines that unfolds to gigabytes is refused, at once", func(t *testing.T) {
		yaml := bomb(9)
		if len(yaml) > 600 {
			t.Fatalf("the test's own page is %d bytes", len(yaml))
		}
		within(t, 30*time.Second, func() {
			_, body, found, err := markdown.TakeHeader("---\n" + yaml + "---\n\nText.\n")
			if !found || err == nil {
				t.Fatalf("found %t, err %v: want the block found and refused", found, err)
			}
			if !strings.Contains(err.Error(), "on line 2") || !strings.Contains(err.Error(), "&a") {
				t.Errorf("err = %q, want it to name line 2 and &a", err)
			}
			if !strings.HasPrefix(body, "---\n") {
				t.Error("a refused block was taken off the text")
			}
		})
		within(t, 30*time.Second, func() {
			if _, err := markdown.ParseProperties(yaml); err == nil || !strings.Contains(err.Error(), "on line 1") {
				t.Errorf("properties on their own: err = %v, want a refusal on line 1", err)
			}
			if _, err := markdown.Parse("---\n" + yaml + "---\n\nText.\n"); err == nil || !strings.Contains(err.Error(), "on line 2") {
				t.Errorf("a file: err = %v, want a refusal on line 2", err)
			}
		})
	})

	t.Run("every way of using a value again is refused, with what to write instead", func(t *testing.T) {
		for name, tc := range map[string]struct{ yaml, want string }{
			"an anchor nobody uses":   {"owner: &o ops\n", "(&o)"},
			"an alias":                {"owner: &o ops\nreviewer: *o\n", "(&o)"},
			"an alias with no anchor": {"reviewer: *o\n", "(*o)"},
			"a merge":                 {"base: {a: 1}\nmore:\n  <<: {b: 2}\n", "(<<)"},
			"in a list":               {"people: [ops, &d dana]\n", "(&d)"},
			"in a nested map":         {"a:\n  b:\n    - c: *x\n", "on line 3"},
			"text that starts with *": {"title: *draft* notes\n", "put it in quotes"},
		} {
			_, err := markdown.ParseProperties(tc.yaml)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: err = %v, want it to say %q", name, err, tc.want)
			}
		}
	})

	t.Run("an & or a * that is text is text", func(t *testing.T) {
		fm, err := markdown.ParseProperties(strings.Join([]string{
			`title: Q&A with *everyone*`,
			`quoted: "&a and *a and <<"`,
			`single: '*not an alias'`,
			`sum: 2 * 3 & more`,
			`list: ["*", "&x", a*b]`,
			`block: |`,
			`  &a kept`,
			`  *a kept`,
			`  <<: kept`,
			`shift: a << b`,
			``,
		}, "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if fm.Title != "Q&A with *everyone*" {
			t.Errorf("title = %q", fm.Title)
		}
		for key, want := range map[string]string{
			"quoted": "&a and *a and <<", "single": "*not an alias", "sum": "2 * 3 & more",
			"block": "&a kept\n*a kept\n<<: kept\n", "shift": "a << b",
		} {
			if fm.Extra[key] != want {
				t.Errorf("%s = %#v, want %q", key, fm.Extra[key], want)
			}
		}
		if got, _ := json.Marshal(fm.Extra["list"]); string(got) != `["*","\u0026x","a*b"]` {
			t.Errorf("list = %s", got)
		}
	})
}

func TestFrontmatterNestsOnlySoDeep(t *testing.T) {
	deep := func(n int) map[string]string {
		return map[string]string{
			"lists in brackets":  "a: " + strings.Repeat("[", n) + strings.Repeat("]", n) + "\n",
			"maps in braces":     "a: " + strings.Repeat("{b: ", n) + "1" + strings.Repeat("}", n) + "\n",
			"dashes on a line":   "a:\n  " + strings.Repeat("- ", n) + "x\n",
			"brackets left open": "a: " + strings.Repeat("[", n) + "\n",
			"mixed":              "a:\n  " + strings.Repeat("- ", n/2) + strings.Repeat("[", n/2) + strings.Repeat("]", n/2) + "\n",
		}
	}

	t.Run("what people write is read", func(t *testing.T) {
		for name, yaml := range deep(40) {
			if name == "brackets left open" {
				continue
			}
			if _, err := markdown.ParseProperties(yaml); err != nil {
				t.Errorf("%s, 40 deep: %v", name, err)
			}
		}
		fm, err := markdown.ParseProperties("a:\n  b:\n    - c:\n        d: [1, {e: [2, 3]}]\n      f: 4\n    - g\nh: 5\n")
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(fm.Extra); string(got) != `{"a":{"b":[{"c":{"d":[1,{"e":[2,3]}]},"f":4},"g"]},"h":5}` {
			t.Errorf("read as %s", got)
		}
	})

	t.Run("past the limit it is refused by its depth, however large, at once", func(t *testing.T) {
		for _, n := range []int{200, 100_000, 2_000_000} {
			for name, yaml := range deep(n) {
				within(t, 30*time.Second, func() {
					_, err := markdown.ParseProperties(yaml)
					if err == nil || !strings.Contains(err.Error(), "nests more than 64 levels deep") {
						short := fmt.Sprint(err)
						if len(short) > 120 {
							short = short[:120]
						}
						t.Errorf("%s, %d deep (%d bytes): err = %s", name, n, len(yaml), short)
					}
				})
			}
		}
	})

	t.Run("long is not deep: ten thousand rows are read, in proportion to their size", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("rows:\n")
		for i := 0; i < 10_000; i++ {
			fmt.Fprintf(&b, "  - id: %d\n    name: row\n    tags: [a, b, {c: %d}]\n", i, i)
		}
		within(t, 30*time.Second, func() {
			fm, err := markdown.ParseProperties(b.String())
			rows, _ := fm.Extra["rows"].([]any)
			if err != nil || len(rows) != 10_000 {
				t.Errorf("%d rows, err %v", len(rows), err)
			}
		})
	})
}

func TestFrontmatterHoldsOnlySoManyKeysInOneMap(t *testing.T) {
	keys := func(n int, line func(i int) string) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(line(i))
		}
		return b.String()
	}

	t.Run("a thousand keys are read, at the top and beneath", func(t *testing.T) {
		fm, err := markdown.ParseProperties(keys(996, func(i int) string { return fmt.Sprintf("k%d: v\n", i) }) +
			"inner:\n" + keys(1000, func(i int) string { return fmt.Sprintf("  k%d: v\n", i) }) +
			"flow: {" + keys(1000, func(i int) string { return fmt.Sprintf("k%d: v, ", i) }) + "}\n" +
			"rows:\n" + keys(1500, func(i int) string { return "- a: 1\n  b: 2\n" }) +
			"pairs: [" + keys(1500, func(i int) string { return "a: 1, " }) + "]\n")
		if err != nil {
			t.Fatal(err)
		}
		if n := len(fm.Extra); n != 1000 {
			t.Errorf("%d keys at the top", n)
		}
		if inner, _ := fm.Extra["inner"].(map[string]any); len(inner) != 1000 {
			t.Errorf("%d keys beneath", len(inner))
		}
	})

	t.Run("more in one map is refused however it is written, and however much of it there is", func(t *testing.T) {
		for _, n := range []int{1500, 100_000} {
			for name, yaml := range map[string]string{
				"at the top":              keys(n, func(i int) string { return fmt.Sprintf("k%d: v\n", i) }),
				"the same key":            keys(n, func(i int) string { return "k: v\n" }),
				"beneath":                 "inner:\n" + keys(n, func(i int) string { return fmt.Sprintf("  k%d: v\n", i) }),
				"in braces":               "flow: {" + keys(n, func(i int) string { return fmt.Sprintf("k%d: v, ", i) }) + "}\n",
				"in braces, over lines":   "flow: {\n" + keys(n, func(i int) string { return fmt.Sprintf("  k%d: v,\n", i) }) + "}\n",
				"quoted":                  keys(n, func(i int) string { return fmt.Sprintf("\"k %d\": v\n", i) }),
				"with no values":          keys(n, func(i int) string { return fmt.Sprintf("k%d:\n", i) }),
				"each over a list":        keys(n, func(i int) string { return fmt.Sprintf("k%d:\n- x\n", i) }),
				"each over an inset list": keys(n, func(i int) string { return fmt.Sprintf("k%d:\n  - x\n", i) }),
				"each over a map":         keys(n, func(i int) string { return fmt.Sprintf("k%d:\n  a: 1\n", i) }),
				"each over text":          keys(n, func(i int) string { return fmt.Sprintf("k%d: |\n  text\n", i) }),
				"with a ? before each":    keys(n, func(i int) string { return fmt.Sprintf("? k%d\n: v\n", i) }),
				"as a set":                keys(n, func(i int) string { return fmt.Sprintf("? k%d\n", i) }),
				"lists for keys":          keys(n, func(i int) string { return fmt.Sprintf("[k%07d]: v\n", i) }),
				"in a row of a list":      "rows:\n  - a: 1\n" + keys(n, func(i int) string { return fmt.Sprintf("    k%d: v\n", i) }),
				"with comments between":   keys(n, func(i int) string { return fmt.Sprintf("k%d: v # note\n# more\n", i) }),
			} {
				within(t, 30*time.Second, func() {
					_, err := markdown.ParseProperties(yaml)
					if err == nil || !strings.Contains(err.Error(), "more than 1000 keys in one map") {
						short := fmt.Sprint(err)
						if len(short) > 120 {
							short = short[:120]
						}
						t.Errorf("%s, %d keys (%d bytes): err = %s", name, n, len(yaml), short)
					}
				})
			}
		}
	})

	t.Run("the most that passes is read in proportion to its size", func(t *testing.T) {
		// Maps as full as a map may be, one after another: the worst there
		// is left. Without the limit, one map of this many keys took
		// minutes; with it, time doubles when the text does.
		var b strings.Builder
		for m := 0; m < 100; m++ {
			fmt.Fprintf(&b, "m%d:\n", m)
			for i := 0; i < 1000; i++ {
				fmt.Fprintf(&b, "  k%d:\n", i)
			}
		}
		within(t, 30*time.Second, func() {
			start := time.Now()
			fm, err := markdown.ParseProperties(b.String())
			if err != nil || len(fm.Extra) != 100 {
				t.Errorf("%d maps, err %v", len(fm.Extra), err)
			}
			t.Logf("%d bytes read in %v", b.Len(), time.Since(start).Round(time.Millisecond))
		})
	})
}
