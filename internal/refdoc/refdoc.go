// Package refdoc keeps the generated pages of docs/reference true. Each page
// is written by a test, from the code it describes -- the tools a client is
// offered, the settings Load reads, the CLI's own help -- and that test fails
// when the page on disk says something else. `make docs` rewrites them all.
package refdoc

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update-docs", false, "rewrite the docs/reference pages from the code")

// Header opens every generated page, so nobody edits one by hand and loses it.
const Header = "<!-- Generated from the code by `make docs`. Change the code it describes, then run that; an edit here is overwritten. -->\n\n"

// Check compares docs/reference/<name> with what the code says now, or with
// -update-docs writes it.
func Check(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join(Root(t), "docs", "reference", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run `make docs` to write it", err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("docs/reference/%s no longer says what the code does; run `make docs` and commit the page", name)
	}
}

// Root is the repository's root: the nearest directory above the test's
// own holding go.mod.
func Root(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test")
		}
		dir = parent
	}
}
