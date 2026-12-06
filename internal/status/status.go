// Package status answers "how is this instance doing" for whoever operates it:
// a person on the People page, or a tool managing several CoDNA instances.
//
// Everything here is a count or a setting. Nothing in it is a document, a
// name, or a grant, so an admin read token can fetch it without the answer
// being worth stealing.
package status

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/version"
)

// Maintenance is what the status needs to know about the retention loop.
type Maintenance interface {
	LastRun() (at time.Time, ran bool)
}

type Config struct {
	// MaxAttempts is the outbox worker's limit, past which an event is
	// dead-lettered. The count of those is the number that matters most here.
	MaxAttempts int32
	StartedAt   time.Time
	OrgName     string
	InstanceID  string
	// Settings is the non-secret configuration, for a console to show and for
	// an operator to check what an instance is actually running with.
	Settings    map[string]any
	Maintenance Maintenance
}

type Service struct {
	store *store.Store
	cfg   Config
	now   func() time.Time
}

func New(st *store.Store, cfg Config) *Service {
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = outbox.MaxAttempts
	}
	return &Service{store: st, cfg: cfg, now: func() time.Time { return time.Now().UTC() }}
}

// Snapshot is one reading of the instance.
type Snapshot struct {
	InstanceID string
	OrgName    string
	Version    string
	StartedAt  time.Time
	Uptime     time.Duration

	Documents   map[string]SpaceCount
	Users       Counts
	Groups      int64
	Automations Counts
	Ingestions  IngestionCounts
	Outbox      OutboxCounts

	LastMaintenanceAt *time.Time
	Settings          map[string]any
}

type SpaceCount struct {
	Live       int64
	Tombstoned int64
}

// Counts is a pair of "on" and "off": active/inactive users, enabled/disabled
// automations.
type Counts struct {
	On  int64
	Off int64
}

type IngestionCounts struct {
	Failed       int64
	StorageBytes int64
}

type OutboxCounts struct {
	Backlog     int64
	DeadLetters int64
}

func (s *Service) Snapshot(ctx context.Context, actor domain.Actor) (Snapshot, error) {
	if !actor.IsManagement() {
		return Snapshot{}, domain.Denied("read the instance status",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}

	now := s.now()
	out := Snapshot{
		InstanceID: s.cfg.InstanceID, OrgName: s.cfg.OrgName, Version: version.Version,
		StartedAt: s.cfg.StartedAt, Uptime: now.Sub(s.cfg.StartedAt).Truncate(time.Second),
		Documents: map[string]SpaceCount{}, Settings: s.cfg.Settings,
	}
	if out.Settings == nil {
		out.Settings = map[string]any{}
	}

	bySpace, err := s.store.CountDocumentsBySpace(ctx)
	if err != nil {
		return out, fmt.Errorf("count documents: %w", err)
	}
	for _, space := range []domain.Space{domain.SpaceRaw, domain.SpaceWiki, domain.SpaceOutput} {
		out.Documents[string(space)] = SpaceCount{}
	}
	for _, row := range bySpace {
		out.Documents[string(row.Space)] = SpaceCount{Live: row.Live, Tombstoned: row.Tombstoned}
	}

	users, err := s.store.CountUsers(ctx)
	if err != nil {
		return out, fmt.Errorf("count users: %w", err)
	}
	out.Users = Counts{On: users.Active, Off: users.Inactive}

	if out.Groups, err = s.store.CountGroups(ctx); err != nil {
		return out, fmt.Errorf("count groups: %w", err)
	}

	autos, err := s.store.CountAutomations(ctx)
	if err != nil {
		return out, fmt.Errorf("count automations: %w", err)
	}
	out.Automations = Counts{On: autos.Enabled, Off: autos.Disabled}

	if out.Ingestions.Failed, err = s.store.CountFailedIngestions(ctx); err != nil {
		return out, fmt.Errorf("count ingestions: %w", err)
	}
	if out.Ingestions.StorageBytes, err = s.store.SumIngestedBytes(ctx); err != nil {
		return out, fmt.Errorf("sum storage: %w", err)
	}

	if out.Outbox.Backlog, err = s.store.CountUnprocessedEvents(ctx); err != nil {
		return out, fmt.Errorf("count backlog: %w", err)
	}
	if out.Outbox.DeadLetters, err = s.store.CountDeadLetteredEvents(ctx, s.cfg.MaxAttempts); err != nil {
		return out, fmt.Errorf("count dead letters: %w", err)
	}

	if s.cfg.Maintenance != nil {
		if at, ran := s.cfg.Maintenance.LastRun(); ran {
			out.LastMaintenanceAt = &at
		}
	}
	return out, nil
}

// DeadEvent is an outbox event that exhausted its attempts.
type DeadEvent struct {
	ID         uuid.UUID
	Type       string
	DocumentID *uuid.UUID
	Attempts   int32
	LastError  string
	CreatedAt  time.Time
}

// DeadLetters lists events the worker gave up on. They are kept rather than
// dropped so the failure can be read, and retried once its cause is fixed.
func (s *Service) DeadLetters(ctx context.Context, actor domain.Actor, limit int32) ([]DeadEvent, error) {
	if !actor.IsManagement() {
		return nil, domain.Denied("read dead-lettered events",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.store.DeadLetteredEvents(ctx, sqlcgen.DeadLetteredEventsParams{
		MaxAttempts: s.cfg.MaxAttempts, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list dead letters: %w", err)
	}
	out := make([]DeadEvent, 0, len(rows))
	for _, r := range rows {
		e := DeadEvent{ID: r.ID, Type: r.EventType, DocumentID: r.DocumentID, Attempts: r.Attempts, CreatedAt: r.CreatedAt}
		if r.LastError != nil {
			e.LastError = consumersOnly(*r.LastError)
		}
		out = append(out, e)
	}
	return out, nil
}

// consumersOnly reduces a recorded failure to the names of the consumers that
// failed. The worker records only names now, but rows written before it did
// hold each consumer's error text, and that text can carry document addresses
// and link targets. One line was "name: text"; the new form is "a, b".
func consumersOnly(recorded string) string {
	var names []string
	seen := map[string]bool{}
	for _, line := range strings.Split(recorded, "\n") {
		candidates := strings.Split(line, ",")
		if head, _, found := strings.Cut(line, ":"); found {
			candidates = []string{head}
		}
		for _, c := range candidates {
			c = strings.TrimSpace(c)
			if consumerName.MatchString(c) && !seen[c] {
				seen[c] = true
				names = append(names, c)
			}
		}
	}
	return strings.Join(names, ", ")
}

var consumerName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

// Retry hands a dead-lettered event back to the worker.
func (s *Service) Retry(ctx context.Context, actor domain.Actor, id uuid.UUID) error {
	if !actor.IsManagement() {
		return domain.Denied("retry an event", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.RetryEvent(ctx, id)
		if err != nil {
			return fmt.Errorf("retry event: %w", err)
		}
		if n == 0 {
			// Already processed, or never existed: either way nothing to retry.
			return domain.DeniedRead("event")
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "event.retry", Details: map[string]any{"event_id": id},
		})
	})
}
