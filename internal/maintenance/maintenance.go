// Package maintenance runs the retention jobs: the ones that reclaim what
// the system promised to eventually let go of.
//
// Three things are time-bounded and nothing else is. Processed outbox events
// are kept for CODNA_EVENT_RETENTION so a failure can be investigated, then
// dropped. Expired sessions are already unusable and only occupy rows.
// Tombstoned documents are purged once their window passes, unless a link
// decision is still pending on them -- somebody else's unresolved choice keeps
// the row alive, because purging underneath them would silently remove the
// option to restore. Revision history is kept forever and is not touched here.
//
// A page's files go when the page is purged, and one other way: a file no
// revision of its page has ever named -- pasted, then the edit abandoned -- is
// collected once attachment.UnreferencedAfter has passed (docs/adr/0015).
//
// These jobs were configured from the first migration and, for a while, never
// ran: the settings were parsed and nothing read them. A status endpoint would
// have shown an events table that only ever grew.
package maintenance

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/speech"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// LockKey identifies the maintenance lock to Postgres. Any replica may run
// the jobs; the advisory lock is what stops two from running them at once.
// Exported so a test can hold it the way another replica would.
const LockKey int64 = 0x636f646e61 // "codna"

// Config bounds the jobs.
type Config struct {
	// EventRetention is how long processed outbox events are kept.
	EventRetention time.Duration
	// Interval is how often the loop runs. Each run is jittered by up to a
	// quarter of it, so replicas started together do not all try the lock in
	// the same second forever.
	Interval time.Duration
}

// Report says what one run did.
type Report struct {
	At              time.Time
	Skipped         bool // another replica held the lock
	EventsDeleted   int64
	SessionsDeleted int64
	DocumentsPurged int64
	// FilesCollected counts files whose bytes were deleted: a purged page's,
	// and abandoned uploads.
	FilesCollected int64
	// OriginalsDeleted counts uploads kept whole for a page (the file it was
	// made from, the audio it is the transcript of) deleted with it, and
	// RecordingsDeleted the recordings, with what they kept of their
	// speakers' voices (docs/adr/0067).
	OriginalsDeleted  int64
	RecordingsDeleted int64
	// AgentActivityDeleted counts days of an agent's reads, and hours of
	// people viewing as it, older than an agent page shows (adr/0021).
	AgentActivityDeleted int64
	// RunInputsCleared counts automation runs whose record of what their
	// sources answered was dropped at 30 days (adr/0025).
	RunInputsCleared int64
	// AskPromptsCleared counts asks whose prompt, which holds what their
	// script read, was dropped at 30 days, as run inputs are (adr/0026).
	AskPromptsCleared int64
	// RequestsDeleted counts requests other apps sent to incoming
	// connections, deleted at 7 days (adr/0027).
	RequestsDeleted int64
	// MediaLinksDeleted counts media links a run's calls carried, with their
	// uses, gone once their run's record is 30 days old (docs/adr/0055).
	MediaLinksDeleted int64
	// CallAnswersCleared counts calls whose record of what the API answered
	// was dropped at 30 days, as run inputs are (adr/0028).
	CallAnswersCleared int64
	// LatersDeleted counts later steps that ran, or were dropped, more than
	// 30 days ago (adr/0031).
	LatersDeleted int64
	// ConversationsDeleted counts chat conversations deleted 90 days after
	// they were closed (adr/0050).
	ConversationsDeleted int64
	// AgentQuestionsDeleted counts the questions asked of agents, with their
	// answers and exchanges, deleted 90 days on (docs/adr/0051).
	AgentQuestionsDeleted int64
	// SpeechDeleted counts pieces of audio read aloud that nobody played for
	// 30 days, deleted with their bytes (docs/adr/0054).
	SpeechDeleted int64
	// ChecksExpired counts wiki pages' checks that ran out and whose people
	// were told (docs/adr/0056).
	ChecksExpired int64
}

// RunInputsKept is how long a run's record keeps what its sources answered.
const RunInputsKept = 30 * 24 * time.Hour

type Runner struct {
	store *store.Store
	auth  *auth.Service
	// blobs holds the bytes of pages' files. Nil leaves them in storage when
	// their rows go, which only a test should want.
	blobs storage.Store
	// checks finds wiki pages' checks that ran out (docs/adr/0056). Nil
	// leaves them, which only a test should want.
	checks *check.Service
	cfg    Config
	log    *slog.Logger
	now    func() time.Time

	mu   sync.Mutex
	last *Report
}

type Option func(*Runner)

func WithLogger(l *slog.Logger) Option    { return func(r *Runner) { r.log = l } }
func WithClock(f func() time.Time) Option { return func(r *Runner) { r.now = f } }

// WithChecks lets each run find the wiki pages whose check ran out, and
// tell their owners (docs/adr/0056). Not retention, but hourly and
// once across replicas, as the jobs here are.
func WithChecks(c *check.Service) Option { return func(r *Runner) { r.checks = c } }

// WithBlobs is where pages' files are kept, so purging a page deletes them.
func WithBlobs(b storage.Store) Option { return func(r *Runner) { r.blobs = b } }

func New(st *store.Store, authSvc *auth.Service, cfg Config, opts ...Option) *Runner {
	if cfg.Interval <= 0 {
		cfg.Interval = time.Hour
	}
	r := &Runner{
		store: st, auth: authSvc, cfg: cfg, log: slog.Default(),
		now: func() time.Time { return time.Now().UTC() },
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Run loops until the context is cancelled. The first run happens after one
// jittered interval, not at startup: a fleet rolling out would otherwise
// purge on every pod's boot.
func (r *Runner) Run(ctx context.Context) error {
	r.log.Info("maintenance started", "interval", r.cfg.Interval, "event_retention", r.cfg.EventRetention)
	for {
		jitter := time.Duration(rand.Int64N(int64(r.cfg.Interval / 4)))
		select {
		case <-ctx.Done():
			r.log.Info("maintenance stopped")
			return nil
		case <-time.After(r.cfg.Interval + jitter):
		}

		report, err := r.runGuarded(ctx)
		if err != nil {
			r.log.Error("maintenance failed", "error", err)
			continue
		}
		if !report.Skipped {
			r.log.Info("maintenance ran",
				"events_deleted", report.EventsDeleted,
				"sessions_deleted", report.SessionsDeleted,
				"documents_purged", report.DocumentsPurged,
				"files_collected", report.FilesCollected)
		}
	}
}

// runGuarded is RunOnce with a panic turned into a failed run, so a bug in a
// retention job costs one run rather than the whole process.
func (r *Runner) runGuarded(ctx context.Context) (report Report, err error) {
	defer func() {
		if p := recover(); p != nil {
			r.log.Error("maintenance panicked", "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return r.RunOnce(ctx)
}

// RunOnce runs every job under the advisory lock, and reports Skipped when
// another replica holds it. Exported so tests and operators can drive it.
func (r *Runner) RunOnce(ctx context.Context) (Report, error) {
	report := Report{At: r.now()}

	// A session-level advisory lock lives on one connection, so the jobs run
	// on that same connection for as long as it is held.
	conn, err := r.store.Pool().Acquire(ctx)
	if err != nil {
		return report, fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", LockKey).Scan(&locked); err != nil {
		return report, fmt.Errorf("try maintenance lock: %w", err)
	}
	if !locked {
		report.Skipped = true
		r.remember(report)
		return report, nil
	}
	defer func() {
		var unlocked bool
		_ = conn.QueryRow(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", LockKey).Scan(&unlocked)
	}()

	// Each job stands alone: a failure in one is reported and the rest still
	// run, so a broken purge does not also stop sessions being reclaimed.
	var errs []error

	if r.cfg.EventRetention > 0 {
		cutoff := report.At.Add(-r.cfg.EventRetention)
		n, err := r.store.DeleteProcessedEventsBefore(ctx, &cutoff)
		if err != nil {
			errs = append(errs, fmt.Errorf("event retention: %w", err))
		}
		report.EventsDeleted = n
	}

	n, err := r.auth.PurgeExpiredSessions(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("session purge: %w", err))
	}
	report.SessionsDeleted = n

	purged, err := r.purgeTombstones(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("tombstone purge: %w", err))
	}
	report.DocumentsPurged = purged.pages
	report.FilesCollected += purged.files
	report.OriginalsDeleted = purged.originals
	report.RecordingsDeleted = purged.recordings

	collected, err := r.collectUnreferenced(ctx, report.At)
	if err != nil {
		errs = append(errs, fmt.Errorf("file collection: %w", err))
	}
	report.FilesCollected += collected

	before := report.At.Add(-people.AgentActivityKept)
	agentRows, err := r.store.DeleteAgentActivityBefore(ctx, pgtype.Date{Time: before, Valid: true})
	if err != nil {
		errs = append(errs, fmt.Errorf("agent activity: %w", err))
	}
	report.AgentActivityDeleted = agentRows

	cleared, err := r.store.ClearRunInputsBefore(ctx, report.At.Add(-RunInputsKept))
	if err != nil {
		errs = append(errs, fmt.Errorf("run inputs: %w", err))
	}
	report.RunInputsCleared = cleared

	closedBefore := report.At.Add(-chat.ConversationKept)
	conversations, err := r.store.DeleteChatConversationsClosedBefore(ctx, &closedBefore)
	if err != nil {
		errs = append(errs, fmt.Errorf("chat conversations: %w", err))
	}
	report.ConversationsDeleted = conversations

	askedBefore := report.At.Add(-chat.QuestionsKept)
	asked, err := r.store.DeleteAgentAsksBefore(ctx, askedBefore)
	if err != nil {
		errs = append(errs, fmt.Errorf("agent questions: %w", err))
	}
	if _, err := r.store.DeleteAgentExchangesBefore(ctx, askedBefore); err != nil {
		errs = append(errs, fmt.Errorf("agent exchanges: %w", err))
	}
	report.AgentQuestionsDeleted = asked

	prompts, err := r.store.ClearModelAskPromptsBefore(ctx, report.At.Add(-RunInputsKept))
	if err != nil {
		errs = append(errs, fmt.Errorf("ask prompts: %w", err))
	}
	report.AskPromptsCleared = prompts

	requests, err := r.store.PruneIncomingRequests(ctx, report.At.Add(-connection.RequestsKept))
	if err != nil {
		errs = append(errs, fmt.Errorf("incoming requests: %w", err))
	}
	report.RequestsDeleted = requests

	answers, err := r.store.ClearCallAnswersBefore(ctx, report.At.Add(-RunInputsKept))
	if err != nil {
		errs = append(errs, fmt.Errorf("call answers: %w", err))
	}
	report.CallAnswersCleared = answers

	links, err := r.store.PruneMediaLinks(ctx, report.At.Add(-RunInputsKept))
	if err != nil {
		errs = append(errs, fmt.Errorf("media links: %w", err))
	}
	report.MediaLinksDeleted = links

	finished := report.At.Add(-RunInputsKept)
	laters, err := r.store.PruneLaters(ctx, &finished)
	if err != nil {
		errs = append(errs, fmt.Errorf("later steps: %w", err))
	}
	report.LatersDeleted = laters

	speechKeys, err := r.store.DeleteSpeechAudioPlayedBefore(ctx, sqlcgen.DeleteSpeechAudioPlayedBeforeParams{
		Cutoff: report.At.Add(-speech.Kept), RowLimit: 1000,
	})
	if err != nil {
		errs = append(errs, fmt.Errorf("speech audio: %w", err))
	}
	report.SpeechDeleted = int64(len(speechKeys))
	r.deleteBlobs(ctx, speechKeys)

	if r.checks != nil {
		expired, err := r.checks.Sweep(ctx, report.At)
		if err != nil {
			errs = append(errs, fmt.Errorf("checks that ran out: %w", err))
		}
		report.ChecksExpired = int64(expired)
	}

	r.remember(report)
	if len(errs) > 0 {
		return report, fmt.Errorf("%d job(s) failed: %v", len(errs), errs)
	}
	return report, nil
}

// purged counts what a purge took.
type purged struct{ pages, files, originals, recordings int64 }

// purgeTombstones hard-deletes documents past their window. Bounded per run
// so a backlog of thousands is worked off across runs rather than in one
// long transaction holding the lock.
//
// What was only ever the page's goes with it: its files, the upload it was
// made from, and the recording it is the transcript of, with the audio and
// what the recording kept of its speakers' voices. Once the page is gone
// nobody can reach them, and they say as much as the page did. A voice
// someone named stays: forgetting it is that person's own act (adr/0067).
//
// The keys are read first, the rows go in one transaction with the page, and
// the bytes are deleted after. That order can leave bytes behind if the
// process dies in between, but never takes a file from a page that was
// restored at the last moment: such a page is not deleted, and nothing of
// its is.
func (r *Runner) purgeTombstones(ctx context.Context) (purged, error) {
	var out purged
	ids, err := r.store.PurgeableDocuments(ctx, 500)
	if err != nil {
		return out, err
	}
	for _, id := range ids {
		// The page's own files, and the bytes of its original and recording.
		var fileKeys, otherKeys []string
		var originals, recordings int64
		gone := false
		err := r.store.Tx(ctx, func(q *sqlcgen.Queries) error {
			files, err := q.AttachmentKeysForDocument(ctx, id)
			if err != nil {
				return err
			}
			recs, err := q.PurgedDocumentRecordings(ctx, &id)
			if err != nil {
				return err
			}
			origs, err := q.PurgedDocumentOriginals(ctx, &id)
			if err != nil {
				return err
			}
			var parts []string
			if len(recs) > 0 {
				if parts, err = q.PurgedRecordingKeys(ctx, recs); err != nil {
					return err
				}
			}
			n, err := q.HardDeleteDocument(ctx, id)
			if err != nil || n == 0 {
				return err
			}
			gone = true
			if len(recs) > 0 {
				if recordings, err = q.DeleteRecordingsByID(ctx, recs); err != nil {
					return err
				}
			}
			var origIDs []uuid.UUID
			for _, o := range origs {
				origIDs = append(origIDs, o.ID)
				if o.StorageKey != nil {
					parts = append(parts, *o.StorageKey)
				}
			}
			if len(origIDs) > 0 {
				if originals, err = q.DeleteIngestionsByID(ctx, origIDs); err != nil {
					return err
				}
			}
			fileKeys, otherKeys = files, parts
			return nil
		})
		if err != nil {
			return out, err
		}
		if !gone {
			continue
		}
		out.pages++
		out.originals += originals
		out.recordings += recordings
		out.files += r.deleteBlobs(ctx, fileKeys)
		r.deleteBlobs(ctx, otherKeys)
	}
	return out, nil
}

// collectUnreferenced deletes the files no revision of their page has named,
// once they are old enough. Files named since the last run are marked first,
// so each is looked for in the history until it is found and never again.
func (r *Runner) collectUnreferenced(ctx context.Context, now time.Time) (int64, error) {
	if _, err := r.store.MarkReferencedAttachments(ctx); err != nil {
		return 0, err
	}
	keys, err := r.store.DeleteUnreferencedAttachments(ctx, sqlcgen.DeleteUnreferencedAttachmentsParams{
		Cutoff: now.Add(-attachment.UnreferencedAfter), RowLimit: 500,
	})
	if err != nil {
		return 0, err
	}
	return r.deleteBlobs(ctx, keys), nil
}

// deleteBlobs deletes stored bytes whose rows are gone, and says how many it
// could. One it could not is logged and left: the page or file it belonged
// to is gone either way.
func (r *Runner) deleteBlobs(ctx context.Context, keys []string) int64 {
	if r.blobs == nil {
		return 0
	}
	var n int64
	for _, key := range keys {
		if err := r.blobs.Delete(ctx, key); err != nil {
			r.log.Warn("could not delete a file's bytes", "key", key, "error", err)
			continue
		}
		n++
	}
	return n
}

// LastRun reports the most recent run, if there has been one, for the status
// endpoint: "is maintenance actually happening" is a question worth being
// able to answer without reading logs.
func (r *Runner) LastRun() (Report, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == nil {
		return Report{}, false
	}
	return *r.last, true
}

func (r *Runner) remember(report Report) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = &report
}
