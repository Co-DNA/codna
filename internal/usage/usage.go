// Package usage counts how an instance is used, for whoever runs it: who signs
// in, who uses the web app, which tools agents call and how each call ends,
// and how much is written, by week and by person.
//
// Counts only. Nothing here knows what anyone searched for, read or wrote,
// or which document a call touched: a day's row says a person called search
// eleven times and two were refused. Writing is counted from the revisions,
// which already say who saved a page and when, so it reaches as far back as
// the history does; sign-ins, web use and tool calls are counted from the
// release that began counting them.
package usage

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// How a person used the instance, as stored.
const (
	activitySignIn = "sign_in"
	activityWeb    = "web"
	activityMCP    = "mcp"
)

// How a tool call ended: answered, refused by the tool (not found, not
// allowed, a version conflict -- an answer the agent can act on), or failed
// as a protocol error.
const (
	OK      = "ok"
	Refused = "refused"
	Error   = "error"
)

// UnknownTool is what a call to a tool this server does not have is counted
// under, so a client cannot fill the table with names it made up.
const UnknownTool = "(unknown)"

// MaxWeeks is the longest report: a year.
const MaxWeeks = 52

// Service records and reports. A nil *Service records nothing, so a server
// assembled without it -- a test, a tool -- works the same, uncounted.
type Service struct {
	store *store.Store
	log   *slog.Logger
	now   func() time.Time

	// webSeen is the hour each person was last counted on the web. The web
	// app makes a request for nearly everything it shows, and a write per
	// request would cost more than the count is worth; once an hour per
	// person is what "active" needs.
	mu      sync.Mutex
	webSeen map[uuid.UUID]time.Time
}

func New(st *store.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: st, log: log, now: func() time.Time { return time.Now().UTC() }, webSeen: map[uuid.UUID]time.Time{}}
}

// WithClock sets what "now" is, for tests.
func (s *Service) WithClock(now func() time.Time) *Service {
	s.now = now
	return s
}

// SignedIn counts a session made by a password or the identity provider.
func (s *Service) SignedIn(ctx context.Context, userID uuid.UUID) {
	if s == nil {
		return
	}
	s.record(ctx, userID, activitySignIn, "", "")
}

// UsedWeb counts a person's request to the web app or the REST API, at most
// once an hour per person.
func (s *Service) UsedWeb(ctx context.Context, userID uuid.UUID) {
	if s == nil {
		return
	}
	hour := s.now().Truncate(time.Hour)
	s.mu.Lock()
	if s.webSeen[userID].Equal(hour) {
		s.mu.Unlock()
		return
	}
	s.webSeen[userID] = hour
	s.mu.Unlock()
	s.record(ctx, userID, activityWeb, "", "")
}

// CalledTool counts an agent's tool call and how it ended.
func (s *Service) CalledTool(ctx context.Context, userID uuid.UUID, tool, outcome string) {
	if s == nil {
		return
	}
	s.record(ctx, userID, activityMCP, tool, outcome)
}

// AgentRead notes a page an agent opened, for its agent page (adr/0021): a
// count per page per day, never what it was asked.
func (s *Service) AgentRead(ctx context.Context, agentID, documentID uuid.UUID) {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.RecordAgentRead(ctx, sqlcgen.RecordAgentReadParams{
		AgentID: agentID, DocumentID: documentID, At: s.now(),
	}); err != nil {
		s.log.Warn("could not note an agent's read", "agent", agentID, "error", err)
	}
}

// ViewedAs notes a responsible person viewing as their agent, a count per
// person per hour, so the agent's other responsible people can see it.
func (s *Service) ViewedAs(ctx context.Context, agentID, viewerID uuid.UUID) {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.RecordAgentView(ctx, sqlcgen.RecordAgentViewParams{
		AgentID: agentID, ViewerID: viewerID, At: s.now(),
	}); err != nil {
		s.log.Warn("could not note a view as an agent", "agent", agentID, "error", err)
	}
}

// LastAgentCall is when an agent last called a tool for this person, or nil
// if none has since counting began. It is what tells a person, on the web,
// that the agent they connected is working.
func (s *Service) LastAgentCall(ctx context.Context, userID uuid.UUID) (*time.Time, error) {
	if s == nil {
		return nil, nil
	}
	at, err := s.store.LastAgentCall(ctx, userID)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("last agent call: %w", err)
	}
	return &at, nil
}

// record writes one count. A count that cannot be written is logged and
// dropped: it never fails what was being counted. It is written even when
// the request that caused it has gone, since the call itself happened.
func (s *Service) record(ctx context.Context, userID uuid.UUID, activity, tool, outcome string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.RecordUsage(ctx, sqlcgen.RecordUsageParams{
		At: s.now(), UserID: userID, Activity: activity, Tool: tool, Outcome: outcome,
	}); err != nil {
		s.log.Warn("usage not counted", "activity", activity, "tool", tool, "error", err)
	}
}

// Report is how an instance was used over a number of weeks.
type Report struct {
	// Weeks are calendar weeks, Monday to Sunday in UTC, oldest first and
	// every one present, the current one so far included.
	Weeks []Period
	// Recent is the last seven days, today included: what a summary across
	// several instances shows, since a calendar week is nearly empty on a
	// Monday.
	Recent Period
	People []Person
	// Askers and Answerers are who put and answered the most questions in
	// these weeks.
	Askers, Answerers []QuestionPerson
	// CountedSince is when sign-ins, web use and tool calls began to be
	// counted. Before it they read as none; writing is counted from the
	// history, as far back as it goes. Nil on a database that has never been
	// migrated to counting, which a running server is not.
	CountedSince *time.Time
}

// Period is one stretch of time, a week or the last seven days.
type Period struct {
	Start time.Time
	// People is how many people did anything, and how. A person counts once
	// in each.
	People PeopleCounts
	// SignIns is how many sessions were made.
	SignIns int64
	// Pages is what was written, by space; every space is present.
	Pages map[domain.Space]Pages
	// Tools are the tool calls by tool, most called first.
	Tools []ToolCalls
	// Questions are the questions put to people, and how they ended
	// (docs/adr/0045).
	Questions Questions
}

// Questions are counts of questions put to people in a period: put, and
// ended by how, with the median time to an answer. Never what they said.
type Questions struct {
	Put, Answered, Expired, Withdrawn int64
	// MedianAnswerSeconds is from being put to being answered, nil when
	// none was answered.
	MedianAnswerSeconds *float64
}

// QuestionPerson is someone who put or answered the most questions in the
// report's weeks.
type QuestionPerson struct {
	ID          uuid.UUID
	Email, Name string
	// Agent is an agent account's slug, when it is one.
	Agent string
	// Count is how many they put, or answered; ByAutomations, of those put,
	// how many their automations put.
	Count, ByAutomations int64
	// MedianSeconds is how quickly an answerer answered.
	MedianSeconds *float64
}

type PeopleCounts struct {
	Active int64
	// Writing saved a revision of any kind.
	Writing int64
	// OnWeb signed in to the web app or used it.
	OnWeb int64
	// WithAgents had an agent call a tool.
	WithAgents int64
}

// Pages is what was written in one space.
type Pages struct {
	Created int64
	// Edited is how many pages were changed, each once however often.
	Edited int64
	// Edits is how many times they were saved.
	Edits int64
	// Written is how many pages were created or edited, each once.
	Written int64
}

// ToolCalls is how one tool's calls ended.
type ToolCalls struct {
	Tool    string
	OK      int64
	Refused int64
	Error   int64
}

func (t ToolCalls) Total() int64 { return t.OK + t.Refused + t.Error }

// Person is what one person did over the report's weeks.
type Person struct {
	ID     uuid.UUID
	Email  string
	Name   string
	Active bool
	// LastActiveAt is the last time they were seen doing anything, however
	// long ago; nil if never.
	LastActiveAt *time.Time
	SignIns      int64
	// WebDays is on how many days they signed in to or used the web app.
	WebDays      int64
	PagesCreated int64
	PagesEdited  int64
	Edits        int64
	// PagesWritten is the pages they created or edited, each once.
	PagesWritten int64
	Tools        []ToolCalls
}

// ToolTotal is how many tool calls a person made.
func (p Person) ToolTotal() int64 {
	var n int64
	for _, t := range p.Tools {
		n += t.Total()
	}
	return n
}

// Report reads the last `weeks` calendar weeks, the current one included.
// Management's: it is how the instance is run, and says nothing of what any
// document holds.
func (s *Service) Report(ctx context.Context, actor domain.Actor, weeks int) (Report, error) {
	if !actor.IsManagement() {
		return Report{}, domain.Denied("read how the instance is used",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	if s == nil {
		return Report{}, domain.Invalid("usage is not counted on this server")
	}
	if weeks < 1 || weeks > MaxWeeks {
		return Report{}, domain.Invalid("weeks must be between 1 and %d", MaxWeeks)
	}

	now := s.now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	monday := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	first := monday.AddDate(0, 0, -7*(weeks-1))

	var out Report
	periods, err := s.periods(ctx, first, weeks)
	if err != nil {
		return out, err
	}
	out.Weeks = periods
	recent, err := s.periods(ctx, today.AddDate(0, 0, -6), 1)
	if err != nil {
		return out, err
	}
	out.Recent = recent[0]

	if out.People, err = s.people(ctx, first); err != nil {
		return out, err
	}

	if out.Askers, out.Answerers, err = s.questionPeople(ctx, first); err != nil {
		return out, err
	}

	if raw, err := s.store.GetSetting(ctx, "usage_counted_since"); err == nil {
		if at, perr := time.Parse(time.RFC3339, raw); perr == nil {
			out.CountedSince = &at
		}
	} else if !store.IsNotFound(err) {
		return out, fmt.Errorf("read when counting began: %w", err)
	}
	return out, nil
}

// periods is n stretches of seven days from origin.
func (s *Service) periods(ctx context.Context, origin time.Time, n int) ([]Period, error) {
	out := make([]Period, n)
	for i := range out {
		out[i] = Period{Start: origin.AddDate(0, 0, 7*i), Pages: map[domain.Space]Pages{}}
		for _, space := range []domain.Space{domain.SpaceRaw, domain.SpaceWiki, domain.SpaceOutput} {
			out[i].Pages[space] = Pages{}
		}
	}
	at := func(bucket int32) *Period {
		if bucket < 0 || int(bucket) >= n {
			return nil // a row dated in the future: a clock that moved
		}
		return &out[bucket]
	}
	day := pgtype.Date{Time: origin, Valid: true}

	people, err := s.store.UsagePeople(ctx, day)
	if err != nil {
		return nil, fmt.Errorf("count people: %w", err)
	}
	for _, r := range people {
		if p := at(r.Bucket); p != nil {
			p.People = PeopleCounts{Active: r.Active, Writing: r.Writing, OnWeb: r.OnWeb, WithAgents: r.WithAgents}
		}
	}

	pages, err := s.store.UsagePages(ctx, day)
	if err != nil {
		return nil, fmt.Errorf("count pages: %w", err)
	}
	for _, r := range pages {
		if p := at(r.Bucket); p != nil {
			p.Pages[domain.Space(r.Space)] = Pages{Created: r.Created, Edited: r.Edited, Edits: r.Edits, Written: r.Written}
		}
	}

	counts, err := s.store.UsageCounts(ctx, day)
	if err != nil {
		return nil, fmt.Errorf("count activity: %w", err)
	}
	tools := make([]map[string]*ToolCalls, n)
	for _, r := range counts {
		p := at(r.Bucket)
		if p == nil {
			continue
		}
		switch r.Activity {
		case activitySignIn:
			p.SignIns += r.Total
		case activityMCP:
			if tools[r.Bucket] == nil {
				tools[r.Bucket] = map[string]*ToolCalls{}
			}
			add(tools[r.Bucket], r.Tool, r.Outcome, r.Total)
		}
	}
	for i := range out {
		out[i].Tools = sorted(tools[i])
	}

	put, err := s.store.UsageQuestionsPut(ctx, day)
	if err != nil {
		return nil, fmt.Errorf("count questions: %w", err)
	}
	for _, r := range put {
		if p := at(r.Bucket); p != nil {
			p.Questions.Put = r.Put
		}
	}
	ended, err := s.store.UsageQuestionsEnded(ctx, day)
	if err != nil {
		return nil, fmt.Errorf("count questions that ended: %w", err)
	}
	for _, r := range ended {
		p := at(r.Bucket)
		if p == nil {
			continue
		}
		switch r.Status {
		case "answered":
			median := r.MedianSeconds
			p.Questions.Answered, p.Questions.MedianAnswerSeconds = r.Ended, &median
		case "expired":
			p.Questions.Expired = r.Ended
		case "withdrawn":
			p.Questions.Withdrawn = r.Ended
		}
	}
	return out, nil
}

// questionPeople is who put, and who answered, the most questions since
// origin.
func (s *Service) questionPeople(ctx context.Context, origin time.Time) (askers, answerers []QuestionPerson, err error) {
	day := pgtype.Date{Time: origin, Valid: true}
	asked, err := s.store.UsageQuestionAskers(ctx, day)
	if err != nil {
		return nil, nil, fmt.Errorf("count who asked: %w", err)
	}
	askers = make([]QuestionPerson, 0, len(asked))
	for _, r := range asked {
		askers = append(askers, QuestionPerson{ID: r.ID, Email: r.Email, Name: r.Name, Agent: r.Agent, Count: r.Put, ByAutomations: r.ByAutomations})
	}
	answered, err := s.store.UsageQuestionAnswerers(ctx, day)
	if err != nil {
		return nil, nil, fmt.Errorf("count who answered: %w", err)
	}
	answerers = make([]QuestionPerson, 0, len(answered))
	for _, r := range answered {
		median := r.MedianSeconds
		answerers = append(answerers, QuestionPerson{ID: r.ID, Email: r.Email, Name: r.Name, Count: r.Answered, MedianSeconds: &median})
	}
	return askers, answerers, nil
}

func (s *Service) people(ctx context.Context, origin time.Time) ([]Person, error) {
	day := pgtype.Date{Time: origin, Valid: true}
	rows, err := s.store.UsageByPerson(ctx, day)
	if err != nil {
		return nil, fmt.Errorf("count by person: %w", err)
	}
	seen, err := s.store.UsageLastActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("read when people were last active: %w", err)
	}
	last := make(map[uuid.UUID]time.Time, len(seen))
	for _, r := range seen {
		last[r.UserID] = r.LastActiveAt
	}
	calls, err := s.store.UsageToolsByPerson(ctx, day)
	if err != nil {
		return nil, fmt.Errorf("count tool calls by person: %w", err)
	}
	tools := map[uuid.UUID]map[string]*ToolCalls{}
	for _, r := range calls {
		if tools[r.UserID] == nil {
			tools[r.UserID] = map[string]*ToolCalls{}
		}
		add(tools[r.UserID], r.Tool, r.Outcome, r.Calls)
	}

	out := make([]Person, 0, len(rows))
	for _, r := range rows {
		p := Person{
			ID: r.ID, Email: r.Email, Name: r.Name, Active: r.IsActive,
			SignIns: r.SignIns, WebDays: r.WebDays,
			PagesCreated: r.PagesCreated, PagesEdited: r.PagesEdited, Edits: r.Edits, PagesWritten: r.PagesWritten,
			Tools: sorted(tools[r.ID]),
		}
		if at, ok := last[r.ID]; ok {
			p.LastActiveAt = &at
		}
		out = append(out, p)
	}
	// The most recently active first; the never-seen last, by name as the
	// query gave them.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].LastActiveAt, out[j].LastActiveAt
		if a == nil || b == nil {
			return a != nil && b == nil
		}
		return a.After(*b)
	})
	return out, nil
}

func add(into map[string]*ToolCalls, tool, outcome string, n int64) {
	t := into[tool]
	if t == nil {
		t = &ToolCalls{Tool: tool}
		into[tool] = t
	}
	switch outcome {
	case OK:
		t.OK += n
	case Refused:
		t.Refused += n
	default:
		t.Error += n
	}
}

// sorted is the most called first, then by name.
func sorted(m map[string]*ToolCalls) []ToolCalls {
	out := make([]ToolCalls, 0, len(m))
	for _, t := range m {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := out[i].Total(), out[j].Total(); a != b {
			return a > b
		}
		return out[i].Tool < out[j].Tool
	})
	return out
}
