// Package importer brings in what a company already has: an export of a
// Notion workspace, a Confluence space, an Obsidian vault or any folder of
// markdown, or files from Google Drive, uploaded as one zip.
//
// The pages land in raw, as evidence, in one folder per import, with the
// export's folders kept and the links between pages pointing at where those
// pages landed. The archive is kept as an ordinary ingestion. Reading it runs
// in the background, because a large export takes longer than a request
// should wait. See docs/ingestion.md#imports and docs/adr/0016.
package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Statuses an import moves through.
const (
	StatusQueued  = "queued"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
)

type Service struct {
	store  *store.Store
	ingest *ingest.Service
	// files are the rules a page's images follow; the import keeps them
	// through ingestion, with the page (docs/adr/0015).
	files  *attachment.Service
	limits Limits
	// tempDir is where archives are spooled while they are read.
	tempDir string
	log     *slog.Logger

	workerID    string
	lease       time.Duration
	renewEvery  time.Duration
	poll        time.Duration
	maxAttempts int32
	wake        chan struct{}
}

type Option func(*Service)

func WithLimits(l Limits) Option       { return func(s *Service) { s.limits = l } }
func WithTempDir(dir string) Option    { return func(s *Service) { s.tempDir = dir } }
func WithLogger(l *slog.Logger) Option { return func(s *Service) { s.log = l } }
func WithWorkerID(id string) Option    { return func(s *Service) { s.workerID = id } }
func WithPoll(d time.Duration) Option  { return func(s *Service) { s.poll = d } }

// WithLease sets how long a claim on an import lasts, and how often a worker
// renews it while it works.
func WithLease(lease, renewEvery time.Duration) Option {
	return func(s *Service) { s.lease, s.renewEvery = lease, renewEvery }
}

func New(st *store.Store, ing *ingest.Service, files *attachment.Service, opts ...Option) *Service {
	host, _ := os.Hostname()
	s := &Service{
		store: st, ingest: ing, files: files, limits: DefaultLimits,
		log: slog.Default(), workerID: fmt.Sprintf("%s-%d", host, time.Now().UnixNano()%1e6),
		// A page takes milliseconds; the lease only has to outlast the gap
		// between renewals, with room for a slow database.
		lease: 2 * time.Minute, renewEvery: 15 * time.Second,
		poll: 5 * time.Second, maxAttempts: 3,
		wake: make(chan struct{}, 1),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Import is one import, as the person who started it sees it.
type Import struct {
	ID       uuid.UUID
	Status   string
	Format   string
	Archive  string
	Folder   domain.Address
	Done     int
	Total    int
	Report   *Report
	Error    string
	Created  time.Time
	Started  *time.Time
	Finished *time.Time
}

// FolderAddress is the folder as an address string, "raw:imports/acme".
func (i Import) FolderAddress() string { return string(i.Folder.Space) + ":" + i.Folder.Path }

// StartInput is an uploaded archive and where its pages should go.
type StartInput struct {
	Filename string
	Archive  io.Reader
	// Folder is the folder in raw the pages go into. Empty names it after
	// the export, under imports/.
	Folder string
}

// Start keeps an uploaded archive and queues the import that reads it.
//
// The archive is checked here -- that it is a zip, within the limits, and
// what it is an export of -- so a wrong file is refused while its uploader is
// still looking. Reading its pages is left to the background.
func (s *Service) Start(ctx context.Context, actor domain.Actor, in StartInput) (Import, error) {
	if actor.ID == uuid.Nil || actor.IsManagement() {
		return Import{}, domain.Denied("import", domain.Decision{Reason: "only a person can import"})
	}
	filename := strings.TrimSpace(in.Filename)
	if filename == "" {
		filename = "export.zip"
	}

	tmp, size, err := s.spool(in.Archive)
	if err != nil {
		return Import{}, err
	}
	defer removeFile(tmp)

	// The original is kept before anything else is tried, as every upload is.
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return Import{}, err
	}
	ingestionID, err := s.ingest.Keep(ctx, actor, filename, "application/zip", size, tmp)
	if err != nil {
		return Import{}, err
	}

	a, err := OpenArchive(tmp.Name(), s.limits, s.tempDir)
	if err != nil {
		reason := archiveProblem(err)
		_ = s.ingest.Finish(ctx, ingestionID, reason)
		return Import{}, domain.Invalid("%s: %s", filename, reason)
	}
	defer a.Close()

	format := Detect(a)
	folder := domain.NormalizePath(in.Folder)
	if folder == "" {
		folder = domain.NormalizePath("imports/" + format.DefaultFolder(a))
	}
	if folder == "" || folder == "imports" {
		folder = "imports/" + format.Name()
	}

	active, err := s.store.ActiveImportsInFolder(ctx, sqlcgen.ActiveImportsInFolderParams{
		UserID: actor.ID, Space: sqlcgen.SpaceRaw, Path: folder,
	})
	if err != nil {
		return Import{}, err
	}
	if active > 0 {
		_ = s.ingest.Finish(ctx, ingestionID, "an import into raw:"+folder+" was still running")
		return Import{}, domain.Conflict("an import into raw:%s is still running; wait for it to finish", folder)
	}

	estimate := 0
	for _, e := range a.Entries {
		if kindOf(e) == kindReadable {
			estimate++
		}
	}
	row, err := s.store.CreateImport(ctx, sqlcgen.CreateImportParams{
		ID: domain.NewID(), UserID: actor.ID, IngestionID: ingestionID,
		Format: format.Name(), Space: sqlcgen.SpaceRaw, Path: folder, Total: int32(estimate),
	})
	if err != nil {
		return Import{}, fmt.Errorf("record import: %w", err)
	}
	s.poke()
	return s.view(ctx, row)
}

// spool copies the upload to a temporary file, within the size limit: a zip
// is read from its end, so it has to be somewhere it can seek.
func (s *Service) spool(r io.Reader) (*os.File, int64, error) {
	tmp, err := os.CreateTemp(s.tempDir, "codna-import-*.zip")
	if err != nil {
		return nil, 0, fmt.Errorf("spool archive: %w", err)
	}
	n, err := io.Copy(tmp, io.LimitReader(r, s.limits.MaxArchiveBytes+1))
	if err != nil {
		removeFile(tmp)
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, 0, domain.Invalid("the archive is larger than %s", megabytes(s.limits.MaxArchiveBytes))
		}
		return nil, 0, domain.Invalid("the upload did not arrive whole: %v", err)
	}
	if n > s.limits.MaxArchiveBytes {
		removeFile(tmp)
		return nil, 0, domain.Invalid("the archive is larger than %s", megabytes(s.limits.MaxArchiveBytes))
	}
	if n == 0 {
		removeFile(tmp)
		return nil, 0, domain.Invalid("the file is empty")
	}
	return tmp, n, nil
}

// Get is one of the caller's imports. Someone else's is not found.
func (s *Service) Get(ctx context.Context, actor domain.Actor, id uuid.UUID) (Import, error) {
	row, err := s.store.GetImport(ctx, id)
	if err != nil || row.UserID != actor.ID {
		return Import{}, domain.DeniedRead("import")
	}
	return s.view(ctx, row)
}

// List is the caller's imports, newest first.
func (s *Service) List(ctx context.Context, actor domain.Actor, limit int) ([]Import, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.store.ListImports(ctx, sqlcgen.ListImportsParams{UserID: actor.ID, RowLimit: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("list imports: %w", err)
	}
	out := make([]Import, 0, len(rows))
	for _, r := range rows {
		v, err := s.view(ctx, r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Service) view(ctx context.Context, row sqlcgen.Import) (Import, error) {
	v := Import{
		ID: row.ID, Status: row.Status, Format: row.Format,
		Folder: domain.Address{Space: domain.Space(row.Space), Path: row.Path},
		Done:   int(row.Done), Total: int(row.Total),
		Created: row.CreatedAt, Started: row.StartedAt, Finished: row.FinishedAt,
	}
	if row.Error != nil {
		v.Error = *row.Error
	}
	if ing, err := s.store.GetIngestion(ctx, row.IngestionID); err == nil {
		v.Archive = ing.Filename
	}
	if len(row.Report) > 2 {
		var r Report
		if err := json.Unmarshal(row.Report, &r); err == nil {
			r.normalize()
			v.Report = &r
		}
	}
	return v, nil
}

/* ---------------------------------------------------------------- worker -- */

// Run reads queued imports until the context ends, one at a time: an import
// is heavy on the database, and a second one waiting is better than both
// going at half speed while the instance's searches slow down too.
//
// Safe on every replica: an import is claimed under a row lock and held by a
// lease, and an import whose worker died is picked up again once its lease
// runs out. Picking it up again redoes nothing: each page is recorded as it
// is written, and the second run finds it there.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.poll)
	defer ticker.Stop()
	s.log.Info("import worker started", "worker_id", s.workerID)
	for {
		for {
			worked, err := s.RunOnce(ctx)
			if err != nil && ctx.Err() == nil {
				s.log.Error("import worker", "error", err)
			}
			if !worked || err != nil || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			s.log.Info("import worker stopped")
			return nil
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

// RunOnce claims one import and reads it, reporting whether there was one.
// Exported so tests can drive the worker without waiting on timers.
func (s *Service) RunOnce(ctx context.Context) (bool, error) {
	abandoned, err := s.store.FailAbandonedImports(ctx, s.maxAttempts)
	if err != nil {
		return false, fmt.Errorf("fail abandoned imports: %w", err)
	}
	for _, a := range abandoned {
		_ = s.ingest.Finish(ctx, a.IngestionID, "the import stopped part-way too many times")
	}

	row, err := s.store.ClaimImport(ctx, sqlcgen.ClaimImportParams{
		WorkerID: &s.workerID, LeaseSeconds: int32(s.lease / time.Second), MaxAttempts: s.maxAttempts,
	})
	if store.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim import: %w", err)
	}
	s.process(ctx, row)
	return true, nil
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// guarded runs one import, turning a panic into its failure: an archive
// made to trip a parser fails its import, where it would otherwise stop the
// server, and be taken up again when it came back.
func guarded(log *slog.Logger, id uuid.UUID, run func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Error("import stopped on a panic", "import_id", id, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			err = fmt.Errorf("import %s: panic: %v", id, p)
		}
	}()
	return run()
}

// errLeaseLost means another worker holds the import now.
var errLeaseLost = errors.New("lease lost")

func (s *Service) process(ctx context.Context, row sqlcgen.Import) {
	j := &job{s: s, row: row, report: &Report{}, lastRenew: time.Now()}
	// Its versions say they were imported (docs/adr/0033).
	err := guarded(s.log, row.ID, func() error { return j.run(domain.WithVia(ctx, domain.ViaImport)) })
	switch {
	case ctx.Err() != nil:
		// Shutting down. The lease runs out and the import resumes.
		s.log.Info("import paused", "import_id", row.ID, "done", j.done)
		return
	case errors.Is(err, errLeaseLost):
		s.log.Warn("import taken over by another worker", "import_id", row.ID)
		return
	}

	status, failure := StatusDone, ""
	if err != nil {
		status, failure = StatusFailed, problem(err)
		s.log.Error("import failed", "import_id", row.ID, "error", err)
	}
	j.report.normalize()
	encoded, encErr := json.Marshal(j.report)
	if encErr != nil {
		encoded = []byte(`{}`)
	}
	var errText *string
	if failure != "" {
		errText = &failure
	}
	if _, err := s.store.FinishImport(ctx, sqlcgen.FinishImportParams{
		ID: row.ID, WorkerID: &s.workerID, Status: status, Report: encoded, Error: errText,
		Done: int32(j.done), Total: int32(j.total),
	}); err != nil {
		s.log.Error("could not record import result", "import_id", row.ID, "error", err)
	}
	if err := s.ingest.Finish(ctx, row.IngestionID, failure); err != nil {
		s.log.Error("could not finish archive ingestion", "import_id", row.ID, "error", err)
	}
	s.log.Info("import finished", "import_id", row.ID, "status", status,
		"created", j.report.Created, "updated", j.report.Updated, "unchanged", j.report.Unchanged,
		"failed", len(j.report.Failed))
}

// job is one run of one import.
type job struct {
	s         *Service
	row       sqlcgen.Import
	actor     domain.Actor
	archive   string
	report    *Report
	done      int
	total     int
	lastRenew time.Time
}

func (j *job) run(ctx context.Context) error {
	s, row := j.s, j.row
	user, err := s.store.GetUser(ctx, row.UserID)
	if err != nil {
		return fmt.Errorf("load importer: %w", err)
	}
	if !user.IsActive {
		return domain.Invalid("the person who started this import can no longer sign in")
	}
	j.actor = domain.Actor{ID: user.ID, Email: user.Email, Name: user.Name}

	ing, err := s.store.GetIngestion(ctx, row.IngestionID)
	if err != nil {
		return fmt.Errorf("load archive record: %w", err)
	}
	j.archive = ing.Filename

	file, err := j.fetch(ctx)
	if err != nil {
		return err
	}
	defer os.Remove(file)

	a, err := OpenArchive(file, s.limits, s.tempDir)
	if err != nil {
		return domain.Invalid("%s", archiveProblem(err))
	}
	defer a.Close()

	space := domain.Space(row.Space)
	format := Detect(a)
	r := j.report
	r.Format, r.Archive = format.Name(), j.archive
	r.Folder = string(space) + ":" + row.Path
	for _, i := range a.Ignored {
		r.add(&r.Ignored, "ignored", i)
	}

	root, err := format.Build(a, r)
	if err != nil {
		return err
	}

	existing, err := j.earlier(ctx, space)
	if err != nil {
		return err
	}
	taken, err := j.taken(ctx, space)
	if err != nil {
		return err
	}
	all := plan(root, space, row.Path, existing, taken)
	j.total = len(all)
	if err := j.renew(ctx, true); err != nil {
		return err
	}

	l := newLinker(format, a, all, existing)
	present := map[string]bool{}
	for _, p := range all {
		present[p.Key] = true
		if err := j.page(ctx, a, format, l, p); err != nil {
			return err
		}
		j.done++
		if err := j.renew(ctx, false); err != nil {
			return err
		}
	}

	l.reportUnkept(r)
	for key, ex := range existing {
		if !present[key] && !ex.deleted {
			r.add(&r.Missing, "missing", Issue{Path: key, Page: ex.addr.String(),
				Reason: "imported before, and not in this export; left as it is"})
		}
	}
	return nil
}

// fetch copies the kept archive somewhere it can be read from, since the
// store it is kept in need not be a disk.
func (j *job) fetch(ctx context.Context) (string, error) {
	rc, err := j.s.ingest.Original(ctx, j.row.IngestionID)
	if err != nil {
		return "", fmt.Errorf("open kept archive: %w", err)
	}
	defer rc.Close()
	tmp, err := os.CreateTemp(j.s.tempDir, "codna-import-*.zip")
	if err != nil {
		return "", fmt.Errorf("spool archive: %w", err)
	}
	if _, err := io.Copy(tmp, rc); err != nil {
		removeFile(tmp)
		return "", fmt.Errorf("spool archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// earlier is what this person's earlier imports into the same folder made of
// each page.
func (j *job) earlier(ctx context.Context, space domain.Space) (map[string]existingDoc, error) {
	rows, err := j.s.store.ImportedPages(ctx, sqlcgen.ImportedPagesParams{
		UserID: j.row.UserID, Space: sqlcgen.Space(space), Path: j.row.Path,
	})
	if err != nil {
		return nil, fmt.Errorf("find earlier imports: %w", err)
	}
	out := make(map[string]existingDoc, len(rows))
	for _, r := range rows {
		out[r.SourceKey] = existingDoc{
			id:      r.ID,
			addr:    domain.Address{Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug},
			deleted: r.DeletedAt != nil,
		}
	}
	return out, nil
}

func (j *job) taken(ctx context.Context, space domain.Space) (map[string]uuid.UUID, error) {
	rows, err := j.s.store.AddressesInFolder(ctx, sqlcgen.AddressesInFolderParams{
		Space: sqlcgen.Space(space), Path: j.row.Path,
	})
	if err != nil {
		return nil, fmt.Errorf("list addresses: %w", err)
	}
	out := make(map[string]uuid.UUID, len(rows))
	for _, r := range rows {
		out[domain.Address{Space: space, Path: r.Path, Slug: r.Slug}.String()] = r.ID
	}
	return out, nil
}

// renew holds on to the import and records how far it has got, every so
// often rather than after every page.
func (j *job) renew(ctx context.Context, now bool) error {
	if !now && time.Since(j.lastRenew) < j.s.renewEvery {
		return nil
	}
	n, err := j.s.store.RenewImport(ctx, sqlcgen.RenewImportParams{
		ID: j.row.ID, WorkerID: &j.s.workerID, LeaseSeconds: int32(j.s.lease / time.Second),
		Done: int32(j.done), Total: int32(j.total),
	})
	if err != nil {
		return fmt.Errorf("renew import: %w", err)
	}
	if n == 0 {
		return errLeaseLost
	}
	j.lastRenew = time.Now()
	return nil
}

// page files one page. A page that cannot be read is reported and the import
// goes on; only the database failing stops it.
func (j *job) page(ctx context.Context, a *Archive, format Format, l *linker, p *Page) error {
	r := j.report
	if p.existing != nil && p.existing.deleted {
		r.add(&r.Kept, "kept", Issue{Path: p.Entry.Path, Page: p.Address.String(),
			Reason: "deleted here since an earlier import; left deleted"})
		return j.record(ctx, p, p.existing.id)
	}

	files := j.filesFor(a, p)
	title, body, meta, err := readPage(ctx, a, format, l, p, r, files)
	if errors.Is(err, errUnreadable) {
		return nil // reported; the import goes on without it
	}
	if err != nil {
		return err
	}
	// Provenance, in the page itself, so an export carries it.
	meta["imported_from"] = format.Name()
	meta["source_id"] = p.Key
	meta["original_filename"] = p.Entry.Path
	meta["archive"] = j.archive
	meta["import_id"] = j.row.ID.String()
	page := ingest.Page{
		IngestionID: j.row.IngestionID, Path: p.Address.Path, Slug: p.Address.Slug,
		Title: title, Content: body, Meta: meta, Files: files.added,
	}

	if p.existing != nil {
		doc, err := j.s.store.GetDocument(ctx, p.existing.id)
		if err != nil {
			return fmt.Errorf("load imported page: %w", err)
		}
		if doc.Title == title && doc.Content == body {
			r.Unchanged++
			files.written(r)
			return j.record(ctx, p, doc.ID)
		}
		if _, err := j.s.ingest.RevisePage(ctx, j.actor, doc.ID, doc.Version, page,
			"Imported again from "+j.archive); err != nil {
			if store.IsNotFound(err) {
				r.add(&r.Failed, "failed", Issue{Path: p.Entry.Path, Page: p.Address.String(),
					Reason: "changed while it was being imported; import again to bring it up to date"})
				return nil
			}
			return err
		}
		r.Updated++
		files.written(r)
		return j.record(ctx, p, doc.ID)
	}

	// The address was free when the import was planned. Should a document
	// have taken it since, this page goes beside it: links to it from pages
	// written after it name where it went, and those from pages already
	// written name the address it lost.
	planned := p.Address.Slug
	for attempt := 2; ; attempt++ {
		doc, err := j.s.ingest.CreatePage(ctx, j.actor, page)
		if err == nil {
			r.Created++
			files.written(r)
			return j.record(ctx, p, doc.ID)
		}
		if !errors.Is(err, ingest.ErrAddressTaken) || attempt > 20 {
			return err
		}
		p.Address.Slug = fmt.Sprintf("%s-%d", planned, attempt)
		page.Slug = p.Address.Slug
		if len(files.used) > 0 {
			// The page's links to its own files name its slug, so they are
			// written again for the one it takes. What the report says of
			// the page was said the first time.
			files = j.filesFor(a, p)
			_, page.Content, _, err = readPage(ctx, a, format, l, p, &Report{}, files)
			if err != nil {
				return err
			}
			page.Files = files.added
		}
	}
}

// errUnreadable is a page that could not be read, already in the report.
var errUnreadable = errors.New("page unreadable")

// readPage reads one page out of the archive as markdown with its links
// pointed at where their targets landed, and the files it keeps in files:
// everything about a page but filing it. What it could not bring over goes
// in the report.
func readPage(ctx context.Context, a *Archive, format Format, l *linker, p *Page, r *Report, files *pageFiles) (title, body string, meta map[string]any, err error) {
	fail := func(reason string) error {
		r.add(&r.Failed, "failed", Issue{Path: p.Entry.Path, Page: p.Address.String(), Reason: reason})
		return errUnreadable
	}
	data, err := a.Read(p.Entry)
	if err != nil {
		return "", "", nil, fail(err.Error())
	}
	converted, err := format.Convert(a, p, data)
	if err != nil {
		return "", "", nil, fail("could not be read: " + err.Error())
	}
	rw, err := l.rewrite(ctx, p, converted.Markdown, files)
	if err != nil {
		return "", "", nil, err
	}
	r.LinksRewritten += rw.links
	for _, u := range rw.unresolved {
		r.addLink(u)
	}
	for _, m := range rw.missing {
		r.add(&r.Skipped, "skipped", Issue{Path: m, Page: p.Address.String(),
			Reason: "an image the export does not include"})
	}
	for _, w := range rw.web {
		r.add(&r.Skipped, "skipped", Issue{Path: w, Page: p.Address.String(),
			Reason: "an image on the web, still shown from there; only images in the export are kept with the page"})
	}
	if converted.Warning != "" {
		r.add(&r.Warnings, "warnings", Issue{Path: p.Entry.Path, Page: p.Address.String(),
			Reason: converted.Warning})
	}

	title = strings.TrimSpace(converted.Title)
	if title == "" {
		title = p.Title
	}
	meta = map[string]any{}
	for k, v := range converted.Meta {
		meta[k] = v
	}
	// Links in the frontmatter are the page's too (adr/0049), so they are
	// rewritten as the body's are: an Obsidian note's company: "[[Evex]]"
	// becomes a link to Evex's page.
	meta, _, err = markdown.MapFrontmatterStrings(meta, func(s string) (string, error) {
		if !strings.Contains(s, "](") && !strings.Contains(s, "[[") {
			return s, nil
		}
		fr, err := l.rewrite(ctx, p, s, files)
		if err != nil {
			return "", err
		}
		r.LinksRewritten += fr.links
		for _, u := range fr.unresolved {
			r.addLink(u)
		}
		return fr.body, nil
	})
	if err != nil {
		return "", "", nil, err
	}
	return title, rw.body, meta, nil
}

func (j *job) record(ctx context.Context, p *Page, docID uuid.UUID) error {
	return j.s.store.RecordImportPage(ctx, sqlcgen.RecordImportPageParams{
		ImportID: j.row.ID, SourceKey: p.Key, DocumentID: docID,
	})
}

// archiveProblem says what is wrong with an archive in words for its
// uploader.
func archiveProblem(err error) string {
	switch {
	case errors.Is(err, ErrNotZip):
		return "this is not a zip archive. Export as a .zip, or zip the folder, and upload that"
	case errors.Is(err, domain.ErrInvalid):
		return domain.Message(err)
	}
	return err.Error()
}

// problem is what a failed import says about why. Only an ErrInvalid carries
// words meant for a person; anything else is an internal fault, logged with
// its detail.
func problem(err error) string {
	if errors.Is(err, domain.ErrInvalid) {
		return domain.Message(err)
	}
	return "The import stopped on an internal error. The pages it wrote are kept; importing the same archive into the same folder again picks up where it left off."
}

func removeFile(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}

// MaxArchiveBytes is the largest archive Start accepts.
func (s *Service) MaxArchiveBytes() int64 { return s.limits.MaxArchiveBytes }
