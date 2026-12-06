package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// EventCreated is written to the outbox when a raw document lands.
//
// The same event every other creation path emits, deliberately. What happened
// is that a document was created; that it arrived by upload is provenance,
// and it rides in the payload and in documents.source_ingestion_id. Giving
// ingestion its own event type meant every consumer -- indexer, link resolver,
// notifier -- needed a case for it, and the ones that did not have it silently
// skipped ingested documents: they were created, readable at their address,
// and absent from search.
const EventCreated = "document.created"

// DefaultMaxBytes caps an upload. Generous for documents, small enough that a
// single request cannot exhaust memory: converters work on the whole file.
const DefaultMaxBytes = 64 << 20

type Service struct {
	store      *store.Store
	blobs      storage.Store
	converters []Converter
	maxBytes   int64
	now        func() time.Time
}

type Option func(*Service)

func WithMaxBytes(n int64) Option         { return func(s *Service) { s.maxBytes = n } }
func WithClock(f func() time.Time) Option { return func(s *Service) { s.now = f } }
func WithConverters(c []Converter) Option { return func(s *Service) { s.converters = c } }

func New(st *store.Store, blobs storage.Store, opts ...Option) *Service {
	s := &Service{
		store: st, blobs: blobs, converters: defaultConverters(),
		maxBytes: DefaultMaxBytes, now: time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// MaxBytes is the largest file an upload may hold.
func (s *Service) MaxBytes() int64 { return s.maxBytes }

// Result describes what an ingestion produced.
type Result struct {
	IngestionID uuid.UUID
	DocumentID  uuid.UUID
	Address     domain.Address
	Title       string
	Converter   string
	// Warning is set when conversion succeeded but produced something worth a
	// second look -- a PDF that yielded almost no text, most often.
	Warning string
}

// File ingests an uploaded file: stores the original, converts it, and files
// the result in raw.
func (s *Service) File(ctx context.Context, actor domain.Actor, filename string, r io.Reader) (Result, error) {
	data, err := io.ReadAll(io.LimitReader(r, s.maxBytes+1))
	if err != nil {
		return Result{}, fmt.Errorf("read upload: %w", err)
	}
	if int64(len(data)) > s.maxBytes {
		return Result{}, domain.Invalid("file is larger than %d MB", s.maxBytes>>20)
	}
	if len(data) == 0 {
		return Result{}, domain.Invalid("file is empty")
	}
	// No title override: a file carries its own, and the converter reads it
	// from the content.
	return s.ingest(ctx, actor, intake{filename: filename, data: data})
}

// TextInput is pasted or fetched content that did not arrive as a file.
type TextInput struct {
	Title   string
	Content string
	// Source records where it came from: a URL, a Slack permalink, a person.
	Source string
	// Format hints at how to interpret Content. Empty means markdown.
	Format string
}

// Text ingests pasted content, which is how an agent files something it was
// given rather than something uploaded.
func (s *Service) Text(ctx context.Context, actor domain.Actor, in TextInput) (Result, error) {
	if in.Content == "" {
		return Result{}, domain.Invalid("no content given")
	}
	filename := in.Title
	switch in.Format {
	case "html":
		filename += ".html"
	case "text":
		filename += ".txt"
	default:
		filename += ".md"
	}
	// The caller named this, so the name stands. Letting the converter guess a
	// title from the first line would file "Vendor Reply" under whatever
	// sentence happened to open the message.
	return s.ingest(ctx, actor, intake{
		filename: filename, data: []byte(in.Content),
		source: in.Source, title: in.Title,
	})
}

// intake is one thing to ingest, however it arrived.
type intake struct {
	filename string
	data     []byte
	source   string
	// title, when set, overrides whatever the converter infers.
	title string
}

// ingest is the whole pipeline, in the order that matters.
//
// The original is stored first and is never removed on failure. A conversion
// that chokes must not cost somebody the file they already handed over, and a
// better extractor later should be able to re-run against it.
func (s *Service) ingest(ctx context.Context, actor domain.Actor, in intake) (Result, error) {
	filename, data, source := in.filename, in.data, in.source
	mime := DetectMIME(data, filename)

	key, err := s.blobs.Put(ctx, filename, bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("store original: %w", err)
	}

	ingestionID := domain.NewID()
	var sourcePtr *string
	if source != "" {
		sourcePtr = &source
	}
	if _, err := s.store.CreateIngestion(ctx, sqlcgen.CreateIngestionParams{
		ID: ingestionID, UserID: actor.ID, Filename: filename, MimeType: mime,
		ByteSize: int64(len(data)), StorageKey: &key, Source: sourcePtr,
	}); err != nil {
		return Result{}, fmt.Errorf("record ingestion: %w", err)
	}

	converter := s.pick(mime, filename)
	if converter == nil {
		reason := fmt.Sprintf("no converter for %s", mime)
		s.markFailed(ctx, ingestionID, reason)
		// The original is kept regardless, which is why this is a plain
		// rejection rather than a cleanup.
		return Result{}, domain.Invalid(
			"%s cannot be converted (%s). The file is stored and can be converted later.",
			filename, mime)
	}

	converted, err := convertSafely(converter, data, filename)
	if err != nil {
		s.markFailed(ctx, ingestionID, err.Error())
		return Result{}, domain.Invalid(
			"could not convert %s: %v. The original is stored and unchanged.", filename, err)
	}

	if in.title != "" {
		converted.Title = in.title
	}

	doc, err := s.createRawDocument(ctx, actor, ingestionID, filename, source, mime, converter.Name(), converted)
	if err != nil {
		s.markFailed(ctx, ingestionID, err.Error())
		return Result{}, err
	}

	if err := s.store.MarkIngestionReady(ctx, sqlcgen.MarkIngestionReadyParams{
		ID: ingestionID, DocumentID: &doc.ID,
	}); err != nil {
		return Result{}, fmt.Errorf("finish ingestion: %w", err)
	}

	return Result{
		IngestionID: ingestionID, DocumentID: doc.ID,
		Address: domain.Address{Space: domain.SpaceRaw, Path: doc.Path, Slug: doc.Slug},
		Title:   doc.Title, Converter: converter.Name(), Warning: converted.Warning,
	}, nil
}

// createRawDocument writes the raw document, its first revision, and the
// outbox event in one transaction.
//
// Written directly rather than through document.Service, which refuses to
// create in raw. That refusal is the point: nobody hand-writes evidence, and
// this is the one path allowed to produce it.
func (s *Service) createRawDocument(
	ctx context.Context, actor domain.Actor, ingestionID uuid.UUID,
	filename, source, mime, converterName string, converted Converted,
) (sqlcgen.Document, error) {
	now := s.now().UTC()
	path := now.Format("2006/01")

	title := converted.Title
	if title == "" {
		title = baseName(filename)
	}
	slug, err := s.uniqueSlug(ctx, path, domain.Slugify(title))
	if err != nil {
		return sqlcgen.Document{}, err
	}

	// Provenance lives in the document itself, so an export carries it and an
	// agent reading the raw file can see where it came from.
	meta := map[string]any{
		"original_filename": filename,
		"mime_type":         mime,
		"ingested_at":       now.Format(time.RFC3339),
		"converter":         converterName,
	}
	if source != "" {
		meta["source"] = source
	}
	// Whatever the converter learned in passing -- page and row counts, a
	// detected encoding -- rides along beside it.
	for k, v := range converted.Meta {
		if _, taken := meta[k]; !taken {
			meta[k] = v
		}
	}

	return s.insertRaw(ctx, actor, rawRow{
		ingestionID: ingestionID, path: path, slug: slug, title: title,
		content: converted.Markdown, meta: meta,
		payload: map[string]any{
			"space": string(sqlcgen.SpaceRaw), "address": path + "/" + slug,
			"ingestion_id": ingestionID, "filename": filename,
			"mime_type": mime, "converter": converterName,
		},
	})
}

// rawRow is one raw document about to be written.
type rawRow struct {
	ingestionID uuid.UUID
	path, slug  string
	title       string
	// tags are the page's, given by whoever filed it; none by default.
	tags    []string
	content string
	meta    map[string]any
	payload map[string]any
	// files are the page's own files, already in storage, recorded with
	// the document.
	files []storedFile
}

// insertRaw writes a raw document, its first revision, and the outbox event in
// one transaction.
func (s *Service) insertRaw(ctx context.Context, actor domain.Actor, r rawRow) (sqlcgen.Document, error) {
	encodedMeta, err := json.Marshal(r.meta)
	if err != nil {
		return sqlcgen.Document{}, err
	}

	sum := sha256.Sum256([]byte(r.content))
	var created sqlcgen.Document

	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		created, err = q.CreateDocument(ctx, sqlcgen.CreateDocumentParams{
			ID: domain.NewID(), Space: sqlcgen.SpaceRaw, Path: r.path, Slug: r.slug,
			Title: r.title, Content: r.content, FrontmatterExtra: encodedMeta,
			Tags: orNoTags(r.tags), Status: sqlcgen.DocumentStatusActive,
			ContentHash: sum[:], CreatedBy: actor.ID, SourceIngestionID: &r.ingestionID,
		})
		if err != nil {
			return err
		}

		rev, err := q.CreateRevision(ctx, sqlcgen.CreateRevisionParams{
			ID: domain.NewID(), DocumentID: created.ID, Version: created.Version,
			Title: r.title, Path: r.path, Slug: r.slug, Content: r.content,
			Tags: orNoTags(r.tags), FrontmatterExtra: encodedMeta,
			ChangeKind: "create", AuthorID: &actor.ID, Via: domain.ViaPtr(ctx, actor),
		})
		if err != nil {
			return err
		}
		if err := recordFiles(ctx, q, actor, created.ID, r.files); err != nil {
			return err
		}
		// Filed for an automation, from what it got through a connection: the
		// page is marked in the same transaction, so it is never readable
		// beyond whom may see that data, not even for a moment
		// (docs/adr/0038, docs/adr/0055).
		if m, ok := domain.MarksFrom(ctx); ok {
			if err := q.MarkSources(ctx, sqlcgen.MarkSourcesParams{
				DocumentID: created.ID, ConnectionIds: noneIfNil(m.Connections), AutomationID: m.Automation,
				PageIds: noneIfNil(m.Pages),
			}); err != nil {
				return fmt.Errorf("mark where its data came from: %w", err)
			}
		}

		payload, err := json.Marshal(r.payload)
		if err != nil {
			return err
		}
		_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
			ID: domain.NewID(), EventType: EventCreated, SubjectType: "document",
			SubjectID: &created.ID, DocumentID: &created.ID, ActorID: &actor.ID,
			RevisionID: &rev.ID, Payload: payload,
		})
		return err
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			return sqlcgen.Document{}, fmt.Errorf("create raw document: %w", ErrAddressTaken)
		}
		return sqlcgen.Document{}, fmt.Errorf("create raw document: %w", err)
	}
	return created, nil
}

// uniqueSlug appends a suffix rather than overwriting.
//
// Ingesting the same file twice produces two documents on purpose: they may
// differ, and deciding they are the same is a judgement, not a hash comparison.
func (s *Service) uniqueSlug(ctx context.Context, path, base string) (string, error) {
	if base == "" {
		base = "document"
	}
	candidate := base
	for attempt := 2; attempt < 200; attempt++ {
		_, err := s.store.GetDocumentByAddress(ctx, sqlcgen.GetDocumentByAddressParams{
			Space: sqlcgen.SpaceRaw, Path: path, Slug: candidate,
		})
		if store.IsNotFound(err) {
			return candidate, nil
		}
		if err != nil {
			return "", fmt.Errorf("check address: %w", err)
		}
		candidate = fmt.Sprintf("%s-%d", base, attempt)
	}
	return "", domain.Conflict("too many documents named %q in raw:%s", base, path)
}

func (s *Service) pick(mime, filename string) Converter {
	for _, c := range s.converters {
		if c.Handles(mime, filename) {
			return c
		}
	}
	return nil
}

func (s *Service) markFailed(ctx context.Context, id uuid.UUID, reason string) {
	_ = s.store.MarkIngestionFailed(ctx, sqlcgen.MarkIngestionFailedParams{
		ID: id, Error: &reason,
	})
}

// Record is one past ingestion, as a person would want it reported.
type Record struct {
	ID       uuid.UUID
	Filename string
	MimeType string
	ByteSize int64
	Status   string
	// Error says why it failed. A failed ingestion has no Address, except a
	// recording, whose page is filed before it is transcribed and stays when
	// transcribing it fails.
	Error     string
	Address   string
	Source    string
	CreatedAt time.Time
	// Transcription is set for a recording: where its transcript stands
	// (internal/recording), and how far the service has got, when it says.
	Transcription string
	Progress      *float64
}

// Recent lists what this actor has ingested, newest first.
//
// Scoped to the caller with no permission check of its own because it is their
// own upload history: it lists nothing they did not personally submit.
func (s *Service) Recent(ctx context.Context, actor domain.Actor, limit int) ([]Record, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.store.ListIngestions(ctx, sqlcgen.ListIngestionsParams{
		UserID: actor.ID, RowLimit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list ingestions: %w", err)
	}

	out := make([]Record, 0, len(rows))
	for _, r := range rows {
		rec := Record{
			ID: r.ID, Filename: r.Filename, MimeType: r.MimeType,
			ByteSize: r.ByteSize, Status: r.Status, CreatedAt: r.CreatedAt,
		}
		if r.Error != nil {
			rec.Error = *r.Error
		}
		if r.Source != nil {
			rec.Source = *r.Source
		}
		if r.RecordingStatus != nil {
			rec.Transcription = *r.RecordingStatus
			if r.RecordingProgress != nil {
				p := float64(*r.RecordingProgress)
				rec.Progress = &p
			}
		}
		if r.Space != nil && r.Path != nil && r.Slug != nil {
			rec.Address = domain.Address{
				Space: domain.Space(*r.Space), Path: *r.Path, Slug: *r.Slug,
			}.String()
		}
		out = append(out, rec)
	}
	return out, nil
}

func orNoTags(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

func noneIfNil(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}
