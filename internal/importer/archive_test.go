package importer

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
)

type zipEntry struct {
	name string
	data []byte
	mode os.FileMode
	// stored writes the entry uncompressed.
	stored bool
}

func writeZip(t *testing.T, entries ...zipEntry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.stored {
			h.Method = zip.Store
		}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(out, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUnsafeNamesAreRefusedNotFollowed(t *testing.T) {
	file := writeZip(t,
		zipEntry{name: "../../etc/cron.d/evil.md", data: []byte("# evil")},
		zipEntry{name: "/etc/passwd.md", data: []byte("# abs")},
		zipEntry{name: `C:\Windows\x.md`, data: []byte("# drive")},
		zipEntry{name: `docs\..\..\up.md`, data: []byte("# backslashes")},
		zipEntry{name: "docs/./ok.md", data: []byte("# ok")},
		zipEntry{name: "readme.md", data: []byte("# readme")},
		zipEntry{name: "docs/link.md", data: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
	)
	a, err := OpenArchive(file, DefaultLimits, t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer a.Close()

	var paths []string
	for _, e := range a.Entries {
		paths = append(paths, e.Path)
	}
	if strings.Join(paths, ",") != "docs/ok.md,readme.md" {
		t.Fatalf("entries: %v", paths)
	}
	if len(a.Ignored) != 5 {
		t.Fatalf("ignored: %+v", a.Ignored)
	}
	for _, i := range a.Ignored {
		if !strings.Contains(i.Reason, "unsafe") && !strings.Contains(i.Reason, "link") {
			t.Errorf("%s: %s", i.Path, i.Reason)
		}
	}
}

func TestZipBombIsNotExpanded(t *testing.T) {
	// 32 MB of one byte compresses to a few kilobytes: a thousand to one.
	bomb := bytes.Repeat([]byte{'a'}, 32<<20)
	file := writeZip(t,
		zipEntry{name: "bomb.md", data: bomb},
		zipEntry{name: "fine.md", data: []byte("# Fine\n\nStill imported.")},
	)
	pages, r, _ := dryRun(t, file, "imports/x")
	if _, ok := pages["raw:imports/x/fine"]; !ok {
		t.Errorf("the good page did not survive the bad one: %v", addresses(pages))
	}
	if len(r.Failed) != 1 || r.Failed[0].Path != "bomb.md" || !strings.Contains(r.Failed[0].Reason, "expands") {
		t.Errorf("failed: %+v", r.Failed)
	}
}

func TestLimits(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<12) // 64 KB, barely compressible? no: repetitive, so stored
	file := writeZip(t,
		zipEntry{name: "a.md", data: []byte("# A")},
		zipEntry{name: "b.md", data: big, stored: true},
		zipEntry{name: "c.md", data: []byte("# C")},
	)

	t.Run("entries", func(t *testing.T) {
		limits := DefaultLimits
		limits.MaxEntries = 2
		_, err := OpenArchive(file, limits, t.TempDir())
		if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "holds 3 files") {
			t.Errorf("err: %v", err)
		}
	})

	t.Run("archive size", func(t *testing.T) {
		limits := DefaultLimits
		limits.MaxArchiveBytes = 1024
		_, err := OpenArchive(file, limits, t.TempDir())
		if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "larger than") {
			t.Errorf("err: %v", err)
		}
	})

	t.Run("one file", func(t *testing.T) {
		limits := DefaultLimits
		limits.MaxEntryBytes = 32 << 10
		a, err := OpenArchive(file, limits, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		for _, e := range a.Entries {
			_, err := a.Read(e)
			if (e.Path == "b.md") != (err != nil) {
				t.Errorf("%s: %v", e.Path, err)
			}
		}
	})

	t.Run("in all", func(t *testing.T) {
		limits := DefaultLimits
		limits.MaxTotalBytes = 48 << 10
		a, err := OpenArchive(file, limits, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		var failed []string
		for _, e := range a.Entries {
			if _, err := a.Read(e); err != nil {
				failed = append(failed, e.Path)
			}
		}
		if strings.Join(failed, ",") != "b.md" {
			t.Errorf("failed: %v", failed)
		}
	})
}

func TestNotAZip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(file, []byte("%PDF-1.4 this is a pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenArchive(file, DefaultLimits, t.TempDir()); !errors.Is(err, ErrNotZip) {
		t.Errorf("err: %v", err)
	}
	empty := writeZip(t, zipEntry{name: ".DS_Store", data: []byte("x")})
	if _, err := OpenArchive(empty, DefaultLimits, t.TempDir()); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("empty: %v", err)
	}
}

func TestNamesAreCleaned(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.md":          "a/b.md",
		"./a//b.md":       "a/b.md",
		`a\b.md`:          "a/b.md",
		"a/\xff\xfe.md":   "a/_.md",
		"ცოდნა/გვერდი.md": "ცოდნა/გვერდი.md",
	} {
		if got, ok := cleanPath(in); !ok || got != want {
			t.Errorf("cleanPath(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "../x.md", "a/../../x.md", "/x.md", "C:/x.md", "a\x00b.md"} {
		if got, ok := cleanPath(in); ok {
			t.Errorf("cleanPath(%q) = %q, want refused", in, got)
		}
	}
}
