package storage_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/storage"
)

func ctx() context.Context { return context.Background() }

func newStore(t *testing.T) (*storage.Local, string) {
	t.Helper()
	root := t.TempDir()
	s, err := storage.NewLocal(root)
	if err != nil {
		t.Fatalf("new local store: %v", err)
	}
	return s, root
}

func TestPutGetRoundTrip(t *testing.T) {
	s, _ := newStore(t)

	key, err := s.Put(ctx(), "handbook.pdf", strings.NewReader("the bytes"))
	if err != nil {
		t.Fatalf("put: %v", err)
	}

	rc, err := s.Get(ctx(), key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "the bytes" {
		t.Errorf("got %q", got)
	}
}

// Two people uploading handbook.pdf is the normal case, not an edge one.
func TestSameFilenameDoesNotCollide(t *testing.T) {
	s, _ := newStore(t)

	first, err := s.Put(ctx(), "handbook.pdf", strings.NewReader("theirs"))
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	second, err := s.Put(ctx(), "handbook.pdf", strings.NewReader("mine"))
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if first == second {
		t.Fatal("the second upload overwrote the first")
	}

	rc, _ := s.Get(ctx(), first)
	defer rc.Close()
	if got, _ := io.ReadAll(rc); string(got) != "theirs" {
		t.Errorf("first object = %q, want it untouched", got)
	}
}

// Filenames arrive from the wild. None of them should be able to name a path.
func TestUploadedFilenamesCannotShapeThePath(t *testing.T) {
	s, root := newStore(t)

	for _, name := range []string{
		"../../etc/passwd",
		"../../../escape.md",
		"a/b/c.md",
		"....//....//x.md",
		strings.Repeat("x", 300) + ".md",
		"no-extension",
		".hidden",
		"weird.name.with.dots.tar.gz",
		"\x00null.md",
	} {
		t.Run(name, func(t *testing.T) {
			key, err := s.Put(ctx(), name, strings.NewReader("x"))
			if err != nil {
				// Refusing is an acceptable answer; escaping is not.
				return
			}
			if filepath.IsAbs(key) || strings.Contains(key, "..") {
				t.Fatalf("key %q is shaped by the filename", key)
			}
			full := filepath.Join(root, key)
			if !strings.HasPrefix(filepath.Clean(full), filepath.Clean(root)+string(os.PathSeparator)) {
				t.Fatalf("object landed outside the root: %s", full)
			}
			if _, err := os.Stat(full); err != nil {
				t.Fatalf("object not where its key says: %v", err)
			}
		})
	}
}

// Keys come from Put today, but this is the one place a stored string becomes
// a filesystem path, so it has to hold against a key that did not.
func TestKeysCannotEscapeTheRoot(t *testing.T) {
	s, root := newStore(t)

	outside := filepath.Join(filepath.Dir(root), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write bait file: %v", err)
	}

	for _, key := range []string{
		"../outside.txt",
		"raw/../../outside.txt",
		"/etc/passwd",
		"raw/2026/../../../outside.txt",
	} {
		t.Run(key, func(t *testing.T) {
			rc, err := s.Get(ctx(), key)
			if err == nil {
				rc.Close()
				t.Fatalf("read a file outside the storage root via %q", key)
			}
			if !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("err = %v, want ErrNotFound", err)
			}

			// Delete must refuse the same keys, or a traversal that cannot
			// read can still destroy.
			if err := s.Delete(ctx(), key); err == nil {
				if _, statErr := os.Stat(outside); statErr != nil {
					t.Fatalf("delete removed a file outside the root via %q", key)
				}
			}
		})
	}
}

func TestGetMissingKeyIsNotFound(t *testing.T) {
	s, _ := newStore(t)

	_, err := s.Get(ctx(), "raw/2026/09/does-not-exist.md")
	if !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// A half-written original is worse than none: it looks usable and fails later.
func TestAFailedWriteLeavesNothingBehind(t *testing.T) {
	s, root := newStore(t)

	_, err := s.Put(ctx(), "big.pdf", failingReader{})
	if err == nil {
		t.Fatal("a failing upload reported success")
	}

	var found []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			found = append(found, p)
		}
		return nil
	})
	if len(found) != 0 {
		t.Errorf("a partial object survived: %v", found)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("network died") }

func TestDeleteIsIdempotent(t *testing.T) {
	s, _ := newStore(t)

	key, _ := s.Put(ctx(), "note.md", strings.NewReader("x"))
	if err := s.Delete(ctx(), key); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// Deleting twice is what a retried cleanup does, and it must not error.
	if err := s.Delete(ctx(), key); err != nil {
		t.Errorf("second delete: %v", err)
	}
}

func TestOpenRejectsUnknownDrivers(t *testing.T) {
	if _, err := storage.Open("s3", t.TempDir()); err == nil {
		t.Error("an unimplemented driver was accepted, so uploads would go nowhere")
	}
	if _, err := storage.Open("", t.TempDir()); err != nil {
		t.Errorf("the default driver should work unconfigured: %v", err)
	}
}

// A page's files go beside the originals, under the same root, so the
// nightly archive of the root has them both.
func TestFilesAreaIsUnderTheSameRoot(t *testing.T) {
	s, root := newStore(t)

	key, err := s.PutIn(ctx(), storage.AreaFiles, "diagram.png", strings.NewReader("png"))
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if !strings.HasPrefix(key, "files"+string(filepath.Separator)) || !strings.HasSuffix(key, ".png") {
		t.Errorf("key %q is not a uuid-named .png under files/", key)
	}
	if _, err := os.Stat(filepath.Join(root, key)); err != nil {
		t.Errorf("not under the root: %v", err)
	}
	if _, err := s.PutIn(ctx(), "../elsewhere", "x.png", strings.NewReader("png")); err == nil {
		t.Error("an unknown area was accepted")
	}
}
