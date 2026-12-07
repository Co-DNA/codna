// Package recording turns audio and video into raw transcripts.
//
// A recording arrives whole, or in pieces: a file uploaded a few megabytes at
// a time, a meeting recorded in the browser a few seconds at a time, so that a
// closed tab or a dead phone loses only what had not been sent. It is kept
// byte for byte as the original of a raw page, which is filed at once. The
// recording is then sent to the transcription service (docs/transcription.md),
// and its transcript becomes the page's next version. Without a service, the
// recording is kept and its page says it was not transcribed.
//
// The core transcribes nothing and knows nothing of engines or training: it
// shows what the service reports (docs/adr/0010, docs/adr/0017).
package recording

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gabriel-vasile/mimetype"
	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/meet"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// Statuses a recording moves through.
const (
	// StatusUploading: pieces are arriving.
	StatusUploading = "uploading"
	// StatusQueued: all of it is here, waiting for the worker.
	StatusQueued = "queued"
	// StatusTranscribing: the service has it.
	StatusTranscribing = "transcribing"
	StatusDone         = "done"
	StatusFailed       = "failed"
	// StatusUntranscribed: kept, with no service to transcribe it.
	StatusUntranscribed = "untranscribed"
	// StatusMeeting: a meeting still on, or being put together, at the
	// meetings service.
	StatusMeeting = "meeting"
)

// Where a recording came from.
const (
	SourceUpload  = "upload"
	SourceBrowser = "browser"
	// SourceMeeting: a meeting held through the meetings service.
	SourceMeeting = "meeting"
	// SourceTeams: a Teams meeting's recording, fetched from Microsoft Graph
	// for the person who organised it (docs/adr/0041).
	SourceTeams = "teams"
	// SourceImport: a file an automation's script fetched from a connection
	// (docs/adr/0055).
	SourceImport = "import"
)

// MaxPieceBytes is the most one piece may hold: under the 64 MB a proxy in
// front of CoDNA commonly accepts, so a recording of any length gets through
// one that takes no more.
const MaxPieceBytes = 32 << 20

// DefaultMaxBytes is the largest recording, unless CODNA_MAX_RECORDING says
// otherwise: an hour or two of video.
const DefaultMaxBytes = 4 << 30

// maxPieces bounds how many pieces one recording may arrive in: a day of
// five-second pieces, with room.
const maxPieces = 100_000

// sniffBytes is how much of a recording is read to tell what it is.
const sniffBytes = 3072

type Service struct {
	store  *store.Store
	ingest *ingest.Service
	blobs  storage.Store
	// transcriber is the service; nil keeps recordings untranscribed.
	transcriber *transcribe.Client
	// meetings is the meetings service; nil holds no meetings. workspace is
	// the name everyone in a call is shown.
	meetings  *meet.Client
	workspace string
	// publicURL is where people reach this CoDNA, for a meeting's page link.
	publicURL string
	maxBytes  int64
	log       *slog.Logger

	workerID   string
	lease      time.Duration
	renewEvery time.Duration
	poll       time.Duration
	wake       chan struct{}
	// idleFinish is how long a browser recording may go without a piece
	// before what arrived is transcribed; abandonAfter is how long an
	// unfinished upload is kept.
	idleFinish   time.Duration
	abandonAfter time.Duration
	tidyEvery    time.Duration
	lastTidy     time.Time
	// backoff is the first wait after a failure that may pass; it doubles.
	backoff     time.Duration
	maxFailures int32
	maxWait     time.Duration
	// meetPoll is how often a meeting still on is asked after;
	// meetMaxWait how long it may take to be ready.
	meetPoll    time.Duration
	meetMaxWait time.Duration

	policy policyCache
}

type Option func(*Service)

func WithTranscriber(c *transcribe.Client) Option { return func(s *Service) { s.transcriber = c } }
func WithMaxBytes(n int64) Option                 { return func(s *Service) { s.maxBytes = n } }
func WithLogger(l *slog.Logger) Option            { return func(s *Service) { s.log = l } }
func WithWorkerID(id string) Option               { return func(s *Service) { s.workerID = id } }
func WithPoll(d time.Duration) Option             { return func(s *Service) { s.poll = d } }

// WithMeetings holds meetings through the meetings service, showing
// everyone in a call the workspace's name. publicURL is where people reach
// this CoDNA, so the service can link back to a meeting's page; one that is
// not an absolute http(s) URL sends no link, since the service would refuse
// the meeting for it.
func WithMeetings(c *meet.Client, workspace, publicURL string) Option {
	return func(s *Service) {
		s.meetings, s.workspace = c, workspace
		s.publicURL = ""
		if u, err := url.Parse(strings.TrimSpace(publicURL)); err == nil &&
			(u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			s.publicURL = strings.TrimRight(u.String(), "/")
		}
	}
}

// WithMeetPoll sets how often a meeting still on is asked after.
func WithMeetPoll(d time.Duration) Option { return func(s *Service) { s.meetPoll = d } }

// WithBackoff sets the first wait after a failure that may pass, which
// doubles with each one after it, up to ten minutes.
func WithBackoff(d time.Duration) Option { return func(s *Service) { s.backoff = d } }

// WithLease sets how long a claim on a recording lasts, and how often a worker
// renews it during a long step.
func WithLease(lease, renewEvery time.Duration) Option {
	return func(s *Service) { s.lease, s.renewEvery = lease, renewEvery }
}

func New(st *store.Store, ing *ingest.Service, blobs storage.Store, opts ...Option) *Service {
	host, _ := os.Hostname()
	s := &Service{
		store: st, ingest: ing, blobs: blobs, maxBytes: DefaultMaxBytes, log: slog.Default(),
		workerID: fmt.Sprintf("%s-%d", host, time.Now().UnixNano()%1e6),
		lease:    2 * time.Minute, renewEvery: 30 * time.Second, poll: 5 * time.Second,
		wake:       make(chan struct{}, 1),
		idleFinish: 24 * time.Hour, abandonAfter: 7 * 24 * time.Hour, tidyEvery: 10 * time.Minute,
		backoff: 10 * time.Second, maxFailures: 12, maxWait: 12 * time.Hour,
		meetPoll: 30 * time.Second, meetMaxWait: 24 * time.Hour, workspace: "CoDNA",
	}
	for _, o := range opts {
		o(s)
	}
	if s.maxBytes <= 0 {
		s.maxBytes = DefaultMaxBytes
	}
	return s
}

// Transcribes says whether a transcription service is configured.
func (s *Service) Transcribes() bool { return s.transcriber != nil }

// MaxBytes is the largest recording taken.
func (s *Service) MaxBytes() int64 { return s.maxBytes }

// Recording is one recording, as the person who made it sees it.
type Recording struct {
	ID            uuid.UUID
	Title         string
	Filename      string
	MIMEType      string
	Source        string
	Status        string
	Pieces        int
	Bytes         int64
	ExpectedBytes *int64
	// Ingestion is its kept original, once put together.
	Ingestion *uuid.UUID
	// Document and Address are its raw page, once filed.
	Document *uuid.UUID
	Address  string
	Progress *float64
	Error    string
	Created  time.Time
	Received *time.Time
	Finished *time.Time
	// Transcribed is when the transcript arrived.
	Transcribed *time.Time
	// Mine says the one asking made it, and CanRetry that they may ask for
	// it to be transcribed again.
	Mine     bool
	CanRetry bool
	// CanNameSpeakers says the one asking may say who its transcript's
	// speakers are (docs/adr/0067): they can read it.
	CanNameSpeakers bool
	// VoicedSpeakers is the speakers, as the page names them now, whose
	// voice the recording has a voiceprint of: naming one of them remembers
	// their voice, for the one who names them. Only for whoever may.
	VoicedSpeakers []string
	// Meeting is set on a recording of a meeting.
	Meeting *Meeting
	// CutShort is set on a recording whose file arrived cut short: a
	// download that stopped part-way.
	CutShort *CutShort
}

func (s *Service) view(ctx context.Context, actor domain.Actor, r sqlcgen.Recording) Recording {
	v := Recording{
		ID: r.ID, Title: r.Title, Filename: r.Filename, MIMEType: r.MimeType, Source: r.Source,
		Status: r.Status, Pieces: int(r.Pieces), Bytes: r.ByteSize, ExpectedBytes: r.ExpectedBytes,
		Ingestion: r.IngestionID, Document: r.DocumentID, Created: r.CreatedAt, Received: r.ReceivedAt,
		Finished: r.FinishedAt, Transcribed: r.TranscribedAt, Mine: r.UserID == actor.ID,
		CutShort: cutShortOf(r),
	}
	if r.Progress != nil {
		p := float64(*r.Progress)
		v.Progress = &p
	}
	if r.Error != nil {
		v.Error = *r.Error
	}
	v.CanNameSpeakers = s.canName(ctx, actor, r)
	if r.DocumentID != nil {
		if d, err := s.store.GetDocument(ctx, *r.DocumentID); err == nil && d.DeletedAt == nil {
			v.Address = domain.Address{Space: domain.Space(d.Space), Path: d.Path, Slug: d.Slug}.String()
			if v.CanNameSpeakers && len(r.Voiceprints) > 0 {
				meta := map[string]any{}
				_ = json.Unmarshal(d.FrontmatterExtra, &meta)
				v.VoicedSpeakers = voicedSpeakers(r, meta)
			}
		}
	}
	v.CanRetry = v.Mine && s.transcriber != nil && r.DocumentID != nil &&
		(r.Status == StatusFailed || r.Status == StatusUntranscribed) && kept(r)
	if r.Source == SourceMeeting {
		if m, err := s.store.GetMeeting(ctx, r.ID); err == nil {
			parts, _ := s.store.MeetingParts(ctx, r.ID)
			v.Meeting = s.meetingView(m, r, parts, v.Mine)
		}
	}
	return v
}

// kept says the recording itself is here: always, once it is filed, except
// for a meeting, whose recording arrives once the call is over, or never.
func kept(r sqlcgen.Recording) bool {
	return r.Source != SourceMeeting || r.ByteSize > 0
}

/* ------------------------------------------------------------ uploading -- */

// CreateInput starts a recording that will arrive in pieces.
type CreateInput struct {
	Title    string
	Filename string
	Source   string
	// Size is what a file upload will come to, when known.
	Size *int64
}

// Create starts a recording that arrives in pieces.
func (s *Service) Create(ctx context.Context, actor domain.Actor, in CreateInput) (Recording, error) {
	if err := person(actor); err != nil {
		return Recording{}, err
	}
	source := in.Source
	if source == "" {
		source = SourceUpload
	}
	if source != SourceUpload && source != SourceBrowser {
		return Recording{}, domain.Invalid("source is upload or browser")
	}
	filename := cleanFilename(in.Filename)
	if filename == "" {
		filename = "recording"
	}
	if in.Size != nil {
		if *in.Size <= 0 {
			return Recording{}, domain.Invalid("the file is empty")
		}
		if *in.Size > s.maxBytes {
			return Recording{}, tooLong(s.maxBytes)
		}
	}
	title := cleanTitle(in.Title, filename)
	row, err := s.store.CreateRecording(ctx, sqlcgen.CreateRecordingParams{
		ID: domain.NewID(), UserID: actor.ID, Title: title, Filename: filename,
		Source: source, ExpectedBytes: in.Size,
	})
	if err != nil {
		return Recording{}, fmt.Errorf("record recording: %w", err)
	}
	return s.view(ctx, actor, row), nil
}

// Get is one of the caller's recordings. Someone else's is not found.
func (s *Service) Get(ctx context.Context, actor domain.Actor, id uuid.UUID) (Recording, error) {
	row, err := s.own(ctx, actor, id)
	if err != nil {
		return Recording{}, err
	}
	return s.view(ctx, actor, row), nil
}

// List is the caller's recordings, newest first; unfinished only, if asked.
func (s *Service) List(ctx context.Context, actor domain.Actor, unfinished bool, limit int) ([]Recording, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.store.ListRecordings(ctx, sqlcgen.ListRecordingsParams{
		UserID: actor.ID, OnlyUploading: unfinished, RowLimit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list recordings: %w", err)
	}
	out := make([]Recording, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.view(ctx, actor, r))
	}
	return out, nil
}

// Unfiled is the caller's recordings that have no original yet: still
// arriving, or waiting to be put together. The list of ingestions, which
// begins once a recording is kept, cannot show them.
func (s *Service) Unfiled(ctx context.Context, actor domain.Actor, limit int) ([]Recording, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.store.UnfiledRecordings(ctx, sqlcgen.UnfiledRecordingsParams{UserID: actor.ID, RowLimit: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list recordings: %w", err)
	}
	out := make([]Recording, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.view(ctx, actor, r))
	}
	return out, nil
}

func (s *Service) own(ctx context.Context, actor domain.Actor, id uuid.UUID) (sqlcgen.Recording, error) {
	row, err := s.store.GetRecording(ctx, id)
	if err != nil || row.UserID != actor.ID {
		return sqlcgen.Recording{}, domain.DeniedRead("recording")
	}
	return row, nil
}

// OutOfOrder is a piece sent ahead of one still missing. Next is the piece
// the recording waits for.
type OutOfOrder struct{ Next int }

func (e *OutOfOrder) Error() string {
	return fmt.Sprintf("piece %d is the next this recording needs", e.Next)
}

func (e *OutOfOrder) Unwrap() error { return domain.ErrConflict }

// AddPiece takes piece n of a recording. Pieces arrive in order from 0; the
// same piece sent again is taken as already here, so a sender that did not
// hear back can simply send it again.
func (s *Service) AddPiece(ctx context.Context, actor domain.Actor, id uuid.UUID, n int, body io.Reader) (Recording, error) {
	row, err := s.own(ctx, actor, id)
	if err != nil {
		return Recording{}, err
	}
	if n < 0 || n >= maxPieces {
		return Recording{}, domain.Invalid("a recording arrives in at most %d pieces", maxPieces)
	}
	if n < int(row.Pieces) {
		return s.samePiece(ctx, actor, row, n, body)
	}
	if row.Status != StatusUploading {
		return Recording{}, domain.Conflict("this recording is finished, and takes no more pieces")
	}
	if n > int(row.Pieces) {
		return Recording{}, &OutOfOrder{Next: int(row.Pieces)}
	}

	limited := io.LimitReader(body, MaxPieceBytes+1)
	mime := row.MimeType
	if n == 0 {
		head := make([]byte, sniffBytes)
		k, err := io.ReadFull(limited, head)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return Recording{}, domain.Invalid("the piece did not arrive whole")
		}
		head = head[:k]
		if mime, err = Sniff(head); err != nil {
			return Recording{}, err
		}
		limited = io.MultiReader(bytes.NewReader(head), limited)
	}

	sum := sha256.New()
	counted := &counter{r: io.TeeReader(limited, sum)}
	key, err := s.blobs.PutIn(ctx, storage.AreaUploads, row.Filename, counted)
	if err != nil {
		return Recording{}, fmt.Errorf("store piece: %w", err)
	}
	drop := func() { _ = s.blobs.Delete(context.WithoutCancel(ctx), key) }
	switch {
	case counted.n == 0:
		drop()
		return Recording{}, domain.Invalid("the piece is empty")
	case counted.n > MaxPieceBytes:
		drop()
		return Recording{}, domain.Invalid("a piece holds at most %d MiB", MaxPieceBytes>>20)
	case row.ByteSize+counted.n > s.maxBytes:
		drop()
		return Recording{}, tooLong(s.maxBytes)
	}

	added := false
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.InsertRecordingPiece(ctx, sqlcgen.InsertRecordingPieceParams{
			RecordingID: id, N: int32(n), StorageKey: key, ByteSize: counted.n, Sha256: sum.Sum(nil),
		}); err != nil {
			return err
		}
		rows, err := q.AddRecordingPiece(ctx, sqlcgen.AddRecordingPieceParams{
			ID: id, N: int32(n), ByteSize: counted.n, MimeType: mime,
		})
		if err != nil {
			return err
		}
		if rows == 0 {
			return errRaced
		}
		added = true
		return nil
	})
	if !added {
		drop()
		if err != nil && !errors.Is(err, errRaced) && !store.IsUniqueViolation(err) {
			return Recording{}, fmt.Errorf("record piece: %w", err)
		}
		// Another request took this place first: most often the same piece,
		// sent again by a sender that gave up waiting on the first.
		fresh, err := s.own(ctx, actor, id)
		if err != nil {
			return Recording{}, err
		}
		if n < int(fresh.Pieces) {
			return s.compare(ctx, actor, fresh, n, sum.Sum(nil))
		}
		return Recording{}, domain.Conflict("this recording is finished, and takes no more pieces")
	}
	row, err = s.own(ctx, actor, id)
	if err != nil {
		return Recording{}, err
	}
	return s.view(ctx, actor, row), nil
}

var errRaced = errors.New("piece raced")

// samePiece answers a piece that is already here: the same bytes are fine,
// other bytes are a sender confused about which piece it is on.
func (s *Service) samePiece(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, n int, body io.Reader) (Recording, error) {
	sum := sha256.New()
	if _, err := io.Copy(sum, io.LimitReader(body, MaxPieceBytes+1)); err != nil {
		return Recording{}, domain.Invalid("the piece did not arrive whole")
	}
	return s.compare(ctx, actor, row, n, sum.Sum(nil))
}

func (s *Service) compare(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, n int, sum []byte) (Recording, error) {
	held, err := s.store.GetRecordingPiece(ctx, sqlcgen.GetRecordingPieceParams{RecordingID: row.ID, N: int32(n)})
	if err == nil && !bytes.Equal(held.Sha256, sum) {
		return Recording{}, domain.Conflict("piece %d is already here, with other bytes", n)
	}
	// Not found means the pieces were put together already, which a piece
	// sent again after its recording was finished is no reason to refuse.
	return s.view(ctx, actor, row), nil
}

// Finish says every piece has been sent: pieces is how many, so a missing
// one is noticed. The recording goes to the worker.
func (s *Service) Finish(ctx context.Context, actor domain.Actor, id uuid.UUID, pieces int) (Recording, error) {
	row, err := s.own(ctx, actor, id)
	if err != nil {
		return Recording{}, err
	}
	if row.Status != StatusUploading {
		// Finished already: a second Finish, from a sender that did not hear
		// back from the first, gets the same answer.
		return s.view(ctx, actor, row), nil
	}
	if pieces > 0 && pieces != int(row.Pieces) {
		return Recording{}, &OutOfOrder{Next: int(row.Pieces)}
	}
	if row.Pieces == 0 {
		return Recording{}, domain.Invalid("nothing of this recording has arrived")
	}
	if row.ExpectedBytes != nil && row.ByteSize != *row.ExpectedBytes {
		return Recording{}, domain.Invalid("%d of %d bytes arrived; send the rest before finishing",
			row.ByteSize, *row.ExpectedBytes)
	}
	attempt := domain.NewID()
	if _, err := s.store.FinishRecordingUpload(ctx, sqlcgen.FinishRecordingUploadParams{ID: id, Attempt: &attempt}); err != nil {
		return Recording{}, fmt.Errorf("finish recording: %w", err)
	}
	s.poke()
	row, err = s.own(ctx, actor, id)
	if err != nil {
		return Recording{}, err
	}
	return s.view(ctx, actor, row), nil
}

// Discard throws away a recording still arriving, and what arrived of it.
func (s *Service) Discard(ctx context.Context, actor domain.Actor, id uuid.UUID) error {
	row, err := s.own(ctx, actor, id)
	if err != nil {
		return err
	}
	if row.Status != StatusUploading {
		return domain.Conflict("this recording is finished; delete its page instead")
	}
	return s.remove(ctx, row.ID)
}

func (s *Service) remove(ctx context.Context, id uuid.UUID) error {
	if err := s.dropPieces(ctx, id); err != nil {
		return err
	}
	return s.store.DeleteRecording(ctx, id)
}

// Upload takes a whole recording in one request, keeps it, and files its page.
func (s *Service) Upload(ctx context.Context, actor domain.Actor, filename, title string, r io.Reader) (Recording, error) {
	return s.whole(ctx, actor, filename, title, SourceUpload, r)
}

// Fetched files a whole recording CoDNA fetched for someone, from a meeting
// they organised elsewhere (source names where: SourceTeams). It is theirs
// and private to them, exactly as if they had uploaded it.
func (s *Service) Fetched(ctx context.Context, actor domain.Actor, source, filename, title string, r io.Reader) (Recording, error) {
	if source != SourceTeams {
		return Recording{}, fmt.Errorf("recording: unknown source %q", source)
	}
	return s.whole(ctx, actor, filename, title, source, r)
}

// Import is a file an automation fetched from a connection, to keep as a
// recording (docs/adr/0055): where its page goes, its title and tags, and
// which connection it came from, which the page says.
type Import struct {
	Filename   string
	Title      string
	Into       string
	Tags       []string
	Connection string
}

// Imported files a whole recording an automation fetched for its owner, from
// a connection. It is theirs and private to them, exactly as if they had
// uploaded it, in the raw folder the script named.
func (s *Service) Imported(ctx context.Context, actor domain.Actor, in Import, r io.Reader) (Recording, error) {
	return s.keep(ctx, actor, in.Filename, in.Title, SourceImport, in.Connection, r, func(row sqlcgen.Recording, ingestionID uuid.UUID, p page) (ingest.Filed, error) {
		return s.ingest.FileOriginalIn(ctx, actor, ingestionID, in.Into, in.Tags, row.Title, p.content, p.meta)
	})
}

func (s *Service) whole(ctx context.Context, actor domain.Actor, filename, title, source string, r io.Reader) (Recording, error) {
	return s.keep(ctx, actor, filename, title, source, "", r, func(row sqlcgen.Recording, ingestionID uuid.UUID, p page) (ingest.Filed, error) {
		return s.ingest.FileOriginal(ctx, actor, ingestionID, row.Title, p.content, p.meta)
	})
}

// keep keeps a whole recording and files its page with file. connection is
// the one an import came from, else "".
func (s *Service) keep(ctx context.Context, actor domain.Actor, filename, title, source, connection string, r io.Reader,
	file func(row sqlcgen.Recording, ingestionID uuid.UUID, p page) (ingest.Filed, error)) (Recording, error) {
	var from *string
	if connection != "" {
		from = &connection
	}
	if err := person(actor); err != nil {
		return Recording{}, err
	}
	filename = cleanFilename(filename)
	if filename == "" {
		filename = "recording"
	}
	head := make([]byte, sniffBytes)
	k, err := io.ReadFull(r, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return Recording{}, domain.Invalid("the upload did not arrive whole")
	}
	if k == 0 {
		return Recording{}, domain.Invalid("the file is empty")
	}
	mime, err := Sniff(head[:k])
	if err != nil {
		return Recording{}, err
	}
	watch := &cutWatch{}
	limited := &limit{r: io.TeeReader(io.MultiReader(bytes.NewReader(head[:k]), r), watch), left: s.maxBytes}
	ingestionID, size, err := s.ingest.KeepStream(ctx, actor, filename, mime, limited)
	if errors.Is(err, errTooLong) {
		return Recording{}, tooLong(s.maxBytes)
	}
	if err != nil {
		return Recording{}, err
	}

	row := sqlcgen.Recording{ID: domain.NewID(), UserID: actor.ID, Title: cleanTitle(title, filename),
		Filename: filename, MimeType: mime, Source: source, ByteSize: size, Connection: from}
	row.CutShort = s.cutShort(row, watch.result(size))
	filed, err := file(row, ingestionID, s.firstPage(row))
	if err != nil {
		_ = s.ingest.Finish(ctx, ingestionID, "could not file its page")
		return Recording{}, err
	}
	status := StatusQueued
	if s.transcriber == nil {
		status = StatusUntranscribed
	}
	attempt := domain.NewID()
	created, err := s.store.CreateWholeRecording(ctx, sqlcgen.CreateWholeRecordingParams{
		ID: row.ID, UserID: actor.ID, Title: row.Title, Filename: filename, MimeType: mime,
		Source: source, Status: status, ByteSize: size, IngestionID: &ingestionID,
		DocumentID: &filed.Document.ID, Attempt: &attempt, Connection: from, CutShort: row.CutShort,
	})
	if err != nil {
		return Recording{}, fmt.Errorf("record recording: %w", err)
	}
	if status == StatusUntranscribed {
		if err := s.store.MarkIngestionReady(ctx, sqlcgen.MarkIngestionReadyParams{
			ID: ingestionID, DocumentID: &filed.Document.ID,
		}); err != nil {
			return Recording{}, fmt.Errorf("finish ingestion: %w", err)
		}
	}
	s.poke()
	return s.view(ctx, actor, created), nil
}

// cutShort is what a recording's row keeps of a file that arrived cut short,
// nil for a whole one. Whoever sent it is told on its page and wherever they
// sent it from (docs/ingestion.md, "A file cut short").
func (s *Service) cutShort(row sqlcgen.Recording, c *CutShort) []byte {
	if c == nil {
		return nil
	}
	b, err := json.Marshal(c)
	if err != nil {
		return nil
	}
	s.log.Info("recording cut short", "recording_id", row.ID, "bytes", row.ByteSize,
		"whole_bytes", c.WholeBytes, "length", c.Length, "sound", c.Sound)
	return b
}

// cutShortOf reads back what a row keeps of a file cut short.
func cutShortOf(r sqlcgen.Recording) *CutShort {
	if len(r.CutShort) == 0 {
		return nil
	}
	var c CutShort
	if json.Unmarshal(r.CutShort, &c) != nil {
		return nil
	}
	return &c
}

// Retry asks for a recording to be transcribed again: one that failed, or one
// kept untranscribed before a service was set up. Its page gains a version
// when the transcript arrives.
func (s *Service) Retry(ctx context.Context, actor domain.Actor, id uuid.UUID) (Recording, error) {
	row, err := s.own(ctx, actor, id)
	if err != nil {
		return Recording{}, err
	}
	if s.transcriber == nil {
		return Recording{}, domain.Invalid("this CoDNA has no transcription service")
	}
	if row.Status != StatusFailed && row.Status != StatusUntranscribed {
		return s.view(ctx, actor, row), nil
	}
	if !kept(row) {
		return Recording{}, domain.Invalid("this meeting's recording never reached CoDNA, so there is nothing to transcribe")
	}
	attempt := domain.NewID()
	if _, err := s.store.RequeueRecording(ctx, sqlcgen.RequeueRecordingParams{ID: id, Attempt: &attempt}); err != nil {
		return Recording{}, fmt.Errorf("requeue recording: %w", err)
	}
	if row.IngestionID != nil {
		// Processing again, so what was uploaded says so too.
		_ = s.store.SetIngestionProcessing(ctx, *row.IngestionID)
	}
	s.poke()
	row, err = s.own(ctx, actor, id)
	if err != nil {
		return Recording{}, err
	}
	return s.view(ctx, actor, row), nil
}

// ForDocument is the recording a raw page holds, for someone who can read the
// page; false when it holds none.
func (s *Service) ForDocument(ctx context.Context, actor domain.Actor, docID uuid.UUID) (Recording, bool) {
	row, err := s.store.RecordingForDocument(ctx, &docID)
	if err != nil {
		return Recording{}, false
	}
	return s.view(ctx, actor, row), true
}

// ForIngestion is the recording an ingestion kept, for its uploader.
func (s *Service) ForIngestion(ctx context.Context, actor domain.Actor, ingestionID uuid.UUID) (Recording, bool) {
	row, err := s.store.RecordingForIngestion(ctx, &ingestionID)
	if err != nil || row.UserID != actor.ID {
		return Recording{}, false
	}
	return s.view(ctx, actor, row), true
}

// Media is a raw page's recording: its bytes, for someone who can read the
// page. The caller checks that they can.
type Media struct {
	Body     io.ReadCloser
	MIMEType string
	Filename string
	Size     int64
	Modified time.Time
}

func (s *Service) Media(ctx context.Context, docID uuid.UUID) (Media, error) {
	row, err := s.store.RecordingForDocument(ctx, &docID)
	if err != nil || row.IngestionID == nil {
		return Media{}, domain.ErrNotFound
	}
	ing, err := s.store.GetIngestion(ctx, *row.IngestionID)
	if err != nil || ing.StorageKey == nil {
		return Media{}, domain.ErrNotFound
	}
	body, err := s.blobs.Get(ctx, *ing.StorageKey)
	if err != nil {
		return Media{}, domain.ErrNotFound
	}
	return Media{Body: body, MIMEType: ing.MimeType, Filename: ing.Filename, Size: ing.ByteSize, Modified: ing.CreatedAt}, nil
}

/* --------------------------------------------------------------- helpers -- */

// Sniff tells what a recording is from its first bytes, and refuses what is
// not audio or video.
func Sniff(head []byte) (string, error) {
	mime := mimetype.Detect(head).String()
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = mime[:i]
	}
	if !IsMedia(mime) {
		return "", domain.Invalid("this is not audio or video (it looks like %s)", mime)
	}
	return mime, nil
}

// IsMedia says whether a type is one a recording can be.
func IsMedia(mime string) bool {
	return strings.HasPrefix(mime, "audio/") || strings.HasPrefix(mime, "video/")
}

func person(actor domain.Actor) error {
	if actor.ID == uuid.Nil || actor.IsManagement() {
		return domain.Denied("record", domain.Decision{Reason: "only a person can add a recording"})
	}
	return nil
}

func tooLong(max int64) error {
	return domain.Invalid("this recording is larger than the %s this CoDNA takes", size(max))
}

func size(n int64) string {
	if n >= 1<<30 && n%(1<<30) == 0 {
		return fmt.Sprintf("%d GiB", n>>30)
	}
	return fmt.Sprintf("%d MiB", n>>20)
}

func cleanFilename(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if name == "." || name == "/" {
		return ""
	}
	if len(name) > 200 {
		ext := filepath.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		name = name[:200-len(ext)] + ext
	}
	return strings.ToValidUTF8(name, "")
}

func cleanTitle(title, filename string) string {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		title = strings.TrimSuffix(filename, filepath.Ext(filename))
	}
	if title == "" {
		title = "Recording"
	}
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200])
	}
	return title
}

type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

var errTooLong = errors.New("recording too long")

// limit fails a read past its allowance, so storing it fails and nothing of
// it is kept.
type limit struct {
	r    io.Reader
	left int64
}

func (l *limit) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.left -= int64(n)
	if l.left < 0 {
		return n, errTooLong
	}
	return n, err
}

/* ---------------------------------------------------------------- policy -- */

// Policy is what people are told before they record.
type Policy struct {
	// Enabled: recordings are transcribed here.
	Enabled bool
	// Known is false when the service could not be asked, and nothing was
	// known from before.
	Known    bool
	Retained bool
	Notice   string
	// Tracks: the service takes a meeting as one track per person.
	Tracks bool
}

type policyCache struct {
	mu sync.Mutex
	// at is when last was read; tried is when the service was last asked,
	// so one that is down is not asked on every page view.
	at, tried time.Time
	last      *transcribe.Policy
}

const policyFresh = time.Minute

// Policy reads the service's policy, at most once a minute. When the service
// cannot be asked, the last answer stands; with none, the policy is unknown.
func (s *Service) Policy(ctx context.Context) Policy {
	if s.transcriber == nil {
		return Policy{Known: true}
	}
	p, _ := s.readPolicy(ctx, false)
	if p == nil {
		return Policy{Enabled: true}
	}
	return Policy{Enabled: true, Known: true, Retained: p.Retained, Notice: strings.TrimSpace(p.Notice), Tracks: p.Tracks}
}

// readPolicy is the service's policy as last read, asking again once it is a
// minute old. A service that is down is not asked on every page view; strict
// asks anyway and fails without a fresh answer, for the worker, which must
// know whether the service takes tracks before it sends a meeting.
func (s *Service) readPolicy(ctx context.Context, strict bool) (*transcribe.Policy, error) {
	c := &s.policy
	c.mu.Lock()
	defer c.mu.Unlock()
	fresh := c.last != nil && time.Since(c.at) <= policyFresh
	if !fresh && (strict || time.Since(c.tried) > 15*time.Second) {
		c.tried = time.Now()
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		p, err := s.transcriber.Policy(ctx)
		cancel()
		if err != nil {
			s.log.Warn("could not read the transcription policy", "error", err)
			if strict {
				return nil, err
			}
		} else {
			c.last, c.at = &p, time.Now()
		}
	}
	return c.last, nil
}
