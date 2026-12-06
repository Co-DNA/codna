package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A link in the directory can point anywhere on the host; what it points at
// is not source material of this directory, and is left out.
func TestIngestLeavesSymbolicLinksOut(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "server.env")
	if err := os.WriteFile(outside, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "handbook.txt"), []byte("the handbook\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "notes.txt")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	got, err := collectFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || filepath.Base(got[0]) != "handbook.txt" {
		t.Errorf("collected %v, want only handbook.txt", got)
	}
}
