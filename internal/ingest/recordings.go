package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// What a recording does through ingestion. A recording is not converted here:
// it is kept as it arrived, its page is filed saying it is being transcribed,
// and the transcript arrives later as the page's next version, from the
// transcription service (internal/recording, docs/adr/0017). Raw is still
// written only through this package.

// KeepStream stores an original of unknown length as it arrives, without
// holding it in memory, and records the ingestion, which stays 'processing'
// until it is finished. A reader that fails part-way leaves nothing behind.
func (s *Service) KeepStream(ctx context.Context, actor domain.Actor, filename, mime string, r io.Reader) (uuid.UUID, int64, error) {
	counted := &countingReader{r: r}
	key, err := s.blobs.Put(ctx, filename, counted)
	if err != nil {
		return uuid.Nil, 0, fmt.Errorf("store original: %w", err)
	}
	id := domain.NewID()
	if _, err := s.store.CreateIngestion(ctx, sqlcgen.CreateIngestionParams{
		ID: id, UserID: actor.ID, Filename: filename, MimeType: mime,
		ByteSize: counted.n, StorageKey: &key,
	}); err != nil {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
		return uuid.Nil, 0, fmt.Errorf("record ingestion: %w", err)
	}
	return id, counted.n, nil
}

// Expect records an ingestion whose original is still to come: a meeting's,
// whose page is filed while the call is on and whose recording arrives once
// the call is over (docs/adr/0018). It stays 'processing', with nothing
// stored, until KeepArrived.
func (s *Service) Expect(ctx context.Context, actor domain.Actor, filename string) (uuid.UUID, error) {
	id := domain.NewID()
	if _, err := s.store.CreateIngestion(ctx, sqlcgen.CreateIngestionParams{
		ID: id, UserID: actor.ID, Filename: filename,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("record ingestion: %w", err)
	}
	return id, nil
}

// KeepArrived stores the original an expected ingestion waited for, as it
// arrives, without holding it in memory. One kept already is left as it was,
// and what arrived again is dropped: a step taken twice keeps one copy.
func (s *Service) KeepArrived(ctx context.Context, ingestionID uuid.UUID, filename, mime string, r io.Reader) (int64, error) {
	counted := &countingReader{r: r}
	key, err := s.blobs.Put(ctx, filename, counted)
	if err != nil {
		return 0, fmt.Errorf("store original: %w", err)
	}
	n, err := s.store.SetIngestionOriginal(ctx, sqlcgen.SetIngestionOriginalParams{
		ID: ingestionID, StorageKey: &key, Filename: filename, MimeType: mime, ByteSize: counted.n,
	})
	if err != nil || n == 0 {
		_ = s.blobs.Delete(context.WithoutCancel(ctx), key)
	}
	if err != nil {
		return 0, fmt.Errorf("record the original: %w", err)
	}
	return counted.n, nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Filed is a page filed for a kept original.
type Filed struct {
	Document sqlcgen.Document
	Address  domain.Address
}

// FileOriginal files the raw page for a kept original whose text comes later:
// at the address an upload of it would get, with what it says for now. The
// ingestion stays 'processing', now naming its page, until Finish.
func (s *Service) FileOriginal(ctx context.Context, actor domain.Actor, ingestionID uuid.UUID, title, content string, meta map[string]any) (Filed, error) {
	return s.FileOriginalIn(ctx, actor, ingestionID, "", nil, title, content, meta)
}

// FileOriginalIn files a kept original's page in a raw folder of its own,
// with tags: an import's (docs/adr/0055). An empty folder is the month's, as
// FileOriginal's.
func (s *Service) FileOriginalIn(ctx context.Context, actor domain.Actor, ingestionID uuid.UUID, folder string, tags []string, title, content string, meta map[string]any) (Filed, error) {
	path := domain.NormalizePath(folder)
	if path == "" {
		path = s.now().UTC().Format("2006/01")
	}
	base := domain.Slugify(title)
	for attempt := 0; attempt < 5; attempt++ {
		slug, err := s.uniqueSlug(ctx, path, base)
		if err != nil {
			return Filed{}, err
		}
		doc, err := s.insertRaw(ctx, actor, rawRow{
			ingestionID: ingestionID, path: path, slug: slug, title: title, tags: tags,
			content: content, meta: s.pageMeta(Page{Meta: meta}),
			payload: map[string]any{
				"space": string(sqlcgen.SpaceRaw), "address": path + "/" + slug,
				"ingestion_id": ingestionID,
			},
		})
		if errors.Is(err, ErrAddressTaken) {
			// Taken between looking and writing; look again.
			continue
		}
		if err != nil {
			return Filed{}, err
		}
		if err := s.store.SetIngestionDocument(ctx, sqlcgen.SetIngestionDocumentParams{
			ID: ingestionID, DocumentID: &doc.ID,
		}); err != nil {
			return Filed{}, fmt.Errorf("record the page: %w", err)
		}
		return Filed{Document: doc, Address: domain.Address{Space: domain.SpaceRaw, Path: doc.Path, Slug: doc.Slug}}, nil
	}
	return Filed{}, domain.Conflict("could not find a free address for %q in raw:%s", title, path)
}

// ConvertedLater files what a kept original turned out to say as the next
// version of its page: the transcript of a recording, or why there is none.
// Like a re-import, this is the source's own text arriving, not an edit
// (docs/adr/0016, docs/adr/0017). A page deleted in the meantime is left
// deleted, and reported as not found.
func (s *Service) ConvertedLater(ctx context.Context, actor domain.Actor, docID, ingestionID uuid.UUID, title, content string, meta map[string]any, summary string) (sqlcgen.Document, error) {
	doc, err := s.store.GetDocument(ctx, docID)
	if err != nil {
		return sqlcgen.Document{}, fmt.Errorf("load the page: %w", err)
	}
	if doc.DeletedAt != nil {
		return sqlcgen.Document{}, domain.ErrNotFound
	}
	if title == "" {
		title = doc.Title
	}
	return s.RevisePage(ctx, actor, docID, doc.Version, Page{
		IngestionID: ingestionID, Title: title, Content: content, Meta: meta,
	}, summary)
}
