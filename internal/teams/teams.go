// Package teams fetches Microsoft Teams meeting recordings into raw, for the
// people who organised them (docs/adr/0041).
//
// An instance is given an app registered in the company's own Entra tenant,
// and a list of the people whose meetings it fetches, by email. Every few
// minutes, for each of them, it follows a Microsoft Graph delta link that
// lists only the recordings added since it last asked, keeps each recording
// it has not seen (by its Graph ID, so nothing is filed twice), and files it
// as an ordinary recording owned by that person: a raw page, then a
// transcript (internal/recording). Nobody else's meetings are read.
//
// A recording whose organiser has no CoDNA account yet waits, unmatched, and
// is filed once they have one: with company sign-in, at their first sign-in.
// Management can give it to someone else, or throw it away (codna teams).
//
// Where management switches it on, a filed recording is then shared, to
// read, with the people invited to the meeting who have an account here
// (docs/adr/0066): share.go.
package teams

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// LockKey is the advisory lock that lets only one replica fetch at a time.
const LockKey int64 = 0x7465616d73 // "teams"

// Statuses a fetched recording moves through.
const (
	StatusWaiting   = "waiting"
	StatusUnmatched = "unmatched"
	StatusFiled     = "filed"
	StatusFailed    = "failed"
	StatusDiscarded = "discarded"
)

const (
	// maxAttempts is how often a recording is tried before it is given up
	// on: about a day, with the waits below.
	maxAttempts = 8
	// recheckUnmatched is how often a recording waiting for its organiser's
	// account looks again.
	recheckUnmatched = 10 * time.Minute
	// batch is how many recordings one run files at most.
	batch = 20
	// maxPages bounds one person's list in one run; the rest is next time.
	maxPages = 50
)

// Service fetches recordings, from one Microsoft tenant or two.
type Service struct {
	store      *store.Store
	tenants    []tenant // the first is the one rows from before two tenants belong to
	recordings *recording.Service
	interval   time.Duration
	log        *slog.Logger
	now        func() time.Time
	// sharing makes the shares with the people invited (docs/adr/0066);
	// without it none is made. shareInvited asks for one for every
	// recording filed, not only those management asks for.
	sharing      *sharing.Service
	shareInvited bool
}

// tenant is one Microsoft tenant's app and the people fetched through it.
type tenant struct {
	id         string
	graph      *Graph
	organisers []string
}

func (s *Service) tenant(id string) (tenant, bool) {
	for _, t := range s.tenants {
		if t.id == id {
			return t, true
		}
	}
	return tenant{}, false
}

// Option changes a Service.
type Option func(*Service)

// WithLogger sets where the service logs.
func WithLogger(l *slog.Logger) Option { return func(s *Service) { s.log = l } }

// WithInterval sets how often it runs.
func WithInterval(d time.Duration) Option { return func(s *Service) { s.interval = d } }

// WithSharing lets recordings be shared with the people invited to their
// meetings (docs/adr/0066): every recording as it is filed when invited is
// true, and otherwise only those management asks for (codna teams share).
func WithSharing(sh *sharing.Service, invited bool) Option {
	return func(s *Service) { s.sharing, s.shareInvited = sh, invited }
}

// WithTenant adds a second tenant: its app, and the people fetched through
// it. A person belongs to one tenant only.
func WithTenant(g *Graph, organisers []string) Option {
	return func(s *Service) {
		s.tenants = append(s.tenants, tenant{id: g.tenant, graph: g, organisers: CleanEmails(organisers)})
	}
}

// New is a Service for the people listed: email addresses, and @domains
// that stand for every person at that domain with an account here.
func New(st *store.Store, g *Graph, rec *recording.Service, organisers []string, opts ...Option) *Service {
	s := &Service{store: st, recordings: rec,
		tenants:  []tenant{{id: g.tenant, graph: g, organisers: CleanEmails(organisers)}},
		interval: 5 * time.Minute, log: slog.Default(), now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

// CleanEmails is a list of addresses, lower-cased, each once, without blanks.
func CleanEmails(list []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range list {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, e)
	}
	return out
}

// Resolve turns a list of addresses and @domains into the people it names
// now: the addresses as they are, then each person with an account at a
// listed domain. via names the domain a person came from; it has no entry for
// someone listed by address.
func Resolve(ctx context.Context, st *store.Store, list []string) (emails []string, via map[string]string, err error) {
	via = map[string]string{}
	seen := map[string]bool{}
	var domains []string
	for _, e := range CleanEmails(list) {
		if strings.HasPrefix(e, "@") {
			domains = append(domains, e[1:])
			continue
		}
		if !seen[e] {
			seen[e] = true
			emails = append(emails, e)
		}
	}
	if len(domains) == 0 {
		return emails, via, nil
	}
	people, err := st.PeopleAtDomains(ctx, domains)
	if err != nil {
		return emails, via, fmt.Errorf("people at %s: %w", strings.Join(domains, ", "), err)
	}
	for _, e := range people {
		if !seen[e] {
			seen[e] = true
			emails = append(emails, e)
			via[e] = e[strings.LastIndexByte(e, '@')+1:]
		}
	}
	return emails, via, nil
}

// Run fetches and files every interval until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	for _, t := range s.tenants {
		s.log.Info("teams recordings are fetched", "tenant", t.id, "organisers", len(t.organisers), "every", s.interval)
	}
	for {
		if _, err := s.runGuarded(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("teams fetch failed", "error", err)
		}
		// Jittered, so replicas started together do not try the lock in
		// the same second forever.
		wait := s.interval + time.Duration(rand.Int64N(int64(s.interval/4)+1))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

func (s *Service) runGuarded(ctx context.Context) (r Report, err error) {
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("teams fetch panicked", "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return s.RunOnce(ctx)
}

// Report says what one run did.
type Report struct {
	Skipped   bool // another replica held the lock
	Organised int  // people asked about
	Listed    int  // recordings Graph listed that were new
	Filed     int
	Unmatched int
	Failed    int // tries that failed this run
	Shared    int // recordings shared with the people invited
}

// RunOnce lists every organiser's new recordings and files those due.
func (s *Service) RunOnce(ctx context.Context) (Report, error) {
	var rep Report
	conn, err := s.store.Pool().Acquire(ctx)
	if err != nil {
		return rep, fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", LockKey).Scan(&locked); err != nil {
		return rep, fmt.Errorf("try teams lock: %w", err)
	}
	if !locked {
		rep.Skipped = true
		return rep, nil
	}
	defer func() {
		var unlocked bool
		_ = conn.QueryRow(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", LockKey).Scan(&unlocked)
	}()

	var errs []error
	if err := s.store.ClaimTeamsOrganisers(ctx, s.tenants[0].id); err != nil {
		errs = append(errs, fmt.Errorf("give earlier organisers the first tenant: %w", err))
	}
	for _, t := range s.tenants {
		errs = append(errs, s.listTenant(ctx, t, &rep)...)
	}
	filed, unmatched, failed, err := s.fileDue(ctx)
	rep.Filed, rep.Unmatched, rep.Failed = filed, unmatched, failed
	if err != nil {
		errs = append(errs, err)
	}
	shared, err := s.shareDue(ctx)
	rep.Shared = shared
	if err != nil {
		errs = append(errs, err)
	}
	if rep.Listed > 0 || rep.Filed > 0 || rep.Failed > 0 || rep.Shared > 0 {
		s.log.Info("teams fetch ran", "listed", rep.Listed, "filed", rep.Filed,
			"unmatched", rep.Unmatched, "failed", rep.Failed, "shared", rep.Shared)
	}
	return rep, errors.Join(errs...)
}

// listTenant keeps what is new for everyone fetched through one tenant.
func (s *Service) listTenant(ctx context.Context, t tenant, rep *Report) []error {
	var errs []error
	people, via, err := Resolve(ctx, s.store, t.organisers)
	if err != nil {
		errs = append(errs, err)
	}
	for _, email := range people {
		n, err := s.list(ctx, t, email)
		rep.Organised++
		rep.Listed += n
		switch {
		case err == nil:
		case via[email] != "":
			// Someone who came from a domain need not use Teams at all: no
			// Microsoft account, or no licence to record. Their trouble is
			// kept for codna teams status, and fails nobody else's run.
			s.log.Debug("teams organiser from a domain skipped", "email", email, "domain", via[email], "error", err)
		default:
			errs = append(errs, fmt.Errorf("%s: %w", email, err))
		}
	}
	return errs
}

// organiser is someone listed, as Microsoft knows them: found by email the
// first time, and kept.
func (s *Service) organiser(ctx context.Context, t tenant, email string) (sqlcgen.TeamsOrganiser, error) {
	o, err := s.store.GetTeamsOrganiserByEmail(ctx, email)
	switch {
	case err == nil && o.TenantID != nil && *o.TenantID != t.id:
		// Found in the other tenant before: their delta link and their
		// recordings belong there. Fetching them from both would file
		// nothing twice, but would ask about someone the list now puts
		// elsewhere.
		return o, fmt.Errorf("found in tenant %s before; take them off its list first", *o.TenantID)
	case err == nil:
		return o, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return o, err
	}
	u, err := t.graph.UserByEmail(ctx, email)
	if err != nil {
		return o, fmt.Errorf("find them at Microsoft: %w", err)
	}
	return s.store.UpsertTeamsOrganiser(ctx, sqlcgen.UpsertTeamsOrganiserParams{MsUserID: u.ID, Email: email, TenantID: t.id})
}

// list keeps the recordings Graph lists for one person that are new.
func (s *Service) list(ctx context.Context, t tenant, email string) (int, error) {
	o, err := s.organiser(ctx, t, email)
	if err != nil {
		return 0, err
	}
	link := FirstRecordings(o.MsUserID)
	saved := o.DeltaLink != nil && *o.DeltaLink != ""
	if saved {
		link = *o.DeltaLink
	}
	added, again := 0, false
	for pages := 0; pages < maxPages; pages++ {
		p, err := t.graph.Recordings(ctx, link)
		if err != nil && saved && !again && ctx.Err() == nil && (isGone(err) || cannotAnswer(err)) {
			// Microsoft forgot where this list was, or can no longer answer
			// for it (a saved link it times out on, run after run, while a
			// fresh list answers): start it again, once a run. What was
			// kept already is not kept twice.
			s.log.Info("teams list started again", "email", email, "error", trim(err.Error()))
			link, again = FirstRecordings(o.MsUserID), true
			continue
		}
		if err != nil {
			msg := trim(err.Error())
			_ = s.store.SetTeamsOrganiserError(ctx, sqlcgen.SetTeamsOrganiserErrorParams{
				MsUserID: o.MsUserID, LastError: &msg})
			return added, err
		}
		for _, r := range p.Recordings {
			if r.Removed != nil || r.ID == "" || r.RecordingContentURL == "" {
				continue
			}
			// Only what this person organised, whatever Graph returns.
			if r.Organizer.User.ID != "" && !strings.EqualFold(r.Organizer.User.ID, o.MsUserID) {
				continue
			}
			n, err := s.store.AddTeamsRecording(ctx, sqlcgen.AddTeamsRecordingParams{
				GraphID: r.ID, MsUserID: o.MsUserID, MeetingID: r.MeetingID, ContentUrl: r.RecordingContentURL,
				RecordedAt: r.CreatedDateTime, EndedAt: r.EndDateTime})
			if err != nil {
				return added, fmt.Errorf("keep recording: %w", err)
			}
			added += int(n)
		}
		switch {
		case p.Delta != "":
			return added, s.store.SetTeamsDeltaLink(ctx, sqlcgen.SetTeamsDeltaLinkParams{
				MsUserID: o.MsUserID, DeltaLink: &p.Delta})
		case p.Next != "":
			link = p.Next
		default:
			// A list with neither: asked from the start next time.
			return added, s.store.SetTeamsDeltaLink(ctx, sqlcgen.SetTeamsDeltaLinkParams{MsUserID: o.MsUserID})
		}
	}
	return added, nil
}

// fileDue files the recordings that are due, oldest meeting first.
func (s *Service) fileDue(ctx context.Context) (filed, unmatched, failed int, err error) {
	rows, err := s.store.DueTeamsRecordings(ctx, batch)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("list due recordings: %w", err)
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return filed, unmatched, failed, ctx.Err()
		}
		r := fromDue(row)
		t, ok := s.tenant(r.tenantID)
		if !ok {
			// Its tenant is no longer set up here: it waits, untouched, in
			// case the tenant comes back.
			continue
		}
		switch outcome, err := s.file(ctx, t.graph, r); {
		case err != nil:
			failed++
			s.log.Warn("teams recording not filed", "id", ShortID(r.GraphID), "error", err)
			msg := trim(err.Error())
			_ = s.store.TeamsRecordingTrouble(ctx, sqlcgen.TeamsRecordingTroubleParams{
				GraphID: r.GraphID, LastError: &msg, NextTryAt: s.now().Add(backoff(r.Attempts)), MaxAttempts: maxAttempts})
		case outcome == StatusUnmatched:
			unmatched++
		default:
			filed++
		}
	}
	return filed, unmatched, failed, nil
}

// file gives one recording to its person and files it: the person
// management gave it to, else the CoDNA account at the organiser's email.
func (s *Service) file(ctx context.Context, g *Graph, r Fetched) (string, error) {
	user, ok, err := s.owner(ctx, r)
	if err != nil {
		return "", err
	}
	if !ok {
		return StatusUnmatched, s.store.TeamsRecordingUnmatched(ctx, sqlcgen.TeamsRecordingUnmatchedParams{
			GraphID: r.GraphID, NextTryAt: s.now().Add(recheckUnmatched)})
	}
	if r.Subject == "" && r.MeetingID != "" {
		// The subject is a nicety: without OnlineMeetings.Read.All, or an
		// access policy that allows it, the title is the time instead.
		if subj, err := g.Subject(ctx, r.msUserID, r.MeetingID); err == nil && subj != "" {
			r.Subject = subj
			_ = s.store.SetTeamsRecordingSubject(ctx, sqlcgen.SetTeamsRecordingSubjectParams{
				GraphID: r.GraphID, Subject: &subj})
		}
	}
	body, err := g.Content(ctx, r.contentURL)
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	defer body.Close()
	actor := domain.Actor{ID: user.ID, Email: user.Email, Name: user.Name}
	got, err := s.recordings.Fetched(ctx, actor, recording.SourceTeams, filename(r), Title(r.Subject, r.RecordedAt), body)
	if err != nil {
		return "", err
	}
	if err := s.store.TeamsRecordingFiled(ctx, sqlcgen.TeamsRecordingFiledParams{
		GraphID: r.GraphID, UserID: &user.ID, RecordingID: &got.ID,
		Share: s.sharing != nil && s.shareInvited}); err != nil {
		return "", err
	}
	s.log.Info("teams recording filed", "id", ShortID(r.GraphID), "recording", got.ID)
	return StatusFiled, nil
}

// owner is who a recording is for, if they have an account here.
func (s *Service) owner(ctx context.Context, r Fetched) (sqlcgen.User, bool, error) {
	var (
		u   sqlcgen.User
		err error
	)
	if r.UserID != nil {
		u, err = s.store.GetUser(ctx, *r.UserID)
	} else {
		u, err = s.store.GetUserByEmail(ctx, r.Organiser)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return u, false, nil
	}
	if err != nil {
		return u, false, err
	}
	if !u.IsActive || u.Kind != "person" {
		return u, false, nil
	}
	return u, true, nil
}

// Title is a recording's page title: the meeting's subject and when it was,
// or only when, if Graph did not give the subject.
func Title(subject string, at *time.Time) string {
	when := ""
	if at != nil {
		when = at.UTC().Format("2006-01-02 15:04 UTC")
	}
	switch {
	case subject != "" && when != "":
		return subject + " (" + when + ")"
	case subject != "":
		return subject
	case when != "":
		return "Teams meeting, " + when
	default:
		return "Teams meeting"
	}
}

func filename(r Fetched) string {
	at := "recording"
	if r.RecordedAt != nil {
		at = r.RecordedAt.UTC().Format("2006-01-02-1504")
	}
	return "teams-" + at + ".mp4"
}

// backoff is the wait after the nth failed try: 5 minutes, doubling, at most
// six hours.
func backoff(attempts int32) time.Duration {
	d := 5 * time.Minute << min(attempts, 7)
	return min(d, 6*time.Hour)
}

func trim(s string) string {
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

// Fetched is one recording Graph listed, as management sees it.
type Fetched struct {
	ID        string `json:"id"` // ShortID: what a list shows and a person types back
	GraphID   string `json:"graph_id"`
	Organiser string `json:"organiser"`
	// The subject becomes the filed page's title, and management is not told
	// what a page is called: it is used to file the recording, never printed.
	Subject    string     `json:"-"`
	RecordedAt *time.Time `json:"recorded_at,omitempty"`
	Status     string     `json:"status"`
	UserID     *uuid.UUID `json:"user_id,omitempty"`
	Recording  *uuid.UUID `json:"recording_id,omitempty"`
	Attempts   int32      `json:"attempts"`
	LastError  string     `json:"last_error,omitempty"`
	NextTryAt  time.Time  `json:"next_try_at"`
	// Share is where sharing it with the people invited stands
	// (docs/adr/0066): none, due, shared or failed.
	Share      string `json:"share"`
	SharedWith int    `json:"shared_with,omitempty"`
	ShareError string `json:"share_error,omitempty"`

	MeetingID     string `json:"-"`
	msUserID      string
	contentURL    string
	shareAttempts int32
	tenantID      string // from DueTeamsRecordings and DueTeamsShares only
}

func fromDue(r sqlcgen.DueTeamsRecordingsRow) Fetched {
	f := fetched(sqlcgen.TeamsRecording{GraphID: r.GraphID, MsUserID: r.MsUserID, MeetingID: r.MeetingID,
		ContentUrl: r.ContentUrl, Subject: r.Subject, RecordedAt: r.RecordedAt, EndedAt: r.EndedAt, Status: r.Status,
		UserID: r.UserID, RecordingID: r.RecordingID, Attempts: r.Attempts, LastError: r.LastError, NextTryAt: r.NextTryAt,
		ShareStatus: r.ShareStatus, ShareAttempts: r.ShareAttempts, ShareError: r.ShareError, SharedWith: r.SharedWith},
		r.OrganiserEmail)
	f.tenantID = r.TenantID
	return f
}

func fetched(r sqlcgen.TeamsRecording, organiser string) Fetched {
	f := Fetched{ID: ShortID(r.GraphID), GraphID: r.GraphID, Organiser: organiser, RecordedAt: r.RecordedAt, Status: r.Status,
		UserID: r.UserID, Recording: r.RecordingID, Attempts: r.Attempts, NextTryAt: r.NextTryAt,
		Share: r.ShareStatus, SharedWith: int(r.SharedWith), shareAttempts: r.ShareAttempts,
		MeetingID: r.MeetingID, msUserID: r.MsUserID, contentURL: r.ContentUrl}
	if r.Subject != nil {
		f.Subject = *r.Subject
	}
	if r.LastError != nil {
		f.LastError = *r.LastError
	}
	if r.ShareError != nil {
		f.ShareError = *r.ShareError
	}
	return f
}
