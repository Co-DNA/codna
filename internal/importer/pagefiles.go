package importer

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/store"
)

// pageFiles are the files one page keeps: each image it shows, and each file
// it links to, that a page can hold (docs/adr/0015). A kept file is the
// page's own, in <slug>.files/ beside it, and the page's link is pointed
// there.
//
// Nothing is written here. The files new to the page go to ingestion with
// the version that names them, and are recorded in the same transaction, so
// no version of a raw page names a file it does not hold. A file the page
// already holds from an earlier import, with the same bytes, is used again:
// an image that did not change between two exports changes nothing. One that
// did is a new file beside the old one, which the earlier version still
// shows.
type pageFiles struct {
	page    domain.Address
	files   *attachment.Service
	archive *Archive
	store   *store.Store
	// doc is the document an earlier import made of the page, whose files
	// it keeps; uuid.Nil for a page new to this import.
	doc uuid.UUID

	loaded bool
	// names are the names taken on the page: held already, or given here.
	names map[string]bool
	// bySum is the name a file's bytes go by on the page.
	bySum map[[sha256.Size]byte]string
	// added are the files new to the page, for ingestion to write with it.
	added []ingest.PageFile
	// used are the export's files the page keeps, and kept their names.
	used []*fileRef
	kept map[string]bool
}

func (j *job) filesFor(a *Archive, p *Page) *pageFiles {
	pf := &pageFiles{page: p.Address, files: j.s.files, archive: a, store: j.s.store}
	if p.existing != nil {
		pf.doc = p.existing.id
	}
	return pf
}

// keep answers the href the page's reference to a file should use, or ""
// when the page cannot keep it: the export's own scaffolding, a file a page
// cannot hold, or no pageFiles at all.
func (pf *pageFiles) keep(ctx context.Context, f *fileRef) (string, error) {
	if pf == nil || f.scaffolding {
		return "", nil
	}
	pf.look(f)
	if f.refused != "" {
		return "", nil
	}
	if err := pf.load(ctx); err != nil {
		return "", err
	}
	name, ok := pf.bySum[f.sum]
	if !ok {
		fallback := "image"
		if !strings.HasPrefix(f.mime, "image/") {
			fallback = "file"
		}
		name = pf.free(domain.FileName(f.name, attachment.Types[f.mime], fallback))
		pf.names[name] = true
		pf.bySum[f.sum] = name
		entry, archive := f.entry, pf.archive
		pf.added = append(pf.added, ingest.PageFile{
			Name: name, MIMEType: f.mime,
			Read: func() ([]byte, error) { return archive.Read(entry) },
		})
	}
	pf.used = append(pf.used, f)
	pf.kept[name] = true
	return domain.FileRef{Page: pf.page, Name: name}.Href(), nil
}

// look reads a file the first time any page refers to it: what its bytes
// are, and whether a page can hold them. The answer is the file's, whichever
// page asks next.
func (pf *pageFiles) look(f *fileRef) {
	if f.looked {
		return
	}
	f.looked = true
	data, err := pf.archive.Read(f.entry)
	if err != nil {
		f.refused = err.Error()
		return
	}
	mime, refusal := pf.files.Check(data, f.name)
	switch refusal {
	case attachment.Holdable:
		f.mime, f.sum = mime, sha256.Sum256(data)
	case attachment.TooLarge:
		f.refused = fmt.Sprintf("larger than %d MB, the most a page holds", pf.files.MaxBytes()>>20)
	case attachment.Empty:
		f.refused = "an empty file"
	case attachment.SVG:
		f.refused = "an SVG, which a page does not hold, since it can carry script"
	default:
		if kindOf(f.entry) == kindImage {
			f.refused = "not a PNG, JPEG, GIF or WebP image, which are what a page holds"
		} else {
			f.refused = skipReason(f.entry)
		}
	}
}

// load reads which files the page holds from an earlier import, once.
func (pf *pageFiles) load(ctx context.Context) error {
	if pf.loaded {
		return nil
	}
	pf.names, pf.bySum, pf.kept = map[string]bool{}, map[[sha256.Size]byte]string{}, map[string]bool{}
	if pf.doc != uuid.Nil {
		held, err := pf.store.AttachmentsForDocument(ctx, pf.doc)
		if err != nil {
			return fmt.Errorf("list the files of %s: %w", pf.page, err)
		}
		for _, a := range held {
			pf.names[a.Name] = true
			var sum [sha256.Size]byte
			copy(sum[:], a.Sha256)
			if _, ok := pf.bySum[sum]; !ok {
				pf.bySum[sum] = a.Name
			}
		}
	}
	pf.loaded = true
	return nil
}

// free is name, or name with -2, -3 before its extension: the first the page
// does not use yet. Two images whose names come out the same, and an image
// that changed since an earlier import, each get one of their own.
func (pf *pageFiles) free(name string) string {
	if !pf.names[name] {
		return name
	}
	dot := strings.LastIndex(name, ".")
	stem, ext := name[:dot], name[dot:]
	for n := 2; ; n++ {
		if candidate := fmt.Sprintf("%s-%d%s", stem, n, ext); !pf.names[candidate] {
			return candidate
		}
	}
}

// written marks the page's files kept, once the page that holds them is
// written, and counts them.
func (pf *pageFiles) written(r *Report) {
	if pf == nil {
		return
	}
	for _, f := range pf.used {
		f.kept = true
	}
	r.Files += len(pf.kept)
}
