package importer

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Co-DNA/codna/internal/domain"
)

// Limits bound what reading one archive may cost. An archive is untrusted: a
// few kilobytes can claim to hold terabytes, name a file "../../etc/passwd",
// or hold a million empty entries.
type Limits struct {
	// MaxArchiveBytes is the largest archive accepted, as uploaded.
	MaxArchiveBytes int64
	// MaxEntries is how many files an archive may hold, counting the files
	// in archives inside it.
	MaxEntries int
	// MaxEntryBytes is the largest single file read out of it, uncompressed.
	// A larger one is skipped and reported; the rest of the import goes on.
	MaxEntryBytes int64
	// MaxTotalBytes is how much may be read out of one archive in all.
	MaxTotalBytes int64
	// MaxRatio is how far one file may expand: uncompressed over compressed.
	// Text compresses well, so this is generous; a zip bomb is a thousand to
	// one.
	MaxRatio int64
}

// DefaultLimits are what an instance uses unless configured otherwise.
var DefaultLimits = Limits{
	MaxArchiveBytes: 512 << 20,
	MaxEntries:      50_000,
	MaxEntryBytes:   64 << 20,
	MaxTotalBytes:   4 << 30,
	MaxRatio:        200,
}

// Entry is one file in an archive.
type Entry struct {
	// Path is where it sits, slash-separated and cleaned: never absolute,
	// never climbing out with "..", and valid UTF-8.
	Path string
	// Size is its uncompressed size, as the archive declares it. Go's zip
	// reader refuses to read past the declared size, so this is a bound
	// rather than a claim.
	Size int64
	file *zip.File
}

// Name is the file's name without its folder.
func (e *Entry) Name() string { return path.Base(e.Path) }

// Dir is the folder it sits in, "" at the root.
func (e *Entry) Dir() string {
	if d := path.Dir(e.Path); d != "." {
		return d
	}
	return ""
}

// Ext is the lower-cased extension, with its dot.
func (e *Entry) Ext() string { return strings.ToLower(path.Ext(e.Path)) }

// Archive is an opened zip, its entries checked and their names cleaned.
type Archive struct {
	// Entries are the files worth looking at, in path order.
	Entries []*Entry
	// Ignored are entries passed over before any format looked at them:
	// unsafe names, links, and what operating systems leave behind.
	Ignored []Issue
	// Root is the one folder every entry sat in, removed from their paths:
	// "My Vault" for a zipped vault folder. Empty when there was none.
	Root string

	// obsidian says the archive is an Obsidian vault, whose links name
	// pages by file name rather than by path.
	obsidian bool

	limits  Limits
	tempDir string
	read    int64
	closers []io.Closer
}

// ErrNotZip reports an upload that is not a zip archive at all.
var ErrNotZip = errors.New("not a zip archive")

// OpenArchive opens the zip at file and checks it against the limits.
//
// An archive that only holds archives -- Notion splits a large export into
// parts inside one download -- is opened one level down, and the parts read as
// one tree. Archives inside those are files like any other.
//
// tempDir is where those parts are unpacked; empty is the system's.
func OpenArchive(file string, limits Limits, tempDir string) (*Archive, error) {
	a := &Archive{limits: limits, tempDir: tempDir}
	files, err := a.openZip(file)
	if err != nil {
		a.Close()
		return nil, err
	}

	if parts := zipParts(files); parts != nil {
		var merged []*zip.File
		for _, part := range parts {
			inner, err := a.openNested(part)
			if err != nil {
				a.Close()
				return nil, fmt.Errorf("%s: %w", part.Name, err)
			}
			merged = append(merged, inner...)
		}
		files = merged
	}

	if err := a.collect(files); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

// Close releases the archive and any parts unpacked from it.
func (a *Archive) Close() {
	for i := len(a.closers) - 1; i >= 0; i-- {
		_ = a.closers[i].Close()
	}
	a.closers = nil
}

func (a *Archive) openZip(file string) ([]*zip.File, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	a.closers = append(a.closers, f)
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > a.limits.MaxArchiveBytes {
		return nil, domain.Invalid("the archive is larger than %s", megabytes(a.limits.MaxArchiveBytes))
	}
	r, err := zip.NewReader(f, info.Size())
	// ErrInsecurePath comes with a usable reader: the names are checked
	// below, one by one, and an unsafe one is skipped rather than sinking
	// the archive.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, ErrNotZip
	}
	if len(r.File) > a.limits.MaxEntries {
		return nil, domain.Invalid("the archive holds %d files; the most an import takes is %d",
			len(r.File), a.limits.MaxEntries)
	}
	return r.File, nil
}

// openNested unpacks an archive inside the archive to a temporary file, since
// reading a zip needs to seek.
func (a *Archive) openNested(part *zip.File) ([]*zip.File, error) {
	if err := a.charge(part); err != nil {
		return nil, err
	}
	rc, err := part.Open()
	if err != nil {
		return nil, ErrNotZip
	}
	defer rc.Close()

	tmp, err := os.CreateTemp(a.tempDir, "codna-part-*.zip")
	if err != nil {
		return nil, err
	}
	a.closers = append(a.closers, removeOnClose{tmp})
	if _, err := io.Copy(tmp, io.LimitReader(rc, int64(part.UncompressedSize64))); err != nil {
		return nil, fmt.Errorf("unpack: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}

	return a.openZip(tmp.Name())
}

// collect checks every entry's name and size and keeps the ones to read.
func (a *Archive) collect(files []*zip.File) error {
	if len(files) > a.limits.MaxEntries {
		return domain.Invalid("the archive holds %d files; the most an import takes is %d",
			len(files), a.limits.MaxEntries)
	}
	seen := map[string]bool{}
	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		name := f.Name
		clean, ok := cleanPath(name)
		switch {
		case !ok:
			a.Ignored = append(a.Ignored, Issue{Path: printable(name),
				Reason: "unsafe name: it points outside the archive"})
			continue
		case f.Mode()&os.ModeSymlink != 0:
			a.Ignored = append(a.Ignored, Issue{Path: clean, Reason: "a link, not a file"})
			continue
		case clutter(clean):
			if strings.HasPrefix(clean, ".obsidian/") || strings.Contains(clean, "/.obsidian/") {
				a.obsidian = true
			}
			continue
		case seen[clean]:
			a.Ignored = append(a.Ignored, Issue{Path: clean, Reason: "a second file with the same name"})
			continue
		}
		seen[clean] = true
		a.Entries = append(a.Entries, &Entry{Path: clean, Size: int64(f.UncompressedSize64), file: f})
	}
	sort.Slice(a.Entries, func(i, j int) bool { return a.Entries[i].Path < a.Entries[j].Path })
	a.stripRoot()
	if len(a.Entries) == 0 {
		return domain.Invalid("the archive holds no files")
	}
	return nil
}

// stripRoot removes the one folder every entry sits in, which is what zipping
// a folder produces.
func (a *Archive) stripRoot() {
	if len(a.Entries) == 0 {
		return
	}
	first, _, found := strings.Cut(a.Entries[0].Path, "/")
	if !found {
		return
	}
	for _, e := range a.Entries {
		if !strings.HasPrefix(e.Path, first+"/") {
			return
		}
	}
	a.Root = first
	for _, e := range a.Entries {
		e.Path = strings.TrimPrefix(e.Path, first+"/")
	}
	for i := range a.Ignored {
		a.Ignored[i].Path = strings.TrimPrefix(a.Ignored[i].Path, first+"/")
	}
}

// Read returns an entry's bytes, within the limits.
func (a *Archive) Read(e *Entry) ([]byte, error) {
	if err := a.charge(e.file); err != nil {
		return nil, err
	}
	rc, err := e.file.Open()
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, int64(e.file.UncompressedSize64)+1))
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if int64(len(data)) > int64(e.file.UncompressedSize64) {
		return nil, errors.New("the file is larger than the archive says")
	}
	return data, nil
}

// Peek reads at most the first n bytes of an entry, to tell what it is.
func (a *Archive) Peek(e *Entry, n int64) ([]byte, error) {
	if a.read+n > a.limits.MaxTotalBytes {
		return nil, fmt.Errorf("the archive expands past %s in all", megabytes(a.limits.MaxTotalBytes))
	}
	a.read += n
	rc, err := e.file.Open()
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, n))
}

// charge checks one file against the limits before it is read, and counts it
// against the archive's total.
func (a *Archive) charge(f *zip.File) error {
	size := int64(f.UncompressedSize64)
	if size > a.limits.MaxEntryBytes && !strings.EqualFold(path.Ext(f.Name), ".zip") {
		return fmt.Errorf("larger than %s uncompressed", megabytes(a.limits.MaxEntryBytes))
	}
	if size > a.limits.MaxArchiveBytes {
		return fmt.Errorf("larger than %s uncompressed", megabytes(a.limits.MaxArchiveBytes))
	}
	// Small files are left out of the ratio: a page of repeated characters
	// compresses absurdly well and is harmless.
	if size > 1<<20 {
		compressed := max(int64(f.CompressedSize64), 1)
		if size/compressed > a.limits.MaxRatio {
			return fmt.Errorf("expands %d times when uncompressed, which no ordinary file does", size/compressed)
		}
	}
	if a.read+size > a.limits.MaxTotalBytes {
		return fmt.Errorf("the archive expands past %s in all", megabytes(a.limits.MaxTotalBytes))
	}
	a.read += size
	return nil
}

// zipParts reports the entries of an archive that holds nothing but archives,
// which is how Notion delivers a large export. Nil otherwise.
func zipParts(files []*zip.File) []*zip.File {
	var parts []*zip.File
	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := cleanPath(f.Name)
		if ok && clutter(clean) {
			continue
		}
		if !ok || !strings.EqualFold(path.Ext(clean), ".zip") {
			return nil
		}
		parts = append(parts, f)
	}
	return parts
}

// cleanPath turns an entry's name into a safe relative path, or reports that
// it cannot be one. A name that climbs out with "..", or is absolute, is
// refused rather than cleaned: nobody zips a folder that way by accident.
func cleanPath(name string) (string, bool) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", false
	}
	if !utf8.ValidString(name) {
		name = strings.ToValidUTF8(name, "_")
	}
	name = strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(name, "/") || (len(name) > 1 && name[1] == ':') {
		return "", false
	}
	var out []string
	for _, seg := range strings.Split(name, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			return "", false
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return "", false
	}
	return strings.Join(out, "/"), true
}

// clutter is what operating systems and editors leave in a zipped folder:
// nothing anyone wrote, and nothing worth reporting.
func clutter(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if strings.HasPrefix(seg, ".") || seg == "__MACOSX" {
			return true
		}
	}
	switch path.Base(p) {
	case "Thumbs.db", "desktop.ini":
		return true
	}
	return false
}

func printable(name string) string {
	name = strings.ToValidUTF8(strings.ReplaceAll(name, "\x00", ""), "_")
	if len(name) > 200 {
		name = domain.CutText(name, 200) + "…"
	}
	return name
}

func megabytes(n int64) string {
	if n >= 1<<30 && n%(1<<30) == 0 {
		return fmt.Sprintf("%d GB", n>>30)
	}
	return fmt.Sprintf("%d MB", n>>20)
}

type removeOnClose struct{ f *os.File }

func (r removeOnClose) Close() error {
	_ = r.f.Close()
	return os.Remove(r.f.Name())
}
