package automation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Scheduler fires scheduled automations.
//
// The next run time lives in Postgres rather than in an in-process timer
// wheel, and due rows are claimed with FOR UPDATE SKIP LOCKED. That is what
// lets several replicas run at once without double-firing a tick or dropping
// one -- and it means a restart does not lose the schedule.
type Scheduler struct {
	store  *store.Store
	runner *Runner
	log    *slog.Logger
	tick   time.Duration
	now    func() time.Time
}

type SchedulerOption func(*Scheduler)

func WithTick(d time.Duration) SchedulerOption { return func(s *Scheduler) { s.tick = d } }
func WithSchedulerLogger(l *slog.Logger) SchedulerOption {
	return func(s *Scheduler) { s.log = l }
}
func WithSchedulerClock(f func() time.Time) SchedulerOption {
	return func(s *Scheduler) { s.now = f }
}

func NewScheduler(st *store.Store, runner *Runner, opts ...SchedulerOption) *Scheduler {
	s := &Scheduler{
		store: st, runner: runner, log: slog.Default(), tick: 30 * time.Second,
		now: func() time.Time { return time.Now().UTC() },
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Run polls until the context is cancelled.
func (s *Scheduler) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.tick)
	defer ticker.Stop()

	s.log.Info("automation scheduler started", "tick", s.tick)
	for {
		select {
		case <-ctx.Done():
			s.log.Info("automation scheduler stopped")
			return nil
		case <-ticker.C:
			if n, err := s.RunDue(ctx); err != nil {
				s.log.Error("scheduler tick failed", "error", err)
			} else if n > 0 {
				s.log.Info("scheduled automations fired", "count", n)
			}
			if n, err := s.RunLater(ctx); err != nil {
				s.log.Error("later steps failed", "error", err)
			} else if n > 0 {
				s.log.Info("later steps came due", "count", n)
			}
		}
	}
}

// RunDue fires every automation that is currently due, returning how many ran.
// Exported so tests can drive the scheduler without waiting on a ticker.
func (s *Scheduler) RunDue(ctx context.Context) (int, error) {
	fired := 0
	// Bounded so a backlog of due automations cannot monopolise the loop: the
	// remainder is picked up on the next tick.
	for fired < 100 {
		if ctx.Err() != nil {
			return fired, ctx.Err()
		}

		a, ok, err := s.claim(ctx)
		if err != nil {
			return fired, err
		}
		if !ok {
			return fired, nil
		}

		// A run that fails is recorded and the schedule still advances. An
		// automation that threw at 09:00 on Monday should try again next
		// Monday, not immediately and forever.
		if err := s.fire(ctx, a); err != nil {
			s.log.Error("scheduled automation failed",
				"automation", a.ID, "name", a.Name, "error", err)
		}
		fired++
	}
	return fired, nil
}

// RunLater runs every step that is due (docs/adr/0031), returning how many
// it ran or dropped. Each is claimed first, so no other process runs it, and
// runs at most once.
func (s *Scheduler) RunLater(ctx context.Context) (int, error) {
	done := 0
	for done < 100 {
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		l, err := s.store.ClaimDueLater(ctx)
		if store.IsNotFound(err) {
			return done, nil
		}
		if err != nil {
			return done, err
		}
		if err := s.later(ctx, l); err != nil {
			s.log.Error("later step failed", "later", l.ID, "automation", l.AutomationID, "error", err)
		}
		done++
	}
	return done, nil
}

// later runs one claimed step, or drops it: its automation is switched off,
// or its owner has left.
func (s *Scheduler) later(ctx context.Context, l sqlcgen.AutomationLater) (err error) {
	finish := func(status string, run *uuid.UUID, note string) error {
		var n *string
		if note != "" {
			n = &note
		}
		return s.store.FinishLater(ctx, sqlcgen.FinishLaterParams{ID: l.ID, Status: status, RunID: run, Note: n})
	}
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("later step panicked", "later", l.ID, "panic", r, "stack", string(debug.Stack()))
			err = errors.Join(fmt.Errorf("panic: %v", r), finish("dropped", nil, "it failed to start"))
		}
	}()
	row, err := s.store.GetAutomation(ctx, l.AutomationID)
	if err != nil {
		return err
	}
	a := view(row)
	if !a.Enabled {
		return finish("dropped", nil, "its automation was switched off when it came due")
	}
	if _, err := s.runner.auth.ActorByID(ctx, a.OwnerID); err != nil {
		return finish("dropped", nil, "its automation's owner has left")
	}
	asked := l.AskedByRun
	run, err := s.runner.Run(ctx, a, Trigger{
		Type: EventLater, At: s.now(), Due: l.DueAt, Then: l.ThenValue, Step: int(l.Step), AskedBy: &asked,
	})
	if err != nil {
		_ = finish("dropped", nil, "it failed to start")
		return err
	}
	return finish("ran", &run.ID, "")
}

// fire runs one claimed automation. A panic in the host's side of a run is a
// failed run, like any other: the schedule has already advanced, and the
// process -- the web UI and MCP with it -- stays up.
func (s *Scheduler) fire(ctx context.Context, a Automation) (err error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("scheduled automation panicked",
				"automation", a.ID, "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	_, err = s.runner.Run(ctx, a, Trigger{Type: "schedule.tick", At: s.now()})
	return err
}

// claim takes one due automation and advances its schedule.
//
// The lock is held across the whole claim, because computing the next run
// needs the cron expression and cannot happen in SQL. Releasing it in between
// -- by writing a placeholder next_run_at and correcting it afterwards --
// leaves the row due for that window, and a second replica fires the same
// tick. A concurrent test catches it; a single-process one never will.
func (s *Scheduler) claim(ctx context.Context) (Automation, bool, error) {
	var (
		claimed Automation
		found   bool
	)

	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.LockDueAutomation(ctx)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}

		a := view(row)

		// Computed from now rather than from the scheduled time, so a
		// deployment that was down over a tick skips it instead of firing a
		// burst of catch-up runs nobody wanted.
		next, err := NextRun(a.Schedule, a.Timezone, s.now())
		if err != nil {
			// An unschedulable expression got past validation, or a timezone
			// left the system database. Either way it cannot be left due: it
			// would be claimed again on every tick, forever.
			s.log.Error("disabling an automation with an unusable schedule",
				"automation", a.ID, "schedule", a.Schedule, "error", err)
			return q.SetAutomationEnabled(ctx, sqlcgen.SetAutomationEnabledParams{
				ID: a.ID, Enabled: false,
			})
		}

		if err := q.AdvanceSchedule(ctx, sqlcgen.AdvanceScheduleParams{
			ID: a.ID, NextRunAt: &next,
		}); err != nil {
			return err
		}
		claimed, found = a, true
		return nil
	})
	if err != nil {
		return Automation{}, false, err
	}
	return claimed, found, nil
}
