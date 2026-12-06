package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// What an import does through ingestion. An export archive is not converted
// as one file: it is kept as it arrived, and the importer reads it page by
// page and files each page here. Raw is written only through this package --
// the importer hands it pages, and never writes a raw document itself.

// ErrAddressTaken reports that a raw page could not be filed at the address it
// was given, because a document took it first.
var ErrAddressTaken = errors.New("a document already exists at that address")

// Keep stores an original without converting it and records the ingestion,
// which stays 'processing' until Finish says how reading it went.
func (s *Service) Keep(ctx context.Context, actor domain.Actor, filename, mime string, size int64, r io.Reader) (uuid.UUID, error) {
	key, err := s.blobs.Put(ctx, filename, r)
	if err != nil {
		return uuid.Nil, fmt.Errorf("store original: %w", err)
	}
	id := domain.NewID()
	if _, err := s.store.CreateIngestion(ctx, sqlcgen.CreateIngestionParams{
		ID: id, UserID: actor.ID, Filename: filename, MimeType: mime,
		ByteSize: size, StorageKey: &key,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("record ingestion: %w", err)
	}
	return id, nil
}

// Original opens a kept original.
func (s *Service) Original(ctx context.Context, ingestionID uuid.UUID) (io.ReadCloser, error) {
	row, err := s.store.GetIngestion(ctx, ingestionID)
	if err != nil {
		return nil, fmt.Errorf("find ingestion: %w", err)
	}
	if row.StorageKey == nil {
		return nil, fmt.Errorf("ingestion %s has no stored original", ingestionID)
	}
	return s.blobs.Get(ctx, *row.StorageKey)
}

// Finish records how reading a kept original went: ready, or failed with the
// reason. The original stays either way.
func (s *Service) Finish(ctx context.Context, ingestionID uuid.UUID, failure string) error {
	if failure != "" {
		return s.store.MarkIngestionFailed(ctx, sqlcgen.MarkIngestionFailedParams{
			ID: ingestionID, Error: &failure,
		})
	}
	// No document: an archive produced a folder of them, which the import
	// that read it lists.
	return s.store.MarkIngestionReady(ctx, sqlcgen.MarkIngestionReadyParams{ID: ingestionID})
}

// Page is one page read out of a kept original, ready to file.
type Page struct {
	// IngestionID is the original it came from.
	IngestionID uuid.UUID
	Path, Slug  string
	Title       string
	Content     string
	// Meta is the page's provenance: where in the original it sat, what it
	// was converted by, what its source called it.
	Meta map[string]any
	// Files are the page's own files that arrive with this version of it:
	// the images an export held beside the page. They are recorded in the
	// transaction that writes the version, so no version of a raw page ever
	// names a file it does not hold (docs/adr/0015, docs/adr/0016).
	Files []PageFile
}

// PageFile is a file that arrives with a page. Its name and type were settled
// by the rules a page's files follow (internal/attachment); ingestion stores
// the bytes and records them.
type PageFile struct {
	Name     string
	MIMEType string
	// Read returns the bytes. Files are read one at a time as they are
	// stored, so a page with many images is never in memory at once.
	Read func() ([]byte, error)
}

// storedFile is a page file whose bytes are in storage, waiting for its row.
type storedFile struct {
	PageFile
	key  string
	size int64
	sum  []byte
}

// storeFiles writes each file's bytes ahead of the transaction that records
// them, since storage takes no part in a transaction. Should that
// transaction fail, dropFiles takes them out again.
func (s *Service) storeFiles(ctx context.Context, files []PageFile) ([]storedFile, error) {
	out := make([]storedFile, 0, len(files))
	names := map[string]bool{}
	for _, f := range files {
		// Caught here rather than by the table's unique index, which the
		// transaction would report as the page's address being taken.
		if names[f.Name] || !domain.ValidFileName(f.Name) {
			s.dropFiles(ctx, out)
			return nil, fmt.Errorf("page file %q is invalid or named twice", f.Name)
		}
		names[f.Name] = true
		data, err := f.Read()
		if err != nil {
			s.dropFiles(ctx, out)
			return nil, fmt.Errorf("read %s: %w", f.Name, err)
		}
		key, err := s.blobs.PutIn(ctx, storage.AreaFiles, f.Name, bytes.NewReader(data))
		if err != nil {
			s.dropFiles(ctx, out)
			return nil, fmt.Errorf("store %s: %w", f.Name, err)
		}
		sum := sha256.Sum256(data)
		out = append(out, storedFile{PageFile: f, key: key, size: int64(len(data)), sum: sum[:]})
	}
	return out, nil
}

func (s *Service) dropFiles(ctx context.Context, files []storedFile) {
	for _, f := range files {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), f.key)
	}
}

// recordFiles writes the rows of a page's stored files, in the transaction
// that writes the version naming them.
func recordFiles(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, docID uuid.UUID, files []storedFile) error {
	for _, f := range files {
		if _, err := q.CreateAttachment(ctx, sqlcgen.CreateAttachmentParams{
			ID: domain.NewID(), DocumentID: docID, Name: f.Name, MimeType: f.MIMEType,
			ByteSize: f.size, Sha256: f.sum, StorageKey: f.key, CreatedBy: &actor.ID,
		}); err != nil {
			return fmt.Errorf("record %s: %w", f.Name, err)
		}
	}
	return nil
}

// CreatePage files a page into raw at the address it names. An address that
// is taken is ErrAddressTaken: the caller chose it, and choosing another is
// the caller's to do.
func (s *Service) CreatePage(ctx context.Context, actor domain.Actor, p Page) (sqlcgen.Document, error) {
	files, err := s.storeFiles(ctx, p.Files)
	if err != nil {
		return sqlcgen.Document{}, err
	}
	doc, err := s.insertRaw(ctx, actor, rawRow{
		ingestionID: p.IngestionID, path: p.Path, slug: p.Slug, title: p.Title,
		content: p.Content, meta: s.pageMeta(p), files: files,
		payload: map[string]any{
			"space": string(sqlcgen.SpaceRaw), "address": p.Path + "/" + p.Slug,
			"ingestion_id": p.IngestionID, "imported": true,
		},
	})
	if err != nil {
		s.dropFiles(ctx, files)
	}
	return doc, err
}

// RevisePage files a newer copy of a page as the next version of the raw
// document an earlier copy became.
//
// This is not an edit. Raw is never edited, by anyone (docs/adr/0004): what
// changed is the source, and a newer copy of it arrived. The earlier version
// stays in the document's history, which is the audit trail superseding was
// meant to leave, and every link to the page still reaches it
// (docs/adr/0016). expectedVersion is the version the caller compared
// against, so a page revised by a second import in the meantime is not
// overwritten blind. The files the version brings are the page's from then
// on; the ones earlier versions named stay, since those versions do.
func (s *Service) RevisePage(ctx context.Context, actor domain.Actor, id uuid.UUID, expectedVersion int32, p Page, summary string) (sqlcgen.Document, error) {
	encodedMeta, err := json.Marshal(s.pageMeta(p))
	if err != nil {
		return sqlcgen.Document{}, err
	}
	sum := sha256.Sum256([]byte(p.Content))
	files, err := s.storeFiles(ctx, p.Files)
	if err != nil {
		return sqlcgen.Document{}, err
	}

	var revised sqlcgen.Document
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		revised, err = q.ReviseRawDocument(ctx, sqlcgen.ReviseRawDocumentParams{
			ID: id, Title: p.Title, Content: p.Content, FrontmatterExtra: encodedMeta,
			ContentHash: sum[:], SourceIngestionID: &p.IngestionID, UpdatedBy: &actor.ID,
			ExpectedVersion: expectedVersion,
		})
		if err != nil {
			return err
		}
		if err := recordFiles(ctx, q, actor, revised.ID, files); err != nil {
			return err
		}
		rev, err := q.CreateRevision(ctx, sqlcgen.CreateRevisionParams{
			ID: domain.NewID(), DocumentID: revised.ID, Version: revised.Version,
			Title: revised.Title, Path: revised.Path, Slug: revised.Slug,
			Content: revised.Content, Tags: revised.Tags, FrontmatterExtra: encodedMeta,
			ChangeKind: "content", AuthorID: &actor.ID, ChangeSummary: &summary,
			Via: domain.ViaPtr(ctx, actor),
		})
		if err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]any{
			"space": string(sqlcgen.SpaceRaw), "ingestion_id": p.IngestionID, "imported": true,
		})
		if err != nil {
			return err
		}
		_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
			ID: domain.NewID(), EventType: EventUpdated, SubjectType: "document",
			SubjectID: &revised.ID, DocumentID: &revised.ID, ActorID: &actor.ID,
			RevisionID: &rev.ID, Payload: payload,
		})
		return err
	})
	if err != nil {
		s.dropFiles(ctx, files)
		return sqlcgen.Document{}, fmt.Errorf("revise raw document: %w", err)
	}
	return revised, nil
}

// EventUpdated is written when a re-import files a newer copy of a page.
const EventUpdated = "document.updated"

func (s *Service) pageMeta(p Page) map[string]any {
	meta := map[string]any{"ingested_at": s.now().UTC().Format(time.RFC3339)}
	for k, v := range p.Meta {
		meta[k] = v
	}
	return meta
}
