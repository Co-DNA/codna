package export

import (
	"os"
	"path/filepath"
	"testing"
)

// A link in the tree can point anywhere on the host; what it points at is
// not a page of this tree, and is not read in.
func TestImportLeavesSymbolicLinksOut(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "server.env")
	if err := os.WriteFile(outside, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "handbook.md"), []byte("# Handbook\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "notes.md")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	got, err := markdownFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || filepath.Base(got[0]) != "handbook.md" {
		t.Errorf("found %v, want only handbook.md", got)
	}
}
