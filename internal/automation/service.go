package automation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Service is the management surface: registering automations, listing them,
// and reading their run history. Execution lives in the Runner.
type Service struct {
	store   *store.Store
	runtime sandbox.Runtime
	now     func() time.Time
	// models says whether a model may be named (WithModels); without one,
	// any well-formed name is kept.
	models interface {
		AllowedModel(ctx context.Context, ref string) error
	}
	// conns finds the incoming connection an automation listens to
	// (WithConnections).
	conns *connection.Service
	// limits are the ones its runs get (WithLimits): a script is checked
	// within the time it will have, not the sandbox's default.
	limits sandbox.Limits
	// docs finds the one page a scope names, as the owner
	// (WithDocuments).
	docs *document.Service
}

// WithDocuments lets a scope name one page (docs/adr/0055).
func (s *Service) WithDocuments(d *document.Service) *Service {
	s.docs = d
	return s
}

// scopedPage finds the one page a scope names, as the owner, and keeps its
// id: a page moved stays in scope. One the owner cannot read is as one that
// is not there.
func (s *Service) scopedPage(ctx context.Context, owner domain.Actor, in *Input) error {
	if in.Scope.Document == "" {
		return nil
	}
	if s.docs == nil {
		return domain.Invalid("this server cannot look up the page a scope names")
	}
	doc, err := s.docs.Get(ctx, owner, in.Scope.Document)
	if err != nil {
		return domain.Invalid("the scope names %q, which is not a page you can read", in.Scope.Document)
	}
	in.Scope.Document = doc.ID.String()
	return nil
}

// WithLimits checks scripts within the limits the Runner runs them with.
func (s *Service) WithLimits(l sandbox.Limits) *Service {
	s.limits = l
	return s
}

// WithConnections lets an automation listen to an incoming connection
// (docs/adr/0027).
func (s *Service) WithConnections(c *connection.Service) *Service {
	s.conns = c
	return s
}

// listening finds the incoming connection in.From names, as the owner names
// it, or keeps the one it listens to when from is not given.
func (s *Service) listening(ctx context.Context, owner domain.Actor, in *Input, current *uuid.UUID) error {
	if in.Kind != KindIncoming {
		in.ConnectionID = nil
		return nil
	}
	if in.From == "" {
		if current == nil {
			return domain.Invalid("an incoming automation needs from: the incoming connection it listens to")
		}
		in.ConnectionID = current
		return nil
	}
	if s.conns == nil {
		return domain.Invalid("this server has no connections to listen to")
	}
	c, reason := s.conns.Listenable(ctx, owner, in.From)
	if reason != "" {
		return domain.Invalid("%s", reason)
	}
	in.ConnectionID = &c.ID
	return nil
}

// withFrom says how each incoming automation's owner names the connection it
// listens to.
func (s *Service) withFrom(ctx context.Context, owner uuid.UUID, list []Automation) error {
	if s.conns == nil {
		return nil
	}
	listens := false
	for _, a := range list {
		listens = listens || a.ConnectionID != nil
	}
	if !listens {
		return nil
	}
	refs, err := s.conns.Refs(ctx, owner)
	if err != nil {
		return err
	}
	for i := range list {
		if id := list[i].ConnectionID; id != nil {
			list[i].From = refs[*id]
		}
	}
	return nil
}

// WithModels checks the model an automation names against what the instance
// allows (docs/adr/0026).
func (s *Service) WithModels(m interface {
	AllowedModel(ctx context.Context, ref string) error
}) *Service {
	s.models = m
	return s
}

// checkModel refuses a model the instance does not allow.
func (s *Service) checkModel(ctx context.Context, ref string) error {
	if ref == "" || s.models == nil {
		return nil
	}
	return s.models.AllowedModel(ctx, ref)
}

// NewService takes the runtime scripts run in, to check each one compiles
// before it is stored.
func NewService(st *store.Store, rt sandbox.Runtime) *Service {
	return &Service{store: st, runtime: rt, now: time.Now}
}

// WithClock is for tests that need scheduling to be deterministic.
func (s *Service) WithClock(f func() time.Time) *Service {
	s.now = f
	return s
}

// Create registers an automation owned by the actor.
//
// Ownership is the whole permission story. An automation acts as its owner and
// can never do more than its owner could do by hand, so "who may create one"
// is simply "anyone who may act at all".
func (s *Service) Create(ctx context.Context, actor domain.Actor, in Input) (Automation, error) {
	if err := in.Validate(); err != nil {
		return Automation{}, err
	}
	if err := s.checkScript(ctx, in.Script); err != nil {
		return Automation{}, err
	}
	if err := s.checkModel(ctx, in.Model); err != nil {
		return Automation{}, err
	}
	if err := s.listening(ctx, actor, &in, nil); err != nil {
		return Automation{}, err
	}
	if err := s.scopedPage(ctx, actor, &in); err != nil {
		return Automation{}, err
	}

	scope, err := encodeScope(in.Scope)
	if err != nil {
		return Automation{}, err
	}

	var nextRun *time.Time
	if in.Kind == KindSchedule {
		at, err := NextRun(in.Schedule, in.Timezone, s.now())
		if err != nil {
			return Automation{}, err
		}
		nextRun = &at
	}

	sum := sha256.Sum256([]byte(in.Script))
	row, err := s.store.CreateAutomation(ctx, sqlcgen.CreateAutomationParams{
		ID: domain.NewID(), Name: in.Name, Description: optional(in.Description),
		Kind: sqlcgen.AutomationKind(in.Kind), Enabled: in.Enabled,
		TriggerEvents: emptyIfNil(in.Triggers), Scope: scope,
		Schedule: optional(in.Schedule), Timezone: defaultTZ(in.Timezone),
		NextRunAt: nextRun, Script: in.Script, ScriptHash: sum[:],
		OwnerID: actor.ID, Model: optional(in.Model), ConnectionID: in.ConnectionID,
	})
	if err != nil {
		return Automation{}, fmt.Errorf("create automation: %w", err)
	}
	return s.Get(ctx, actor, row.ID)
}

// Update replaces an automation's definition.
func (s *Service) Update(ctx context.Context, actor domain.Actor, id uuid.UUID, in Input) (Automation, error) {
	existing, err := s.owned(ctx, actor, id)
	if err != nil {
		return Automation{}, err
	}
	if err := in.Validate(); err != nil {
		return Automation{}, err
	}
	if err := s.checkScript(ctx, in.Script); err != nil {
		return Automation{}, err
	}
	if in.Model != existing.Model {
		if err := s.checkModel(ctx, in.Model); err != nil {
			return Automation{}, err
		}
	}
	if (existing.Kind == KindIncoming) != (in.Kind == KindIncoming) {
		return Automation{}, domain.Invalid("an automation stays %s, as it was made: make a new one to run another way", existing.Kind)
	}
	if err := s.listening(ctx, actor, &in, existing.ConnectionID); err != nil {
		return Automation{}, err
	}
	if err := s.scopedPage(ctx, actor, &in); err != nil {
		return Automation{}, err
	}

	scope, err := encodeScope(in.Scope)
	if err != nil {
		return Automation{}, err
	}

	// A changed schedule reschedules from now. Keeping the old next_run_at
	// would mean an automation moved from Monday to Friday still fired on
	// Monday, once, for no reason its owner could see.
	var nextRun *time.Time
	if in.Kind == KindSchedule {
		if existing.Schedule == in.Schedule && existing.Timezone == in.Timezone && existing.NextRunAt != nil {
			nextRun = existing.NextRunAt
		} else {
			at, err := NextRun(in.Schedule, in.Timezone, s.now())
			if err != nil {
				return Automation{}, err
			}
			nextRun = &at
		}
	}

	sum := sha256.Sum256([]byte(in.Script))
	row, err := s.store.UpdateAutomation(ctx, sqlcgen.UpdateAutomationParams{
		ID: id, Kind: sqlcgen.AutomationKind(in.Kind), Name: in.Name, Description: optional(in.Description),
		Enabled: in.Enabled, TriggerEvents: emptyIfNil(in.Triggers), Scope: scope,
		Schedule: optional(in.Schedule), Timezone: defaultTZ(in.Timezone),
		NextRunAt: nextRun, Script: in.Script, ScriptHash: sum[:], Model: optional(in.Model),
		ConnectionID: in.ConnectionID,
	})
	if err != nil {
		return Automation{}, fmt.Errorf("update automation: %w", err)
	}
	return s.Get(ctx, actor, row.ID)
}

func (s *Service) Delete(ctx context.Context, actor domain.Actor, id uuid.UUID) error {
	if _, err := s.owned(ctx, actor, id); err != nil {
		return err
	}
	// Its waiting questions are withdrawn with it: nothing is left to hear
	// their answers (docs/adr/0045).
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.WithdrawQuestionsOfAutomation(ctx, &id); err != nil {
			return err
		}
		return q.DeleteAutomation(ctx, id)
	})
	if err != nil {
		return fmt.Errorf("delete automation: %w", err)
	}
	return nil
}

// ClearState forgets what an automation keeps (docs/adr/0029): one key, or
// with key empty all of it. Its owner only.
func (s *Service) ClearState(ctx context.Context, actor domain.Actor, id uuid.UUID, key string) (Automation, error) {
	if _, err := s.owned(ctx, actor, id); err != nil {
		return Automation{}, err
	}
	var k *string
	if key = strings.TrimSpace(key); key != "" {
		k = &key
	}
	if err := s.store.ClearState(ctx, sqlcgen.ClearStateParams{ID: id, Key: k}); err != nil {
		return Automation{}, fmt.Errorf("clear its state: %w", err)
	}
	// Kept nothing, it carries no one's data into the pages it writes next
	// (docs/adr/0038). One key forgotten, the rest may still.
	if k == nil {
		if err := s.store.ClearCarriedSources(ctx, id); err != nil {
			return Automation{}, fmt.Errorf("clear where its state came from: %w", err)
		}
	}
	return s.Get(ctx, actor, id)
}

// Later is a step that waits, or waited (docs/adr/0031), as its owner sees it.
type Later struct {
	ID         uuid.UUID       `json:"id"`
	Due        time.Time       `json:"due"`
	Key        string          `json:"key,omitempty"`
	Then       json.RawMessage `json:"then,omitempty"`
	Step       int             `json:"step"`
	AskedBy    uuid.UUID       `json:"asked_by_run"`
	Status     string          `json:"status"`
	Run        *uuid.UUID      `json:"run,omitempty"`
	Note       string          `json:"note,omitempty"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
}

// Laters answers what an automation has waiting, soonest first, and what ran
// or was dropped in the last 30 days. Its owner only.
func (s *Service) Laters(ctx context.Context, actor domain.Actor, id uuid.UUID, limit int) ([]Later, error) {
	if _, err := s.owned(ctx, actor, id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > MaxWaiting {
		limit = 100
	}
	rows, err := s.store.LatersFor(ctx, sqlcgen.LatersForParams{AutomationID: id, Limit: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("read what waits: %w", err)
	}
	out := make([]Later, 0, len(rows))
	for _, r := range rows {
		l := Later{ID: r.ID, Due: r.DueAt, Step: int(r.Step), AskedBy: r.AskedByRun, Status: r.Status,
			Run: r.RunID, FinishedAt: r.FinishedAt}
		if r.Key != nil {
			l.Key = *r.Key
		}
		if string(r.ThenValue) != "null" {
			l.Then = r.ThenValue
		}
		if r.Note != nil {
			l.Note = *r.Note
		}
		out = append(out, l)
	}
	return out, nil
}

// CancelLaters cancels one step waiting, or with later nil all of them, and
// answers how many. Its owner only.
func (s *Service) CancelLaters(ctx context.Context, actor domain.Actor, id uuid.UUID, later *uuid.UUID) (int, error) {
	if _, err := s.owned(ctx, actor, id); err != nil {
		return 0, err
	}
	n, err := s.store.CancelLaters(ctx, sqlcgen.CancelLatersParams{AutomationID: id, ID: later})
	if err != nil {
		return 0, fmt.Errorf("cancel what waits: %w", err)
	}
	return int(n), nil
}

// SetEnabled turns an automation on or off without losing its history.
func (s *Service) SetEnabled(ctx context.Context, actor domain.Actor, id uuid.UUID, enabled bool) (Automation, error) {
	existing, err := s.owned(ctx, actor, id)
	if err != nil {
		return Automation{}, err
	}
	// Stored before scripts were checked, or by a version that did not, a
	// script may still not compile. Switching it on is when that matters.
	if enabled {
		if err := s.checkScript(ctx, existing.Script); err != nil {
			return Automation{}, err
		}
	}
	if err := s.store.SetAutomationEnabled(ctx, sqlcgen.SetAutomationEnabledParams{
		ID: id, Enabled: enabled,
	}); err != nil {
		return Automation{}, fmt.Errorf("set enabled: %w", err)
	}
	existing.Enabled = enabled
	if enabled {
		existing.DisabledReason, existing.DisabledAt = "", nil
	}
	return existing, nil
}

func (s *Service) Get(ctx context.Context, actor domain.Actor, id uuid.UUID) (Automation, error) {
	a, err := s.owned(ctx, actor, id)
	if err != nil {
		return Automation{}, err
	}
	list := []Automation{a}
	if err := s.withReports(ctx, list); err != nil {
		return Automation{}, err
	}
	if err := s.withFrom(ctx, a.OwnerID, list); err != nil {
		return Automation{}, err
	}
	if n, err := s.store.WaitingCount(ctx, a.ID); err == nil {
		list[0].Waiting = int(n)
	}
	return list[0], nil
}

// withReports gives each automation that asks a model the last page its
// model wrote.
func (s *Service) withReports(ctx context.Context, list []Automation) error {
	var ids []uuid.UUID
	for _, a := range list {
		if AsksModel(a.Script) {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.store.LatestModelReports(ctx, ids)
	if err != nil {
		return fmt.Errorf("read the latest reports: %w", err)
	}
	byID := map[uuid.UUID]*Report{}
	for _, r := range rows {
		if r.AutomationID == nil {
			continue
		}
		addr := domain.Address{Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug}
		byID[*r.AutomationID] = &Report{DocumentID: r.DocumentID, Address: addr.String(), Title: r.Title, At: r.FinishedAt}
	}
	for i := range list {
		list[i].LatestReport = byID[list[i].ID]
	}
	return nil
}

// List returns the actor's own automations.
//
// Only their own. An automation is a script that reads and writes as its
// owner, so its code says what its owner works on; nobody else, management
// included, reads it.
func (s *Service) List(ctx context.Context, actor domain.Actor, limit int32) ([]Automation, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	owner := actor.ID
	rows, err := s.store.ListAutomations(ctx, sqlcgen.ListAutomationsParams{
		OwnerID: &owner, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list automations: %w", err)
	}
	out := make([]Automation, 0, len(rows))
	for _, r := range rows {
		out = append(out, view(r))
	}
	if err := s.withReports(ctx, out); err != nil {
		return nil, err
	}
	if err := s.withFrom(ctx, owner, out); err != nil {
		return nil, err
	}
	return out, nil
}

// Runs returns an automation's recent executions, newest first.
func (s *Service) Runs(ctx context.Context, actor domain.Actor, id uuid.UUID, limit int32) ([]Run, error) {
	if _, err := s.owned(ctx, actor, id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.store.RecentAutomationRuns(ctx, sqlcgen.RecentAutomationRunsParams{
		AutomationID: id, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	out := make([]Run, 0, len(rows))
	for _, r := range rows {
		out = append(out, viewRun(r))
	}
	return out, s.withDeliveries(ctx, out)
}

// withDeliveries says how each run's posts, emails and asks went: the run's
// record was written when they were queued, and the outbox carries them out
// after.
func (s *Service) withDeliveries(ctx context.Context, runs []Run) error {
	ids := make([]uuid.UUID, 0, len(runs))
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.store.DeliveriesForRuns(ctx, ids)
	if err != nil {
		return fmt.Errorf("read deliveries: %w", err)
	}
	type key struct {
		run   uuid.UUID
		index int
	}
	found := make(map[key]sqlcgen.AutomationDelivery, len(rows))
	for _, d := range rows {
		found[key{d.RunID, int(d.ActionIndex)}] = d
	}
	links, err := s.linksFor(ctx, ids)
	if err != nil {
		return err
	}
	emails, err := s.store.EmailsForRuns(ctx, ids)
	if err != nil {
		return fmt.Errorf("read emails: %w", err)
	}
	sent := make(map[key][]sqlcgen.EmailsForRunsRow)
	for _, e := range emails {
		k := key{e.RunID, int(e.ActionIndex)}
		sent[k] = append(sent[k], e)
	}
	asks, err := s.store.ModelAsksForRuns(ctx, ids)
	if err != nil {
		return fmt.Errorf("read asks: %w", err)
	}
	asked := make(map[key]sqlcgen.ModelAsk, len(asks))
	for _, m := range asks {
		if m.RunID != nil {
			asked[key{*m.RunID, int(m.ActionIndex)}] = m
		}
	}
	for i := range runs {
		for j := range runs[i].Actions {
			k := key{runs[i].ID, j}
			if e, ok := sent[k]; ok {
				runs[i].Actions[j].Delivery = emailed(e)
				continue
			}
			if m, ok := asked[k]; ok {
				runs[i].Actions[j].Delivery = answered(m)
				continue
			}
			d, ok := found[k]
			if !ok {
				continue
			}
			delivery := &Delivery{Status: d.Status, Attempts: d.Attempts, FinishedAt: d.FinishedAt}
			if d.LastError != nil {
				delivery.Error = *d.LastError
			}
			if d.Link != nil {
				delivery.Link = *d.Link
			}
			if d.AnswerStatus != nil {
				delivery.AnswerStatus = *d.AnswerStatus
			}
			if d.Answer != nil {
				delivery.Answer = *d.Answer
			}
			if d.TookMs != nil {
				delivery.TookMS = *d.TookMs
			}
			delivery.NextRun = d.NextRunID
			if d.ThenNote != nil {
				delivery.NextNote = *d.ThenNote
			}
			delivery.Links = links[d.ID]
			if d.DocumentID != nil {
				// What an import made, where it is now.
				if doc, err := s.store.GetDocument(ctx, *d.DocumentID); err == nil && doc.DeletedAt == nil {
					delivery.Page = domain.Address{Space: domain.Space(doc.Space), Path: doc.Path, Slug: doc.Slug}.String()
				}
			}
			if d.ByteSize != nil {
				delivery.Bytes = *d.ByteSize
			}
			runs[i].Actions[j].Delivery = delivery
		}
	}
	return nil
}

// linksFor are the media links the runs' calls carried (docs/adr/0055), by
// call, with how each was used.
func (s *Service) linksFor(ctx context.Context, runs []uuid.UUID) (map[uuid.UUID][]LinkMade, error) {
	rows, err := s.store.MediaLinksForRuns(ctx, runs)
	if err != nil {
		return nil, fmt.Errorf("read media links: %w", err)
	}
	out := map[uuid.UUID][]LinkMade{}
	for _, l := range rows {
		made := LinkMade{Made: l.CreatedAt, Expires: l.ExpiresAt, Uses: l.Uses}
		if l.DocSpace != nil && l.DocSlug != nil {
			made.Page = domain.Address{Space: domain.Space(*l.DocSpace), Path: valueOf(l.DocPath), Slug: *l.DocSlug}.String()
		}
		_ = json.Unmarshal(l.Latest, &made.Latest)
		out[l.DeliveryID] = append(out[l.DeliveryID], made)
	}
	return out, nil
}

// answered is how one ask went: queued while the model is asked, then
// delivered when its answer is written, or failed saying why.
func answered(m sqlcgen.ModelAsk) *Delivery {
	d := &Delivery{Status: connection.StatusQueued, Attempts: m.Attempts, FinishedAt: m.FinishedAt, CostMicros: m.CostMicros}
	switch m.Status {
	case model.StatusDone:
		d.Status, d.Page = connection.StatusDelivered, m.IntoAddress
	case model.StatusFailed:
		d.Status = connection.StatusFailed
	}
	if m.Error != nil && m.Status != model.StatusDone {
		d.Error = *m.Error
	}
	return d
}

// emailed is how one email action went, recipient by recipient: queued while
// any waits, then delivered if every one went, or failed saying how many did
// not and why the first did not.
func emailed(rows []sqlcgen.EmailsForRunsRow) *Delivery {
	d := &Delivery{Status: connection.StatusDelivered}
	failed, why := 0, ""
	for _, r := range rows {
		d.Attempts = max(d.Attempts, r.Attempts)
		if r.FinishedAt != nil && (d.FinishedAt == nil || r.FinishedAt.After(*d.FinishedAt)) {
			d.FinishedAt = r.FinishedAt
		}
		switch r.Status {
		case connection.StatusQueued:
			d.Status = connection.StatusQueued
		case connection.StatusFailed:
			failed++
			if why == "" && r.LastError != nil {
				why = *r.LastError
			}
		}
	}
	switch {
	case d.Status == connection.StatusQueued:
		d.FinishedAt = nil
	case failed == len(rows):
		d.Status, d.Error = connection.StatusFailed, why
	case failed > 0:
		d.Status = connection.StatusFailed
		d.Error = fmt.Sprintf("%d of %d did not go: %s", failed, len(rows), why)
	}
	return d
}

// checkScript refuses a script that cannot run. Unchecked, a syntax error
// came to light on the first event the script met, and its owner heard of it
// five failed runs later.
func (s *Service) checkScript(ctx context.Context, script string) error {
	err := s.runtime.Check(ctx, script, s.limits)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sandbox.ErrTimeout):
		return domain.Invalid("the script ran out of time before it exported its function: " +
			"move the work from its top level into that function")
	case errors.Is(err, sandbox.ErrScriptFailed), errors.Is(err, sandbox.ErrMemory):
		return domain.Invalid("the script cannot run: %s",
			strings.TrimPrefix(err.Error(), sandbox.ErrScriptFailed.Error()+": "))
	default:
		return fmt.Errorf("check script: %w", err)
	}
}

// owned loads an automation the actor is allowed to see and change.
//
// Reported as not-found rather than forbidden when it belongs to someone else,
// for the same reason a document is: the existence of another person's
// automation is not the caller's business.
func (s *Service) owned(ctx context.Context, actor domain.Actor, id uuid.UUID) (Automation, error) {
	row, err := s.store.GetAutomation(ctx, id)
	if store.IsNotFound(err) {
		return Automation{}, domain.DeniedRead("automation")
	}
	if err != nil {
		return Automation{}, fmt.Errorf("load automation: %w", err)
	}
	if row.OwnerID != actor.ID || actor.IsManagement() {
		return Automation{}, domain.DeniedRead("automation")
	}
	return view(row), nil
}

/* --------------------------------------------------------------- mapping -- */

func view(row sqlcgen.Automation) Automation {
	a := Automation{
		ID: row.ID, Name: row.Name, Kind: Kind(row.Kind), Enabled: row.Enabled,
		Triggers: row.TriggerEvents, Timezone: row.Timezone,
		NextRunAt: row.NextRunAt, LastRunAt: row.LastRunAt,
		Script: row.Script, OwnerID: row.OwnerID,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	if row.Description != nil {
		a.Description = *row.Description
	}
	if row.Schedule != nil {
		a.Schedule = *row.Schedule
	}
	if row.DisabledReason != nil && !row.Enabled {
		a.DisabledReason, a.DisabledAt = *row.DisabledReason, row.DisabledAt
	}
	if row.Model != nil {
		a.Model = *row.Model
	}
	a.ConnectionID = row.ConnectionID
	a.State = row.State
	// A scope that will not decode is reported as empty rather than failing the
	// read: it means the automation matches more than intended, which is
	// visible, instead of the automation vanishing from the list, which is not.
	_ = json.Unmarshal(row.Scope, &a.Scope)
	return a
}

func viewRun(row sqlcgen.AutomationRun) Run {
	r := Run{
		ID: row.ID, AutomationID: row.AutomationID, Status: Status(row.Status),
		Reads: row.Reads, CreatedAt: row.CreatedAt,
	}
	if row.DurationMs != nil {
		r.DurationMS = *row.DurationMs
	}
	if row.LimitHit != nil {
		r.LimitHit = *row.LimitHit
	}
	if row.Logs != nil {
		r.Logs = *row.Logs
	}
	if row.Error != nil {
		r.Error = *row.Error
	}
	_ = json.Unmarshal(row.Actions, &r.Actions)
	r.Inputs = row.Inputs
	r.State = row.State
	return r
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func defaultTZ(tz string) string {
	if tz == "" {
		return "UTC"
	}
	return tz
}

func emptyIfNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
