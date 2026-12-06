// Package attachment keeps the files that belong to pages: images and PDFs,
// pasted or dropped into the editor, exported beside their page and read by
// agents. See docs/adr/0015.
//
// A file belongs to exactly one page and has that page's permission. There is
// no other way to reach one: every read here goes through the page, with the
// same policy and the same "not found" for a page that exists but is not the
// reader's. A file never changes after it is uploaded.
package attachment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// MaxBytes is the largest file a page takes: a screenshot on a large display
// is a few megabytes, a scanned contract a few more.
const MaxBytes = 20 << 20

// UnreferencedAfter is how long a file no revision of its page has named is
// kept before maintenance collects it: pasted, then the edit abandoned. Long
// enough for a local draft to come back to.
const UnreferencedAfter = 30 * 24 * time.Hour

// Types are what a page can hold, by the type the bytes sniff as, and the
// extension a file of that type is named with.
var Types = map[string]string{
	"image/png":       ".png",
	"image/jpeg":      ".jpg",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"application/pdf": ".pdf",
}

// DrawingType is what a dashboard's drawing is stored as, and
// MaxDrawingBytes the largest one a page takes (docs/adr/0036). Nobody uploads
// one: AddDrawing is how it is added, by publishing a dashboard.
const (
	DrawingType     = "text/html"
	MaxDrawingBytes = 1 << 20
)

// Attachment is one file of one page.
type Attachment struct {
	ID         uuid.UUID
	DocumentID uuid.UUID
	// Page is where the page is now, which is where its files are.
	Page      domain.Address
	Name      string
	MIMEType  string
	Size      int64
	SHA256    []byte
	CreatedAt time.Time
	// CreatedBy is who added it; nil once they are deleted. A script copies
	// only a drawing its owner added (docs/adr/0037).
	CreatedBy *uuid.UUID
}

// Ref names the file by its page and name.
func (a Attachment) Ref() domain.FileRef { return domain.FileRef{Page: a.Page, Name: a.Name} }

// Href is how its page refers to it: "onboarding.files/diagram.png".
func (a Attachment) Href() string { return a.Ref().Href() }

// Path is its place in an export, and what follows /api/files/.
func (a Attachment) Path() string { return a.Ref().Path() }

// ETag is the file's SHA-256 in hex: a file never changes, so neither does it.
func (a Attachment) ETag() string { return hex.EncodeToString(a.SHA256) }

// IsImage is whether a page shows it, rather than links to it.
func (a Attachment) IsImage() bool { return strings.HasPrefix(a.MIMEType, "image/") }

// IsDrawing is whether it is a dashboard's drawing (docs/adr/0036): HTML,
// which a page shows sandboxed, never as it is.
func (a Attachment) IsDrawing() bool { return a.MIMEType == DrawingType }

type Service struct {
	store    *store.Store
	blobs    storage.Store
	docs     *document.Service
	maxBytes int64
}

type Option func(*Service)

// WithMaxBytes sets the largest file accepted, for tests.
func WithMaxBytes(n int64) Option { return func(s *Service) { s.maxBytes = n } }

func New(st *store.Store, blobs storage.Store, docs *document.Service, opts ...Option) *Service {
	s := &Service{store: st, blobs: blobs, docs: docs, maxBytes: MaxBytes}
	for _, o := range opts {
		o(s)
	}
	return s
}

/* --------------------------------------------------------------- adding -- */

// Upload adds a file to a page the actor can edit, named after filename. The
// same bytes uploaded to the same page again are the file already there.
func (s *Service) Upload(ctx context.Context, actor domain.Actor, ref, filename string, r io.Reader) (Attachment, error) {
	doc, err := s.docs.ForFiles(ctx, actor, ref, false)
	if err != nil {
		return Attachment{}, err
	}
	data, mime, err := s.read(r, filename)
	if err != nil {
		return Attachment{}, err
	}
	sum := sha256.Sum256(data)
	if existing, err := s.store.AttachmentBySHA(ctx, sqlcgen.AttachmentBySHAParams{
		DocumentID: doc.ID, Sha256: sum[:],
	}); err == nil {
		return view(existing, doc.Address), nil
	} else if !store.IsNotFound(err) {
		return Attachment{}, fmt.Errorf("look for the same file: %w", err)
	}

	fallback := "image"
	if mime == "application/pdf" {
		fallback = "file"
	}
	name := domain.FileName(filename, Types[mime], fallback)
	// Two uploads choosing the same free name at once: the second retries.
	for attempt := 0; ; attempt++ {
		free, err := s.freeName(ctx, doc.ID, name)
		if err != nil {
			return Attachment{}, err
		}
		a, err := s.store1(ctx, actor, doc, free, mime, data, sum[:])
		if err == nil || !store.IsUniqueViolation(err) || attempt == 3 {
			return a, err
		}
	}
}

// AddDrawing adds a dashboard's drawing to a page the actor can edit, named
// dashboard.html, or dashboard-2.html and on when the page has a file by
// that name. The same drawing again from the same person is the file already
// there, as with Upload. It is what publishing a dashboard adds; uploads still refuse HTML.
func (s *Service) AddDrawing(ctx context.Context, actor domain.Actor, ref string, html []byte) (Attachment, error) {
	if err := CheckDrawing(html); err != nil {
		return Attachment{}, err
	}
	doc, err := s.docs.ForFiles(ctx, actor, ref, false)
	if err != nil {
		return Attachment{}, err
	}
	sum := sha256.Sum256(html)
	// The same drawing again, published by the same person, is the file
	// already there. Published by someone else it is a file of its own: who
	// published a drawing is whose code it is (docs/adr/0042), and
	// publishing it again as yours is how a drawing changes hands.
	have, err := s.store.AttachmentsForDocument(ctx, doc.ID)
	if err != nil {
		return Attachment{}, fmt.Errorf("look for the same file: %w", err)
	}
	for _, existing := range have {
		if bytes.Equal(existing.Sha256, sum[:]) && existing.CreatedBy != nil && *existing.CreatedBy == actor.ID {
			return view(existing, doc.Address), nil
		}
	}
	for attempt := 0; ; attempt++ {
		free, err := s.freeName(ctx, doc.ID, "dashboard.html")
		if err != nil {
			return Attachment{}, err
		}
		a, err := s.store1(ctx, actor, doc, free, DrawingType, html, sum[:])
		if err == nil || !store.IsUniqueViolation(err) || attempt == 3 {
			return a, err
		}
	}
}

// CheckDrawing refuses what cannot be a dashboard's drawing: nothing, more
// than MaxDrawingBytes, or text that is not UTF-8.
func CheckDrawing(html []byte) error {
	switch {
	case len(bytes.TrimSpace(html)) == 0:
		return domain.Invalid("the dashboard's HTML is empty")
	case len(html) > MaxDrawingBytes:
		return domain.Invalid("the dashboard's HTML is %d KB; a drawing is at most %d KB", len(html)>>10, MaxDrawingBytes>>10)
	case !utf8.Valid(html):
		return domain.Invalid("the dashboard's HTML is not UTF-8 text")
	}
	return nil
}

// Outcome is what Import did with one file.
type Outcome string

const (
	Added     Outcome = "added"
	Unchanged Outcome = "unchanged"
)

// Import puts a file back on a page under the name it had, for `codna import`
// reading an exported page's <slug>.files/ and for importers bringing a
// page's images from elsewhere. A name the page already holds with the same
// bytes is Unchanged; with other bytes it is a conflict, because files do not
// change. The name must be one CoDNA would give (domain.FileName) with the
// extension of what the bytes are, so the link the page writes reaches it.
//
// It asks what Upload asks, and one thing more: a raw page's owner may restore
// its files, since raw arrives with them and nobody edits it afterwards.
func (s *Service) Import(ctx context.Context, actor domain.Actor, docID uuid.UUID, name string, r io.Reader) (Attachment, Outcome, error) {
	doc, err := s.docs.ForFiles(ctx, actor, docID.String(), true)
	if err != nil {
		return Attachment{}, "", err
	}
	if !domain.ValidFileName(name) {
		return Attachment{}, "", domain.Invalid("%q cannot be a file's name", name)
	}
	var data []byte
	var mime string
	if strings.HasSuffix(name, ".html") {
		// A dashboard's drawing, exported beside its page (docs/adr/0036).
		if data, err = io.ReadAll(io.LimitReader(r, MaxDrawingBytes+1)); err != nil {
			return Attachment{}, "", fmt.Errorf("read upload: %w", err)
		}
		if err := CheckDrawing(data); err != nil {
			return Attachment{}, "", err
		}
		mime = DrawingType
	} else if data, mime, err = s.read(r, name); err != nil {
		return Attachment{}, "", err
	}
	if want := domain.FileName(name, extension(mime), ""); want != name {
		return Attachment{}, "", domain.Invalid(
			"%s would be named %s here: names are lowercase words joined by dashes, with the extension of what the file is", name, want)
	}
	sum := sha256.Sum256(data)
	existing, err := s.store.GetAttachment(ctx, sqlcgen.GetAttachmentParams{DocumentID: doc.ID, Name: name})
	switch {
	case err == nil && bytes.Equal(existing.Sha256, sum[:]):
		return view(existing, doc.Address), Unchanged, nil
	case err == nil:
		return Attachment{}, "", domain.Conflict(
			"%s already holds a different %s, and files do not change", doc.Address, name)
	case !store.IsNotFound(err):
		return Attachment{}, "", fmt.Errorf("look for %s: %w", name, err)
	}
	a, err := s.store1(ctx, actor, doc, name, mime, data, sum[:])
	if err != nil {
		return Attachment{}, "", err
	}
	return a, Added, nil
}

// read takes the whole file, refusing what a page cannot hold.
func (s *Service) read(r io.Reader, filename string) ([]byte, string, error) {
	data, err := io.ReadAll(io.LimitReader(r, s.maxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read upload: %w", err)
	}
	mime, refusal := s.Check(data, filename)
	switch refusal {
	case TooLarge:
		return nil, "", domain.Invalid("%s is larger than %d MB", displayName(filename), s.maxBytes>>20)
	case Empty:
		return nil, "", domain.Invalid("%s is empty", displayName(filename))
	case SVG:
		return nil, "", domain.Invalid(
			"%s is an SVG, which can carry script, so pages do not hold them. Export it as a PNG and add that", displayName(filename))
	case OtherType:
		return nil, "", domain.Invalid(
			"%s is %s; a page holds PNG, JPEG, GIF and WebP images, and PDFs", displayName(filename), mime)
	}
	return data, mime, nil
}

// Refusal is why a page cannot hold a file.
type Refusal int

const (
	// Holdable is no refusal: a page can hold the file.
	Holdable Refusal = iota
	TooLarge
	Empty
	// SVG is a document that can carry script, and no header makes serving
	// one inline safe enough.
	SVG
	// OtherType is anything else that is not one of Types.
	OtherType
)

// Check is what a page would hold these bytes as: the type they sniff as, or
// why it cannot hold them. The type is what the bytes are; the name is asked
// only whether it says SVG, when the bytes are none of Types.
//
// Upload and Import ask it of every file. An importer that writes a page and
// its files together asks it first, to know which links to write.
func (s *Service) Check(data []byte, filename string) (string, Refusal) {
	if int64(len(data)) > s.maxBytes {
		return "", TooLarge
	}
	if len(data) == 0 {
		return "", Empty
	}
	mime, _, _ := strings.Cut(http.DetectContentType(data), ";")
	if _, ok := Types[mime]; ok {
		return mime, Holdable
	}
	if looksLikeSVG(data, filename) {
		return mime, SVG
	}
	return mime, OtherType
}

// MaxBytes is the largest file a page takes.
func (s *Service) MaxBytes() int64 { return s.maxBytes }

// extension is what a file of this type is named with.
func extension(mime string) string {
	if mime == DrawingType {
		return ".html"
	}
	return Types[mime]
}

func looksLikeSVG(data []byte, filename string) bool {
	if strings.HasSuffix(strings.ToLower(filename), ".svg") {
		return true
	}
	head := bytes.ToLower(data[:min(len(data), 1024)])
	return bytes.Contains(head, []byte("<svg"))
}

func displayName(filename string) string {
	if filename == "" {
		return "the file"
	}
	return filename
}

// freeName is name, or name with -2, -3 before its extension: the first one
// the page does not use yet.
func (s *Service) freeName(ctx context.Context, docID uuid.UUID, name string) (string, error) {
	dot := strings.LastIndex(name, ".")
	stem, ext := name[:dot], name[dot:]
	taken, err := s.store.AttachmentNamesLike(ctx, sqlcgen.AttachmentNamesLikeParams{DocumentID: docID, Stem: stem})
	if err != nil {
		return "", fmt.Errorf("list names: %w", err)
	}
	used := map[string]bool{}
	for _, t := range taken {
		used[t] = true
	}
	if !used[name] {
		return name, nil
	}
	for n := 2; ; n++ {
		if candidate := fmt.Sprintf("%s-%d%s", stem, n, ext); !used[candidate] {
			return candidate, nil
		}
	}
}

// store1 writes the bytes and then the row; a row that cannot be written
// takes its bytes with it.
func (s *Service) store1(ctx context.Context, actor domain.Actor, doc document.Document, name, mime string, data, sum []byte) (Attachment, error) {
	key, err := s.blobs.PutIn(ctx, storage.AreaFiles, name, bytes.NewReader(data))
	if err != nil {
		return Attachment{}, fmt.Errorf("store file: %w", err)
	}
	row, err := s.store.CreateAttachment(ctx, sqlcgen.CreateAttachmentParams{
		ID: domain.NewID(), DocumentID: doc.ID, Name: name, MimeType: mime,
		ByteSize: int64(len(data)), Sha256: sum, StorageKey: key, CreatedBy: &actor.ID,
	})
	if err != nil {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
		if store.IsUniqueViolation(err) {
			return Attachment{}, err
		}
		return Attachment{}, fmt.Errorf("record file: %w", err)
	}
	return view(row, doc.Address), nil
}

/* -------------------------------------------------------------- reading -- */

// List is the files of a page the actor can read, by name.
func (s *Service) List(ctx context.Context, actor domain.Actor, ref string) ([]Attachment, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return nil, err
	}
	return s.listFor(ctx, doc)
}

func (s *Service) listFor(ctx context.Context, doc document.Document) ([]Attachment, error) {
	rows, err := s.store.AttachmentsForDocument(ctx, doc.ID)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	out := make([]Attachment, 0, len(rows))
	for _, row := range rows {
		out = append(out, view(row, doc.Address))
	}
	return out, nil
}

// Find is the file a path names (wiki/engineering/onboarding.files/x.png),
// if the actor can read its page. A page that is not there, or not theirs to
// read, and a file the page does not have are all the same not found: a file
// must not confirm that a page exists.
func (s *Service) Find(ctx context.Context, actor domain.Actor, filePath string) (Attachment, error) {
	ref, err := domain.ParseFilePath(filePath)
	if err != nil {
		return Attachment{}, domain.ErrNotFound
	}
	return s.find(ctx, actor, ref)
}

// FindIn is the file a page means by file: its name, or an href as the page
// writes it (onboarding.files/x.png, or a path to another page's file).
func (s *Service) FindIn(ctx context.Context, actor domain.Actor, ref, file string) (Attachment, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return Attachment{}, err
	}
	file = strings.TrimSpace(file)
	if domain.ValidFileName(file) {
		return s.named(ctx, doc, file)
	}
	target, err := domain.ResolveFileHref(doc.Address, file)
	if err != nil {
		return Attachment{}, domain.Invalid("%q is neither a file's name nor a link to one", file)
	}
	return s.find(ctx, actor, target)
}

func (s *Service) find(ctx context.Context, actor domain.Actor, ref domain.FileRef) (Attachment, error) {
	doc, err := s.docs.GetAt(ctx, actor, ref.Page)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return Attachment{}, domain.ErrNotFound
		}
		return Attachment{}, err
	}
	return s.named(ctx, doc, ref.Name)
}

func (s *Service) named(ctx context.Context, doc document.Document, name string) (Attachment, error) {
	row, err := s.store.GetAttachment(ctx, sqlcgen.GetAttachmentParams{DocumentID: doc.ID, Name: name})
	if err != nil {
		if store.IsNotFound(err) {
			return Attachment{}, domain.ErrNotFound
		}
		return Attachment{}, fmt.Errorf("load file: %w", err)
	}
	return view(row, doc.Address), nil
}

// Open reads a file found by Find or FindIn. The caller closes it.
func (s *Service) Open(ctx context.Context, a Attachment) (io.ReadCloser, error) {
	row, err := s.store.GetAttachment(ctx, sqlcgen.GetAttachmentParams{DocumentID: a.DocumentID, Name: a.Name})
	if err != nil {
		if store.IsNotFound(err) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("load file: %w", err)
	}
	rc, err := s.blobs.Get(ctx, row.StorageKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, fmt.Errorf("the bytes of %s are missing from storage: %w", a.Path(), err)
		}
		return nil, err
	}
	return rc, nil
}

func view(row sqlcgen.Attachment, page domain.Address) Attachment {
	return Attachment{
		ID: row.ID, DocumentID: row.DocumentID, Page: page, Name: row.Name,
		MIMEType: row.MimeType, Size: row.ByteSize, SHA256: row.Sha256, CreatedAt: row.CreatedAt,
		CreatedBy: row.CreatedBy,
	}
}
