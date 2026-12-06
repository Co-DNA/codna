// Package check is a wiki page's check (docs/adr/0056): a person who can edit
// a page marks it checked until a date, or with no end; anyone who can read
// it, their AI tools, agent accounts and scripts mark it outdated, with a
// reason. CoDNA keeps who made each mark and on which version, says where the
// page stands wherever it is read, and tells its owner and whoever last
// checked it when the check runs out or the page is marked outdated.
//
// A page's marks are rows, added and never changed. Where it stands is read
// from them by seq: its base is its latest checked or unchecked mark, and its
// latest outdated mark after the base is a flag on top of it, unless a cleared
// mark came after that. Stand says it in Go; codna_check_state says it in SQL,
// for filters and the hourly run.
package check

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// State is where a page stands.
type State string

const (
	// Checked: a person said it is current, and the date they gave has not
	// passed.
	Checked State = "checked"
	// Expired: it was checked, and the date has passed.
	Expired State = "expired"
	// Outdated: someone said it is wrong or out of date, and why, and nobody
	// has checked it since.
	Outdated State = "outdated"
	// Unchecked: nobody has checked it, or the check was taken off.
	Unchecked State = "unchecked"
)

// Valid says s is one of the four states.
func (s State) Valid() bool {
	switch s {
	case Checked, Expired, Outdated, Unchecked:
		return true
	}
	return false
}

// The marks a row holds. Unchecked takes a check off; Cleared takes an
// outdated mark off, back to the page's base.
const (
	markChecked   = "checked"
	markUnchecked = "unchecked"
	markOutdated  = "outdated"
	markCleared   = "cleared"
)

// EventChecked is the outbox event a page's check changing appends, the
// hourly run's included: what an automation on document.checked hears.
const EventChecked = "document.checked"

// Notifications a check raises.
const (
	NotifyOutdated = "check.outdated"
	NotifyExpired  = "check.expired"
)

// Limits.
const (
	// MaxReasonBytes is the most an outdated mark's reason holds.
	MaxReasonBytes = 2 << 10
	// MaxAhead is how far ahead a check may run: two years and a day.
	MaxAhead = 731 * 24 * time.Hour
	// DefaultFor is how long a check runs when no date is given.
	DefaultFor = 90 * 24 * time.Hour
	// MaxPerHour is how many marks one account may make in an hour. An
	// agent reads faster than anyone checks.
	MaxPerHour = 120
	// historyKept is the most marks a page's history lists.
	historyKept = 200
	// sweepBatch is the most checks one hourly run handles.
	sweepBatch = 500
)

// Person is who made a mark.
type Person struct {
	ID    *uuid.UUID `json:"id,omitempty"`
	Name  string     `json:"name,omitempty"`
	Email string     `json:"email,omitempty"`
	// Agent is the agent's slug, when an agent account made it.
	Agent string `json:"agent,omitempty"`
	// Automation is the automation's name, when its script made it; the
	// person is its owner.
	Automation string `json:"automation,omitempty"`
}

// String names them as a reader reads it.
func (p Person) String() string {
	who := p.Name
	switch {
	case p.Agent != "":
		who = "agent:" + p.Agent
	case who == "" && p.Email != "":
		who = p.Email
	case who == "":
		who = "someone no longer here"
	}
	if p.Automation != "" {
		return who + "'s automation " + p.Automation
	}
	return who
}

// header names them as get_document's header does: a person with their
// email, as the owner line has it.
func (p Person) header() string {
	if p.Agent == "" && p.Name != "" && p.Email != "" && p.Automation == "" {
		return fmt.Sprintf("%s <%s>", p.Name, p.Email)
	}
	if p.Agent == "" && p.Name == "" && p.Email != "" && p.Automation == "" {
		return p.Email
	}
	return p.String()
}

// Mark is one mark on a page.
type Mark struct {
	ID uuid.UUID `json:"id"`
	// Kind is checked, unchecked, outdated or cleared.
	Kind string `json:"kind"`
	By   Person `json:"by"`
	// Via is how it was made, as a version records it (docs/adr/0033):
	// "web", "mcp:Claude", "automation:weekly-review".
	Via string `json:"via,omitempty"`
	// Version is the page's version when it was made.
	Version int32 `json:"version"`
	// Until is when a check runs out; nil for no end, and for other marks.
	Until *time.Time `json:"until,omitempty"`
	// UntilZone is the IANA time zone of whoever made the check, which the
	// day it runs to is said in (Asia/Tbilisi); empty for UTC.
	UntilZone string    `json:"until_zone,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	At        time.Time `json:"at"`

	seq          int64
	automationID *uuid.UUID
}

// Check is where a page stands.
type Check struct {
	State State
	// Base is the check standing: the checked mark when State is Checked or
	// Expired, and under an outdated mark when it is Outdated. Nil when the
	// page was never checked, or the check was taken off.
	Base *Mark
	// Flag is the outdated mark, when State is Outdated.
	Flag *Mark
}

// Stand says where a page stands at a time from its marks, oldest first:
// all of them, or its latest base and those after it.
func Stand(marks []Mark, at time.Time) Check {
	var base, flag *Mark
	for i := range marks {
		m := &marks[i]
		switch m.Kind {
		case markChecked, markUnchecked:
			base, flag = m, nil
		case markOutdated:
			flag = m
		case markCleared:
			flag = nil
		}
	}
	c := Check{State: Unchecked, Flag: flag}
	if base != nil && base.Kind == markChecked {
		c.Base = base
		c.State = Checked
		if base.Until != nil && !base.Until.After(at) {
			c.State = Expired
		}
	}
	if flag != nil {
		c.State = Outdated
	}
	return c
}

// Line is the check as get_document's header says it, or "" for an
// unchecked page. version is the page's version now.
func Line(c Check, version int32) string {
	switch c.State {
	case Checked:
		return "check: checked by " + c.Base.describe(version) + "\n"
	case Expired:
		return fmt.Sprintf("check: expired %s; checked by %s\n", c.Base.UntilDay(), c.Base.describe(version))
	case Outdated:
		return fmt.Sprintf("check: outdated by %s, %s: %s\n", c.Flag.By.header(), day(c.Flag.At), oneLine(c.Flag.Reason, 300))
	}
	return ""
}

func (m *Mark) describe(version int32) string {
	var b strings.Builder
	b.WriteString(m.By.header())
	if m.Via != "" && m.Via != domain.ViaWeb {
		b.WriteString(" via " + m.Via)
	}
	b.WriteString(", " + day(m.At))
	if m.Kind == markChecked {
		if m.Until == nil {
			b.WriteString(", with no end")
		} else {
			b.WriteString(", until " + m.UntilDay())
		}
	}
	fmt.Fprintf(&b, ", at version %d", m.Version)
	if version != m.Version {
		fmt.Fprintf(&b, " (now %d)", version)
	}
	return b.String()
}

// ChangedSince says the page has a newer version than the one it was
// checked at.
func (c Check) ChangedSince(version int32) bool {
	return c.Base != nil && c.Base.Version != version
}

func day(t time.Time) string { return t.UTC().Format("2006-01-02") }

// UntilDay is the day a check runs to (2027-05-31), in the zone of whoever
// made it, so it is the day they gave wherever it is read; "" for no end.
func (m *Mark) UntilDay() string {
	if m.Until == nil {
		return ""
	}
	return m.UntilInZone().Format("2006-01-02")
}

// UntilInZone is when a check runs out, in the zone of whoever made it:
// 2027-05-31T23:59:59+04:00 for a check until 31 May made in Tbilisi. The
// zero time for no end.
func (m *Mark) UntilInZone() time.Time {
	if m.Until == nil {
		return time.Time{}
	}
	return m.Until.In(zoneOf(m.UntilZone))
}

// zoneOf is a check's zone by name: UTC for none, or for a name this
// server no longer knows.
func zoneOf(name string) *time.Location {
	if name == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// Zone reads the IANA time zone a check's date is a day in, as a browser
// names it (Asia/Tbilisi): "" for UTC. A zone is for checking a page.
func Zone(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil || len(name) > 100 || name == "Local" {
		return nil, domain.Invalid("time_zone is an IANA time zone, such as Asia/Tbilisi; not %q", name)
	}
	return loc, nil
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Service records marks and says where pages stand.
type Service struct {
	store *store.Store
	docs  *document.Service
	now   func() time.Time
	log   *slog.Logger
}

// Option configures a Service.
type Option func(*Service)

// WithClock replaces the clock, for tests.
func WithClock(f func() time.Time) Option { return func(s *Service) { s.now = f } }

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) Option { return func(s *Service) { s.log = l } }

func New(st *store.Store, docs *document.Service, opts ...Option) *Service {
	s := &Service{store: st, docs: docs, now: time.Now, log: slog.Default()}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Of is where a page the reader has opened stands.
func (s *Service) Of(ctx context.Context, doc document.Document) (Check, error) {
	all, err := s.OfMany(ctx, []uuid.UUID{doc.ID})
	if err != nil {
		return Check{}, err
	}
	return all[doc.ID], nil
}

// OfMany is where pages stand, by id: one query for a list. A page with no
// marks is Unchecked. The pages must be ones the reader has opened or
// listed: this checks no permission.
func (s *Service) OfMany(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Check, error) {
	out := make(map[uuid.UUID]Check, len(ids))
	for _, id := range ids {
		out[id] = Check{State: Unchecked}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.store.CurrentDocumentChecks(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read checks: %w", err)
	}
	byDoc := map[uuid.UUID][]Mark{}
	for _, r := range rows {
		byDoc[r.DocumentID] = append(byDoc[r.DocumentID], markOf(sqlcgen.DocumentCheckHistoryRow(r)))
	}
	at := s.now()
	for id, marks := range byDoc {
		out[id] = Stand(marks, at)
	}
	return out, nil
}

// History is a page's check and its marks, newest first, for someone who
// can read it.
func (s *Service) History(ctx context.Context, actor domain.Actor, ref string) (Check, []Mark, document.Document, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return Check{}, nil, document.Document{}, err
	}
	rows, err := s.store.DocumentCheckHistory(ctx, sqlcgen.DocumentCheckHistoryParams{DocumentID: doc.ID, RowLimit: historyKept})
	if err != nil {
		return Check{}, nil, document.Document{}, fmt.Errorf("read the marks: %w", err)
	}
	marks := make([]Mark, len(rows))
	for i, r := range rows {
		marks[i] = markOf(r)
	}
	c, err := s.Of(ctx, doc)
	if err != nil {
		return Check{}, nil, document.Document{}, err
	}
	return c, marks, doc, nil
}

// Input is a mark to make.
type Input struct {
	// State is checked, outdated, or unchecked to take the page's latest
	// mark off: an outdated mark, back to how it was, or else its check.
	State State
	// Until is when a check runs out: a date (2027-02-26), a number of days
	// ahead ("90d"), or "none" for no end. Empty is 90 days. Only for
	// checked.
	Until string
	// TimeZone is the IANA zone of the person checking (Asia/Tbilisi): a
	// date in Until runs to the end of that day there, and the day is said
	// in it. Empty is UTC. Only for checked.
	TimeZone string
	// Reason is what is wrong, and where. Only for outdated, and needed.
	Reason string
	// Automation is the automation whose script makes the mark, as its
	// owner, the actor (docs/adr/0035). Only for outdated and for taking
	// its own outdated mark off.
	Automation *Automation
}

// Automation names an automation making a mark.
type Automation struct {
	ID   uuid.UUID
	Name string
}

// Mark makes a mark on a page, and says where the page stands after it.
func (s *Service) Mark(ctx context.Context, actor domain.Actor, ref string, in Input) (Check, document.Document, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return Check{}, document.Document{}, err
	}
	if err := mayMark(actor, doc); err != nil {
		return Check{}, document.Document{}, err
	}
	before, err := s.Of(ctx, doc)
	if err != nil {
		return Check{}, document.Document{}, err
	}
	now := s.now()
	row := sqlcgen.AddDocumentCheckParams{
		ID: domain.NewID(), DocumentID: doc.ID, ByUserID: &actor.ID,
		Via: domain.ViaPtr(ctx, actor), Version: doc.Version,
	}
	if in.Automation != nil {
		row.ByAutomationID = &in.Automation.ID
		via := domain.ViaAutomationNamed(in.Automation.Name)
		row.Via = &via
	}
	switch in.State {
	case Checked:
		if in.Automation != nil || actor.WritesAsAgent() {
			return Check{}, document.Document{}, domain.Denied("check "+doc.Address.String(), domain.Decision{
				Reason: "a check means a person looked: agent accounts, unattended runs and scripts may mark a page outdated, never checked"})
		}
		if !doc.Access.CanWrite {
			return Check{}, document.Document{}, domain.Denied("check "+doc.Address.String(), domain.Decision{
				Reason: domain.Reason("only those who can edit " + doc.Address.String() + " may check it; anyone who can read it may mark it outdated")})
		}
		zone, err := Zone(in.TimeZone)
		if err != nil {
			return Check{}, document.Document{}, err
		}
		until, err := ParseUntil(in.Until, now, zone)
		if err != nil {
			return Check{}, document.Document{}, err
		}
		if strings.TrimSpace(in.Reason) != "" {
			return Check{}, document.Document{}, domain.Invalid("a check takes no reason; a reason is for marking a page outdated")
		}
		row.State, row.Until = markChecked, until
		if until != nil && zone != time.UTC {
			name := zone.String()
			row.UntilZone = &name
		}
	case Outdated:
		if in.Until != "" || strings.TrimSpace(in.TimeZone) != "" {
			return Check{}, document.Document{}, domain.Invalid("until and time_zone are for checking a page; marking it outdated lasts until someone checks it again")
		}
		reason, err := checkReason(in.Reason)
		if err != nil {
			return Check{}, document.Document{}, err
		}
		row.State, row.Reason = markOutdated, &reason
	case Unchecked:
		if in.Until != "" || strings.TrimSpace(in.TimeZone) != "" || strings.TrimSpace(in.Reason) != "" {
			return Check{}, document.Document{}, domain.Invalid("taking a mark off takes neither until, time_zone nor a reason")
		}
		switch before.State {
		case Outdated:
			if !mayClear(actor, doc, before.Flag, in.Automation) {
				return Check{}, document.Document{}, domain.Denied("take the outdated mark off "+doc.Address.String(), domain.Decision{
					Reason: domain.Reason("only whoever marked it and those who can edit " + doc.Address.String() + " may")})
			}
			row.State = markCleared
		case Checked, Expired:
			if in.Automation != nil || actor.WritesAsAgent() || !doc.Access.CanWrite {
				return Check{}, document.Document{}, domain.Denied("take the check off "+doc.Address.String(), domain.Decision{
					Reason: domain.Reason("only people who can edit " + doc.Address.String() + " may")})
			}
			row.State = markUnchecked
		default:
			return Check{}, document.Document{}, domain.Invalid("%s is not checked or marked outdated: there is no mark to take off", doc.Address)
		}
	default:
		return Check{}, document.Document{}, domain.Invalid("state is checked, outdated, or unchecked to take a mark off; not %q", in.State)
	}
	if err := s.withinRate(ctx, actor); err != nil {
		return Check{}, document.Document{}, err
	}

	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		added, err := q.AddDocumentCheck(ctx, row)
		if err != nil {
			return err
		}
		mark := markOf(historyRow(added, actor, in.Automation))
		after := before.with(mark, now)
		if mark.Kind == markOutdated {
			if err := s.tell(ctx, q, NotifyOutdated, doc.ID, doc.Address.String(), doc.Title, doc.CreatedBy, before.Base, &actor.ID, mark); err != nil {
				return err
			}
		}
		return appendEvent(ctx, q, doc.ID, &actor.ID, before.State, after, mark)
	})
	if err != nil {
		return Check{}, document.Document{}, fmt.Errorf("mark %s: %w", doc.Address, err)
	}
	after, err := s.Of(ctx, doc)
	return after, doc, err
}

// with is where a page stands once mark is added: what Stand would say of
// its marks with this one last.
func (c Check) with(mark Mark, at time.Time) Check {
	var marks []Mark
	if c.Base != nil {
		marks = append(marks, *c.Base)
	}
	if c.Flag != nil {
		marks = append(marks, *c.Flag)
	}
	return Stand(append(marks, mark), at)
}

func mayMark(actor domain.Actor, doc document.Document) error {
	switch {
	case actor.IsManagement():
		return domain.Denied("mark a page's check", domain.Decision{Reason: domain.ReasonManagement})
	case actor.ViewedBy != uuid.Nil:
		return domain.Denied("mark a page's check", domain.Decision{Reason: "seeing a page as an agent sees it is only reading"})
	case doc.Address.Space != domain.SpaceWiki:
		return domain.Invalid("%s is not in the wiki: only wiki pages are checked. Raw is evidence, and output is made for a task", doc.Address)
	}
	return nil
}

// mayClear says actor may take flag off: an editor who is a person, or
// whoever made it (a script, by its automation).
func mayClear(actor domain.Actor, doc document.Document, flag *Mark, auto *Automation) bool {
	if flag == nil {
		return false
	}
	if auto != nil {
		return flag.automationID != nil && *flag.automationID == auto.ID
	}
	if flag.automationID == nil && flag.By.ID != nil && *flag.By.ID == actor.ID {
		return true
	}
	return doc.Access.CanWrite && !actor.WritesAsAgent()
}

// ParseUntil reads when a check runs out: "" for 90 days, "none" (or "no
// end") for no end, a number of days ahead ("90d", "90"), or a date
// (2027-02-26), which the check runs to the end of in zone: the person's
// own, so that a check until 31 May lasts all of their 31 May. It must be at
// least a day and at most two years ahead.
func ParseUntil(s string, now time.Time, zone *time.Location) (*time.Time, error) {
	if zone == nil {
		zone = time.UTC
	}
	s = strings.ToLower(strings.TrimSpace(s))
	var until time.Time
	switch {
	case s == "":
		until = now.Add(DefaultFor)
	case s == "none" || s == "no end" || s == "never":
		return nil, nil
	case strings.TrimSuffix(strings.TrimSuffix(s, " days"), "d") != s || isDigits(s):
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, " days"), "d")))
		if err != nil || n <= 0 {
			return nil, domain.Invalid("until is a date (2027-02-26), a number of days (90d), or none; not %q", s)
		}
		until = now.Add(time.Duration(n) * 24 * time.Hour)
	default:
		t, err := time.Parse(time.RFC3339, strings.ToUpper(s))
		if err != nil {
			d, derr := time.ParseInLocation("2006-01-02", s, zone)
			if derr != nil {
				return nil, domain.Invalid("until is a date (2027-02-26), a number of days (90d), or none; not %q", s)
			}
			// The last second of that day there, a day being 23 or 25 hours
			// when the clocks change in it.
			t = d.AddDate(0, 0, 1).Add(-time.Second)
		}
		until = t
	}
	until = until.UTC().Truncate(time.Second)
	switch {
	case until.Before(now.Add(23 * time.Hour)):
		return nil, domain.Invalid("a check runs for at least a day: until must be after %s", now.In(zone).Format("2006-01-02"))
	case until.After(now.Add(MaxAhead)):
		return nil, domain.Invalid("a check runs for at most two years: until must be before %s", now.Add(MaxAhead).In(zone).Format("2006-01-02"))
	}
	return &until, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func checkReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case reason == "":
		return "", domain.Invalid("say why the page is outdated: what is wrong, and where")
	case len(reason) > MaxReasonBytes:
		return "", domain.Invalid("a reason takes at most %d bytes: say what is wrong, and leave the rest for a comment", MaxReasonBytes)
	case !utf8.ValidString(reason):
		return "", domain.Invalid("the reason is not valid text")
	}
	return reason, nil
}

func (s *Service) withinRate(ctx context.Context, actor domain.Actor) error {
	n, err := s.store.CountDocumentChecksSince(ctx, sqlcgen.CountDocumentChecksSinceParams{
		ByUserID: &actor.ID, Since: s.now().Add(-time.Hour),
	})
	if err != nil {
		return fmt.Errorf("count marks: %w", err)
	}
	if n >= MaxPerHour {
		return domain.Conflict("%d marks in the last hour is the most there can be: wait a while", n)
	}
	return nil
}

// Sweep handles the checks that ran out by at and have not been told: each
// page's owner and whoever last checked it are told, and automations on
// document.checked hear of it. Each check is handled once. It reports how
// many it handled.
func (s *Service) Sweep(ctx context.Context, at time.Time) (int, error) {
	due, err := s.store.DueDocumentChecks(ctx, sqlcgen.DueDocumentChecksParams{At: at, RowLimit: sweepBatch})
	if err != nil {
		return 0, fmt.Errorf("find checks that ran out: %w", err)
	}
	handled := 0
	for _, d := range due {
		row, err := s.store.GetDocument(ctx, d.DocumentID)
		if err != nil {
			if store.IsNotFound(err) {
				continue
			}
			return handled, fmt.Errorf("load %s: %w", d.DocumentID, err)
		}
		all, err := s.OfMany(ctx, []uuid.UUID{d.DocumentID})
		if err != nil {
			return handled, err
		}
		now := all[d.DocumentID]
		addr := domain.Address{Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug}
		err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
			n, err := q.ClaimExpiredDocumentCheck(ctx, d.ID)
			if err != nil || n == 0 {
				return err
			}
			handled++
			// Marked outdated meanwhile: its people were told then, and
			// nothing a reader sees changes now.
			if now.State != Expired || now.Base == nil || now.Base.ID != d.ID {
				return nil
			}
			if err := s.tell(ctx, q, NotifyExpired, row.ID, addr.String(), row.Title, row.CreatedBy, now.Base, nil, *now.Base); err != nil {
				return err
			}
			return appendEvent(ctx, q, row.ID, nil, Checked, now, Mark{Kind: "expired", Version: row.Version, At: at})
		})
		if err != nil {
			return handled, fmt.Errorf("tell of %s: %w", addr, err)
		}
	}
	return handled, nil
}

// tell puts a notice in the inboxes of a page's owner and whoever made its
// check, if each is an active person and not the one who made the mark.
func (s *Service) tell(ctx context.Context, q *sqlcgen.Queries, kind string, docID uuid.UUID, address, title string,
	owner uuid.UUID, base *Mark, actor *uuid.UUID, mark Mark) error {
	to := []uuid.UUID{owner}
	if base != nil && base.By.ID != nil && base.By.Agent == "" {
		to = append(to, *base.By.ID)
	}
	payload := map[string]any{
		"document": map[string]any{"id": docID.String(), "address": address, "title": title},
	}
	switch kind {
	case NotifyOutdated:
		payload["by_name"] = mark.By.String()
		payload["reason"] = oneLine(mark.Reason, 280)
	case NotifyExpired:
		payload["checked_by_name"] = mark.By.String()
		payload["checked_at"] = mark.At.UTC().Format(time.RFC3339)
		if mark.Until != nil {
			payload["until"] = mark.Until.UTC().Format(time.RFC3339)
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	told := map[uuid.UUID]bool{}
	if actor != nil {
		told[*actor] = true
	}
	for _, id := range to {
		if told[id] {
			continue
		}
		told[id] = true
		u, err := q.GetUser(ctx, id)
		if err != nil {
			if store.IsNotFound(err) {
				continue
			}
			return err
		}
		if u.Kind != string(domain.KindPerson) || !u.IsActive {
			continue
		}
		if _, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: id, Type: kind, SubjectType: "document", SubjectID: &docID, Payload: raw,
		}); err != nil {
			return err
		}
	}
	return nil
}

// appendEvent records that a page's check changed, for automations on
// document.checked and for the search index.
func appendEvent(ctx context.Context, q *sqlcgen.Queries, docID uuid.UUID, actor *uuid.UUID, was State, now Check, mark Mark) error {
	payload, err := json.Marshal(map[string]any{"check": EventView(now, was, mark)})
	if err != nil {
		return err
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventChecked, SubjectType: "document", SubjectID: &docID,
		DocumentID: &docID, ActorID: actor, Payload: payload,
	})
	return err
}

// EventView is what a document.checked run hears as event.check: where the
// page stands now and stood before, and the mark that moved it ("expired"
// when the hourly run found its check had run out).
func EventView(now Check, was State, mark Mark) map[string]any {
	out := ScriptView(now)
	out["was"] = string(was)
	m := map[string]any{"kind": mark.Kind, "version": mark.Version, "at": mark.At.UTC().Format(time.RFC3339)}
	if mark.By.ID != nil {
		m["by"] = personView(mark.By)
	}
	if mark.Via != "" {
		m["via"] = mark.Via
	}
	if mark.Reason != "" {
		m["reason"] = mark.Reason
	}
	if mark.Until != nil {
		m["until"] = mark.Until.UTC().Format(time.RFC3339)
	}
	if mark.UntilZone != "" {
		m["until_zone"] = mark.UntilZone
	}
	out["mark"] = m
	return out
}

// ScriptView is a page's check as a script reads it, on doc.check and in
// event.check: its state, and the check and outdated mark behind it.
func ScriptView(c Check) map[string]any {
	out := map[string]any{"state": string(c.State)}
	if c.Base != nil {
		b := map[string]any{
			"by": personView(c.Base.By), "at": c.Base.At.UTC().Format(time.RFC3339), "version": c.Base.Version,
		}
		if c.Base.Until != nil {
			b["until"] = c.Base.Until.UTC().Format(time.RFC3339)
		} else {
			b["until"] = nil
		}
		if c.Base.UntilZone != "" {
			b["until_zone"] = c.Base.UntilZone
		}
		out["checked"] = b
	}
	if c.Flag != nil {
		out["outdated"] = map[string]any{
			"by": personView(c.Flag.By), "at": c.Flag.At.UTC().Format(time.RFC3339),
			"version": c.Flag.Version, "reason": c.Flag.Reason,
		}
	}
	return out
}

func personView(p Person) map[string]any {
	out := map[string]any{"name": p.Name, "email": p.Email}
	if p.ID != nil {
		out["id"] = p.ID.String()
	}
	if p.Agent != "" {
		out["agent"] = p.Agent
	}
	if p.Automation != "" {
		out["automation"] = p.Automation
	}
	return out
}

func markOf(r sqlcgen.DocumentCheckHistoryRow) Mark {
	m := Mark{
		ID: r.ID, Kind: r.State, Version: r.Version, Until: r.Until, At: r.CreatedAt,
		seq: r.Seq, automationID: r.ByAutomationID,
		By: Person{ID: r.ByUserID, Name: r.ByName, Email: r.ByEmail, Agent: r.ByAgent, Automation: r.ByAutomation},
	}
	if r.Via != nil {
		m.Via = *r.Via
	}
	if r.UntilZone != nil {
		m.UntilZone = *r.UntilZone
	}
	if r.Reason != nil {
		m.Reason = *r.Reason
	}
	return m
}

// historyRow is a mark just added, named as a read of it would name it.
func historyRow(c sqlcgen.DocumentCheck, actor domain.Actor, auto *Automation) sqlcgen.DocumentCheckHistoryRow {
	r := sqlcgen.DocumentCheckHistoryRow{
		ID: c.ID, Seq: c.Seq, DocumentID: c.DocumentID, State: c.State, ByUserID: c.ByUserID,
		ByAutomationID: c.ByAutomationID, Via: c.Via, Version: c.Version, Until: c.Until, UntilZone: c.UntilZone,
		Reason: c.Reason, CreatedAt: c.CreatedAt, ByName: actor.Name, ByEmail: actor.Email,
	}
	if auto != nil {
		r.ByAutomation = auto.Name
	}
	return r
}
