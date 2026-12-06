package connection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"runtime/debug"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/version"
)

// Imports (docs/adr/0055): a script's request to fetch a file from an http
// connection its owner may use, after the run, and keep it as a recording. A
// GET beneath the connection's address, with its headers and credential,
// whose answer must be audio or video, streamed straight to storage. A worker
// takes one at a time, and tries again what did not arrive: a GET applies
// nothing.

// EventImport tells the worker an import is waiting. The import is its own
// record; the event only wakes the worker sooner.
const EventImport = "automation.import"

const (
	// MaxImportsPerRun is how many files one run may import.
	MaxImportsPerRun = 5
	// importTries is how often an import that did not arrive is tried.
	importTries = 5
	// importTime is how long a file has to arrive, once it has begun; it has
	// ReadTimeout to begin.
	importTime = time.Hour
	// importLease is how long a worker holds an import it is making before
	// another may take it; it is renewed while the file streams in.
	importLease = 2 * time.Minute
	// maxImportTags is how many tags an import's page may be given.
	maxImportTags = 20
	// MaxImportsPerDay is how many files one automation may import in a
	// day, so a frequent schedule cannot fill the instance's disk.
	MaxImportsPerDay = 50
	// importIdle is how long a file may go without a byte arriving before
	// its import is given up, to be tried again.
	importIdle = 2 * time.Minute
	// importWorkers is how many imports are made at once, so one slow
	// service does not hold up the rest.
	importWorkers = 3
)

// ImportRequest is what a script asks actions.import for.
type ImportRequest struct {
	Path  string         `json:"path"`
	Query map[string]any `json:"query"`
	Into  string         `json:"into"`
	Title string         `json:"title"`
	Tags  []string       `json:"tags"`
}

// Import is an import as it will be made, as a dry run shows it and its record
// keeps it: never the connection's address or secret.
type Import struct {
	// Path is beneath the connection's address, with its query.
	Path string `json:"path"`
	// Into is the raw folder its page goes in; empty is the month's.
	Into  string   `json:"into,omitempty"`
	Title string   `json:"title,omitempty"`
	Tags  []string `json:"tags,omitempty"`
	// Then is what its next step is handed back (docs/adr/0030).
	Then json.RawMessage `json:"then,omitempty"`
}

// importKept is what an import's record keeps of where its page goes, the
// depth of the run that asked for it, at which its next step runs, and where
// the run's own data came from, with which its page is marked
// (docs/adr/0038): a title or tags may hold it.
type importKept struct {
	Into  string   `json:"into,omitempty"`
	Title string   `json:"title,omitempty"`
	Tags  []string `json:"tags,omitempty"`
	Depth int      `json:"depth,omitempty"`

	Automation  *uuid.UUID  `json:"automation,omitempty"`
	Connections []uuid.UUID `json:"connections,omitempty"`
	Pages       []uuid.UUID `json:"pages,omitempty"`
}

// Importable answers the connection a script's import names, looked up as the
// automation's owner, and the import as it will be made, or why it may not
// be: no such connection, not an http one, a path that leaves its address, a
// folder not in raw, or a title or tags that will not do.
func (s *Service) Importable(ctx context.Context, owner domain.Actor, name string, request json.RawMessage) (Connection, Import, string) {
	c, reason := s.lookup(ctx, owner, name)
	if reason != "" {
		return c, Import{}, reason
	}
	if c.Kind != KindHTTP {
		return c, Import{}, fmt.Sprintf("%s is a %s connection: a file is imported from an http connection", c.Ref, c.Kind)
	}
	var req ImportRequest
	request = bytes.TrimSpace(request)
	if len(request) == 0 || request[0] != '{' || json.Unmarshal(request, &req) != nil {
		return c, Import{}, "an import is { path, query, into, title, tags }"
	}
	t, _, err := s.open(ctx, c.ID)
	if err != nil {
		return c, Import{}, openFailed(err)
	}
	if _, err := under(t.url, req.Path, req.Query); err != nil {
		return c, Import{}, err.Error()
	}
	imp := Import{Path: shownPath(req.Path, req.Query), Title: strings.Join(strings.Fields(req.Title), " ")}
	into := strings.TrimSpace(req.Into)
	if space, folder, ok := strings.Cut(into, ":"); ok {
		if space != string(domain.SpaceRaw) {
			return c, Import{}, fmt.Sprintf("a file is imported into raw, as a recording: give a raw folder such as raw:lessons, not %q", into)
		}
		into = folder
	}
	imp.Into = domain.NormalizePath(into)
	if into != "" && imp.Into == "" {
		return c, Import{}, fmt.Sprintf("%q is not a folder", req.Into)
	}
	if utf8.RuneCountInString(imp.Title) > 200 {
		return c, Import{}, "its title is at most 200 characters"
	}
	seen := map[string]bool{}
	for _, tag := range req.Tags {
		tag = domain.Slugify(tag)
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		imp.Tags = append(imp.Tags, tag)
	}
	if len(imp.Tags) > maxImportTags {
		return c, Import{}, fmt.Sprintf("its page takes at most %d tags", maxImportTags)
	}
	return c, imp, ""
}

// QueueImport records an import a run made, in the run's transaction (q), and
// wakes the worker. step is the step its next step will be, and depth the
// run's cascade depth.
func QueueImport(ctx context.Context, q *sqlcgen.Queries, automationID, runID uuid.UUID, index int, conn Connection, imp Import, step, depth int) error {
	id := domain.NewID()
	connID := conn.ID
	k := importKept{Into: imp.Into, Title: imp.Title, Tags: imp.Tags, Depth: depth}
	if m, ok := domain.MarksFrom(ctx); ok {
		k.Automation, k.Connections, k.Pages = m.Automation, m.Connections, m.Pages
	}
	kept, err := json.Marshal(k)
	if err != nil {
		return err
	}
	params := sqlcgen.CreateMediaImportParams{
		ID: id, AutomationID: automationID, RunID: runID, ActionIndex: int32(index),
		ConnectionID: &connID, Connection: conn.Label(), Path: &imp.Path, Import: kept,
	}
	if len(imp.Then) > 0 {
		next := int32(step)
		params.ThenValue, params.ThenStep = imp.Then, &next
	}
	if err := q.CreateMediaImport(ctx, params); err != nil {
		return fmt.Errorf("queue the import: %w", err)
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventImport, SubjectType: "delivery", SubjectID: &id, Payload: json.RawMessage(`{}`),
	})
	return err
}

/* -------------------------------------------------------- the worker -- */

// Filing is what an import brought, to be kept as a recording: its file's
// name, where its page goes, and the connection it came from.
type Filing struct {
	Filename   string
	Title      string
	Into       string
	Tags       []string
	Connection string
}

// Filed is the recording page an import made.
type Filed struct {
	Document uuid.UUID
	Address  string
	Bytes    int64
}

// Filer keeps what an import brought as a recording, as the automation's
// owner (the recording service, in serve). A domain.ErrInvalid is final: not
// audio or video, too large, empty. Anything else may be tried again.
type Filer func(ctx context.Context, owner uuid.UUID, in Filing, body io.Reader) (Filed, error)

// Importer makes the imports runs asked for, one at a time, beside the outbox.
type Importer struct {
	store *store.Store
	svc   *Service
	file  Filer
	log   *slog.Logger
	poke  chan struct{}
	every time.Duration
	lease time.Duration
	// wait is how long an import that did not arrive waits before it is
	// tried again, after its nth try.
	wait func(n int32) time.Duration
}

// ImporterOption configures an Importer.
type ImporterOption func(*Importer)

func ImporterLogger(l *slog.Logger) ImporterOption { return func(i *Importer) { i.log = l } }

// ImporterWait is for tests: no wait before an import is tried again.
func ImporterWait(f func(n int32) time.Duration) ImporterOption {
	return func(i *Importer) { i.wait = f }
}

func NewImporter(st *store.Store, svc *Service, file Filer, opts ...ImporterOption) *Importer {
	i := &Importer{
		store: st, svc: svc, file: file, log: slog.Default(), poke: make(chan struct{}, 1),
		every: 30 * time.Second, lease: importLease,
		wait: func(n int32) time.Duration {
			return min(time.Duration(30<<(2*max(n-1, 0)))*time.Second, time.Hour)
		},
	}
	for _, o := range opts {
		o(i)
	}
	return i
}

// The outbox wakes the worker when an import is queued: Name, Handles and
// Handle make it a consumer that does only that.
func (i *Importer) Name() string                  { return "imports" }
func (i *Importer) Handles(eventType string) bool { return eventType == EventImport }
func (i *Importer) Handle(context.Context, outbox.Event) error {
	select {
	case i.poke <- struct{}{}:
	default:
	}
	return nil
}

// Run makes imports until ctx ends: whenever one is queued, and every half
// minute for those waiting to be tried again or left by a worker that died,
// a few at once.
func (i *Importer) Run(ctx context.Context) error {
	wake := make(chan struct{}, importWorkers)
	done := make(chan struct{})
	for range importWorkers {
		go func() {
			defer func() { done <- struct{}{} }()
			for {
				if _, err := i.RunOnce(ctx); err != nil && ctx.Err() == nil {
					i.log.Error("imports", "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-wake:
				}
			}
		}()
	}
	ticker := time.NewTicker(i.every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			for range importWorkers {
				<-done
			}
			return nil
		case <-ticker.C:
		case <-i.poke:
		}
		for range importWorkers {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}
}

// RunOnce makes every import whose time has come, and answers how many.
func (i *Importer) RunOnce(ctx context.Context) (int, error) {
	n := 0
	for ctx.Err() == nil {
		row, err := i.store.ClaimMediaImport(ctx, durationInterval(i.lease))
		if errors.Is(err, pgx.ErrNoRows) {
			return n, nil
		}
		if err != nil {
			return n, fmt.Errorf("take an import: %w", err)
		}
		n++
		if err := i.guarded(ctx, row, i.make); err != nil {
			i.log.Error("import not recorded", "import", row.ID, "error", err)
		}
	}
	return n, nil
}

// guarded makes one import with make, and records one that panicked as
// failed: a file made to trip CoDNA fails its import, where it would
// otherwise stop the server, and be taken up again when it came back.
func (i *Importer) guarded(ctx context.Context, row sqlcgen.AutomationDelivery, make func(context.Context, sqlcgen.AutomationDelivery) error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			i.log.Error("import stopped on a panic", "import", row.ID, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			reason := "not made: it stopped on something CoDNA could not read"
			err = i.store.FinishMediaImport(ctx, sqlcgen.FinishMediaImportParams{ID: row.ID, Status: StatusFailed, LastError: &reason})
		}
	}()
	return make(ctx, row)
}

// make makes one import, and records how it went: the page it made, or why
// none, now or after its last try. One that asked for its answer runs its
// next step either way.
func (i *Importer) make(ctx context.Context, row sqlcgen.AutomationDelivery) error {
	var kept importKept
	_ = json.Unmarshal(row.Import, &kept)
	answer := Answered{Method: http.MethodGet, Path: deref(row.Path), Connection: row.Connection, Call: row.ID, Run: row.RunID}
	finish := func(params sqlcgen.FinishMediaImportParams) error {
		params.ID = row.ID
		return i.store.Tx(ctx, func(q *sqlcgen.Queries) error {
			if err := q.FinishMediaImport(ctx, params); err != nil {
				return err
			}
			if len(row.ThenValue) == 0 {
				return nil
			}
			if params.AnswerStatus != nil {
				answer.Status = int(*params.AnswerStatus)
			}
			if params.LastError != nil {
				answer.Error = *params.LastError
			}
			return appendAnswered(ctx, q, row, answer, kept.Depth)
		})
	}
	fail := func(reason string, status *int32) error {
		i.log.Warn("automation import failed", "import", row.ID, "connection", row.Connection, "reason", reason)
		return finish(sqlcgen.FinishMediaImportParams{Status: StatusFailed, LastError: &reason, AnswerStatus: status})
	}
	later := func(reason string, status *int32) error {
		if row.Attempts >= importTries {
			return fail(fmt.Sprintf("%s; tried %d times", reason, row.Attempts), status)
		}
		// By the database's clock, which the claim reads it by.
		return i.store.MediaImportLater(ctx, sqlcgen.MediaImportLaterParams{
			ID: row.ID, Wait: durationInterval(i.wait(row.Attempts)), LastError: &reason, AnswerStatus: status,
		})
	}

	if row.DocumentID != nil {
		// Made already, by a try whose finish did not land: finish it.
		answer.Document = row.DocumentID
		if row.ByteSize != nil {
			answer.Bytes = *row.ByteSize
		}
		if doc, err := i.store.GetDocument(ctx, *row.DocumentID); err == nil {
			answer.Address = domain.Address{Space: domain.Space(doc.Space), Path: doc.Path, Slug: doc.Slug}.String()
		}
		return finish(sqlcgen.FinishMediaImportParams{
			Status: StatusDelivered, AnswerStatus: row.AnswerStatus, DocumentID: row.DocumentID, ByteSize: row.ByteSize,
		})
	}
	caps, err := i.svc.Capabilities(ctx)
	if err != nil {
		return err
	}
	if !caps.Connections {
		return fail("not made: connections were switched off before it was", nil)
	}
	if row.ConnectionID == nil {
		return fail("not made: its connection was removed before it was", nil)
	}
	t, conn, err := i.svc.open(ctx, *row.ConnectionID)
	switch {
	case store.IsNotFound(err):
		return fail("not made: its connection was removed before it was", nil)
	case err != nil:
		return fail("not made: "+openFailed(err), nil)
	case !conn.Enabled:
		return fail("not made: its connection was switched off before it was", nil)
	}
	auto, err := i.store.GetAutomation(ctx, row.AutomationID)
	if err != nil {
		return fail("not made: its automation is gone", nil)
	}
	why, err := i.svc.stillUsable(ctx, row.AutomationID, *row.ConnectionID)
	if err != nil {
		return err
	}
	if why != "" {
		return fail("not made: "+why, nil)
	}
	where, err := joinCall(t.url, deref(row.Path))
	if err != nil {
		return fail(err.Error(), nil)
	}

	// Held while it streams in, so no other worker takes it.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(i.lease / 3)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				_ = i.store.RenewMediaImport(ctx, sqlcgen.RenewMediaImportParams{ID: row.ID, Lease: durationInterval(i.lease)})
			}
		}
	}()

	fetchCtx, cancel := context.WithTimeout(ctx, importTime)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, where, nil)
	if err != nil {
		return fail("its address is not one CoDNA can read", nil)
	}
	req.Header.Set("Accept", "audio/*, video/*, application/octet-stream")
	req.Header.Set("User-Agent", "CoDNA/"+version.Version)
	for name, value := range t.plain {
		req.Header.Set(name, value)
	}
	if t.headerName != "" {
		req.Header.Set(t.headerName, t.headerValue)
	}
	started := time.Now()
	client := *i.svc.reader // its transport and its checks; no limit on the whole
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		return later(describe(err, req.URL.Hostname()).reason, nil)
	}
	defer resp.Body.Close()
	code := int32(resp.StatusCode)
	switch c := resp.StatusCode; {
	case c >= 200 && c < 300:
	case c >= 300 && c < 400:
		return fail(fmt.Sprintf("it answered %d, a redirect, and CoDNA follows none", c), &code)
	case c == http.StatusRequestTimeout || c == http.StatusTooEarly || c == http.StatusTooManyRequests || c >= 500:
		return later(fmt.Sprintf("it answered %d", c), &code)
	default:
		head, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fail(fmt.Sprintf("it refused: %d%s", c, said(head)), &code)
	}
	if declared := declaredType(resp.Header.Get("Content-Type")); declared != "" {
		return fail(fmt.Sprintf("it answered %s, which is not audio or video", declared), &code)
	}

	// The page holds the connection's data, and whatever the run had
	// (docs/adr/0038): marked as it is made, in its own transaction.
	marks := domain.Marks{Automation: kept.Automation, Pages: kept.Pages,
		Connections: append(append([]uuid.UUID{}, kept.Connections...), *row.ConnectionID)}
	body := &idleReader{r: resp.Body, idle: importIdle, stop: cancel}
	body.arm()
	defer body.disarm()
	filed, err := i.file(domain.WithMarks(fetchCtx, marks), auto.OwnerID, Filing{
		Filename: answeredName(resp, req.URL), Title: kept.Title, Into: kept.Into, Tags: kept.Tags, Connection: row.Connection,
	}, body)
	took := int32(time.Since(started).Milliseconds())
	switch {
	case err != nil && body.broke():
		// What looks like a short or empty file is one that stopped coming.
		return later("it broke off before it all arrived", &code)
	case errors.Is(err, domain.ErrInvalid):
		return fail(domain.Message(err), &code)
	case errors.Is(err, domain.ErrForbidden) || errors.Is(err, domain.ErrNotFound):
		return fail("not made: its automation's owner has left", &code)
	case err != nil:
		return later("it broke off before it all arrived", &code)
	}
	// Kept at once, so a try taken again after this makes no second page.
	if err := i.store.MediaImportFiled(ctx, sqlcgen.MediaImportFiledParams{
		ID: row.ID, DocumentID: &filed.Document, ByteSize: &filed.Bytes,
	}); err != nil {
		return fmt.Errorf("record the page made: %w", err)
	}
	answer.Address, answer.Document, answer.Bytes = filed.Address, &filed.Document, filed.Bytes
	return finish(sqlcgen.FinishMediaImportParams{
		Status: StatusDelivered, AnswerStatus: &code, TookMs: &took, DocumentID: &filed.Document, ByteSize: &filed.Bytes,
	})
}

// idleReader reads a file as it arrives, and gives up (stop) when no byte
// has come for idle. It says whether the stream broke, rather than ended.
type idleReader struct {
	r     io.Reader
	idle  time.Duration
	stop  func()
	timer *time.Timer
	err   error
}

func (b *idleReader) arm()    { b.timer = time.AfterFunc(b.idle, b.stop) }
func (b *idleReader) disarm() { b.timer.Stop() }

func (b *idleReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if n > 0 {
		b.timer.Reset(b.idle)
	}
	if err != nil && !errors.Is(err, io.EOF) && b.err == nil {
		b.err = err
	}
	return n, err
}

func (b *idleReader) broke() bool { return b.err != nil }

// declaredType is the type an answer declares when it is one an import
// refuses: neither audio nor video, nor bytes of no stated kind, which the
// recording's own sniffing then decides. "" when it may be kept.
func declaredType(contentType string) string {
	if strings.TrimSpace(contentType) == "" {
		return ""
	}
	t, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return contentType
	}
	switch {
	case strings.HasPrefix(t, "audio/"), strings.HasPrefix(t, "video/"),
		t == "application/octet-stream", t == "binary/octet-stream":
		return ""
	}
	return t
}

// answeredName is the file's name: what the answer says, else the path's last
// part, else "import".
func answeredName(resp *http.Response, u *url.URL) string {
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		return params["filename"]
	}
	if base := path.Base(u.Path); base != "" && base != "/" && base != "." {
		return base
	}
	return "import"
}

// durationInterval is a duration as Postgres reads an interval.
func durationInterval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}
