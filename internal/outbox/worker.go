// Package outbox drains the transactional event log and dispatches each event
// to its consumers.
//
// This is the spine described in docs/architecture.md: every mutation commits
// its change and an event together, and everything derived -- the search
// index, the link graph, notifications, automations -- is a consumer of that
// log rather than something the write path calls directly.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// NotifyChannel is the Postgres channel the events trigger signals on.
const NotifyChannel = "codna_events"

// MaxAttempts is how many times an event is tried before it is a dead letter.
// With the waits between attempts doubling from half a minute up to an hour,
// the last attempt comes about three hours after the first: long enough to
// ride out Typesense or the database being away for a while, and an event
// that still fails then needs a person.
const MaxAttempts int32 = 10

// Consumer handles events. Implementations MUST be idempotent: delivery is
// at-least-once, because a worker can die between doing its work and recording
// that it did. A retry after a failure runs only the consumers that have not
// yet succeeded on the event.
type Consumer interface {
	// Name identifies the consumer in logs and errors.
	Name() string
	// Handles reports whether this consumer wants a given event type.
	Handles(eventType string) bool
	Handle(ctx context.Context, ev Event) error
}

type Worker struct {
	store     *store.Store
	consumers []Consumer
	log       *slog.Logger

	workerID     string
	batchSize    int32
	maxAttempts  int32
	lease        time.Duration
	pollInterval time.Duration
	retryBase    time.Duration
	retryMax     time.Duration
}

type Option func(*Worker)

func WithBatchSize(n int32) Option     { return func(w *Worker) { w.batchSize = n } }
func WithMaxAttempts(n int32) Option   { return func(w *Worker) { w.maxAttempts = n } }
func WithLease(d time.Duration) Option { return func(w *Worker) { w.lease = d } }
func WithPoll(d time.Duration) Option  { return func(w *Worker) { w.pollInterval = d } }
func WithLogger(l *slog.Logger) Option { return func(w *Worker) { w.log = l } }
func WithWorkerID(id string) Option    { return func(w *Worker) { w.workerID = id } }

// WithRetryDelay sets the wait after the first failure, doubled after each
// one that follows, up to max. Zero retries at once, which tests use.
func WithRetryDelay(base, max time.Duration) Option {
	return func(w *Worker) { w.retryBase, w.retryMax = base, max }
}

func New(st *store.Store, consumers []Consumer, opts ...Option) *Worker {
	w := &Worker{
		store:       st,
		consumers:   consumers,
		log:         slog.Default(),
		workerID:    defaultWorkerID(),
		batchSize:   50,
		maxAttempts: MaxAttempts,
		retryBase:   30 * time.Second,
		retryMax:    time.Hour,
		// The lease must exceed the slowest plausible handler. Too short and a
		// second worker starts duplicate work while the first is still going.
		lease:        2 * time.Minute,
		pollInterval: 5 * time.Second,
	}
	for _, o := range opts {
		o(w)
	}
	return w
}

// Run drains continuously until the context is cancelled.
//
// Woken by NOTIFY for latency and by a ticker as a floor. The ticker is not
// redundant: a notification sent while this worker is between connections is
// simply lost, and without the poll those events would sit unprocessed until
// something else happened to arrive.
func (w *Worker) Run(ctx context.Context) error {
	wake := make(chan struct{}, 1)
	go w.listen(ctx, wake)

	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	w.log.Info("outbox worker started",
		"worker_id", w.workerID, "consumers", len(w.consumers), "poll", w.pollInterval)

	for {
		// Drain fully before waiting again, so a backlog is not metered out
		// one batch per tick.
		for {
			n, err := w.DrainOnce(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				w.log.Error("outbox drain failed", "error", err)
				break
			}
			if n < int(w.batchSize) {
				break
			}
		}

		select {
		case <-ctx.Done():
			w.log.Info("outbox worker stopped")
			return nil
		case <-wake:
		case <-ticker.C:
		}
	}
}

// DrainOnce claims and processes a single batch, returning how many events it
// handled. Exported so tests can drive the worker deterministically instead of
// waiting on timers.
func (w *Worker) DrainOnce(ctx context.Context) (int, error) {
	batch, err := w.store.ClaimEvents(ctx, sqlcgen.ClaimEventsParams{
		MaxAttempts: w.maxAttempts,
		BatchSize:   w.batchSize,
		WorkerID:    &w.workerID,
		Lease:       interval(w.lease),
	})
	if err != nil {
		return 0, fmt.Errorf("claim events: %w", err)
	}

	for _, row := range batch {
		w.process(ctx, eventFrom(row))
	}
	return len(batch), nil
}

func (w *Worker) process(ctx context.Context, ev Event) {
	var (
		failures []error
		failed   []string
		handled  = slices.Clone(ev.handled)
	)

	for _, c := range w.consumers {
		if !c.Handles(ev.Type) || slices.Contains(ev.handled, c.Name()) {
			continue
		}
		if err := w.handle(ctx, c, ev); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", c.Name(), err))
			failed = append(failed, c.Name())
			continue
		}
		handled = append(handled, c.Name())
	}

	if len(failures) == 0 {
		if err := w.store.MarkEventProcessed(ctx, ev.ID); err != nil {
			w.log.Error("could not mark event processed",
				"event_id", ev.ID, "type", ev.Type, "error", err)
		}
		return
	}

	// The consumers that succeeded are recorded, so the retry runs only the
	// ones that failed. Re-running the others is not harmless: the notifier
	// would tell someone twice, and an automation would act twice.
	err := errors.Join(failures...)
	retryAfter := w.retryDelay(ev.Attempts)
	w.log.Error("event handling failed",
		"event_id", ev.ID, "type", ev.Type,
		"attempts", ev.Attempts, "retry_after", retryAfter, "error", err)

	// The row records which consumers failed, never their error text. That
	// text can carry document addresses and link targets, and the dead-letter
	// list is read by people who run the instance without reading what it
	// holds. The log line above has the detail, keyed by event id.
	msg := strings.Join(failed, ", ")
	if markErr := w.store.MarkEventFailed(ctx, sqlcgen.MarkEventFailedParams{
		ID: ev.ID, LastError: &msg, RetryAfter: interval(retryAfter), HandledBy: handled,
	}); markErr != nil {
		w.log.Error("could not record event failure", "event_id", ev.ID, "error", markErr)
	}
}

// handle runs one consumer, and turns a panic into a failure of this event.
// Uncaught, it would take the whole process down with it -- the web UI and
// MCP included -- and the event would panic again on every restart.
func (w *Worker) handle(ctx context.Context, c Consumer, ev Event) (err error) {
	defer func() {
		if r := recover(); r != nil {
			w.log.Error("outbox consumer panicked",
				"event_id", ev.ID, "type", ev.Type, "consumer", c.Name(),
				"panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return c.Handle(ctx, ev)
}

// retryDelay is the wait before the attempt after this one: the base after
// the first failure, doubling after each that follows, never above the max.
func (w *Worker) retryDelay(attempts int32) time.Duration {
	d := w.retryBase
	for i := int32(1); i < attempts && d < w.retryMax; i++ {
		d *= 2
	}
	return min(d, w.retryMax)
}

// listen waits on Postgres NOTIFY and pokes the wake channel.
func (w *Worker) listen(ctx context.Context, wake chan<- struct{}) {
	for ctx.Err() == nil {
		if err := w.listenOnce(ctx, wake); err != nil && ctx.Err() == nil {
			w.log.Warn("outbox listener reconnecting", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}
}

func (w *Worker) listenOnce(ctx context.Context, wake chan<- struct{}) error {
	conn, err := w.store.Pool().Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "LISTEN "+NotifyChannel); err != nil {
		return err
	}

	for {
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			return err
		}
		// Non-blocking: the channel has capacity 1 and the worker drains
		// fully, so coalescing a burst of notifications into one wake-up is
		// correct rather than lossy.
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// Backlog reports how many events are waiting, for health checks and metrics.
func (w *Worker) Backlog(ctx context.Context) (int64, error) {
	return w.store.CountUnprocessedEvents(ctx)
}

func defaultWorkerID() string {
	host, err := hostname()
	if err != nil || host == "" {
		host = "codna"
	}
	return fmt.Sprintf("%s-%d", host, time.Now().UnixNano()%1e6)
}
