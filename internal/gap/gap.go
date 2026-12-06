// Package gap is what AI tools could not find (docs/adr/0058). After
// searching and finding nothing that answers what its person asked, a
// person's AI tool or an agent account reports a gap: a topic in general
// words, and the wiki folder where the answer belongs. Only those who can
// read a live page in that folder see the gap, and nobody is named; a page
// only its maker can read does not count where others keep pages. Anyone
// who sees it may mark it answered by a page; a person may dismiss it. A
// later report opens a closed gap again. Nobody is told; automations on
// gap.reported hear of each report.
//
// What a person asked is never kept (docs/adr/0033): only the tool's own
// summary of the topic, which it chose to share.
package gap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The states of a gap.
const (
	Open      = "open"
	Answered  = "answered"
	Dismissed = "dismissed"
)

// EventReported is the outbox event a report appends: what an automation on
// gap.reported hears.
const EventReported = "gap.reported"

// viaAgent is how an agent account's reports are kept.
const viaAgent = "agent"

// Limits.
const (
	MaxTopicChars  = 200
	MaxReasonBytes = 1 << 10
	// MaxPerHour is how many gaps one account may report in an hour.
	MaxPerHour = 60
	// MaxListed is the most gaps one list holds.
	MaxListed = 200
)

// Service records and lists gaps.
type Service struct {
	store *store.Store
	docs  *document.Service
	now   func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock replaces the clock, for tests.
func WithClock(f func() time.Time) Option { return func(s *Service) { s.now = f } }

func New(st *store.Store, docs *document.Service, opts ...Option) *Service {
	s := &Service{store: st, docs: docs, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Gap is a topic nobody's AI tool could find, as someone who may see it
// sees it.
type Gap struct {
	ID     uuid.UUID
	Folder domain.Address // a folder: Space and Path, no Slug
	Topic  string
	Status string
	// Reports is how many times it was reported, a person and a tool once a
	// day; People how many people's tools (agent accounts each counting as
	// one); Tools which tools, by name.
	Reports int64
	People  int64
	Tools   []string
	FirstAt time.Time
	LastAt  time.Time
	// Answer is the page that answers it, when answered and the reader can
	// open it.
	Answer *document.Document
	// Reason is why it was dismissed.
	Reason   string
	ClosedBy string
	ClosedAt *time.Time
}

// FolderString is the folder as an address is written: "wiki:ops/runbooks".
func (g Gap) FolderString() string { return string(g.Folder.Space) + ":" + g.Folder.Path }

// ParseFolder reads a wiki folder: "wiki:ops/runbooks", "ops/runbooks" or
// either with slashes around it. The top of the wiki is not a folder here.
func ParseFolder(s string) (domain.Address, error) {
	s = strings.TrimSpace(s)
	space := domain.SpaceWiki
	if prefix, rest, found := strings.Cut(s, ":"); found {
		space = domain.Space(strings.TrimSpace(prefix))
		s = rest
	}
	if space != domain.SpaceWiki {
		return domain.Address{}, domain.Invalid("a gap belongs in a wiki folder, such as wiki:ops/runbooks; not %s", space)
	}
	path := domain.NormalizePath(s)
	if path == "" {
		return domain.Address{}, domain.Invalid("name the wiki folder where the answer belongs, such as wiki:ops/runbooks: the top of the wiki is everyone's")
	}
	return domain.Address{Space: space, Path: path}, nil
}

// TopicKey is the topic as gaps are told apart: lower-cased, its spacing
// collapsed, without a closing full stop or question mark.
func TopicKey(topic string) string {
	k := strings.ToLower(strings.Join(strings.Fields(topic), " "))
	return strings.TrimRight(k, ".?!")
}

// Sees says whether actor reads folder: who sees its gaps. A live page in
// it or beneath it that someone else made and shared with them, or their
// own that is shared, or their own in a folder that holds nobody else's
// (codna_sees_folder).
func (s *Service) Sees(ctx context.Context, actor domain.Actor, folder domain.Address) (bool, error) {
	if actor.IsManagement() || actor.ViewedBy != uuid.Nil {
		return false, nil
	}
	sees, err := s.store.SeesFolder(ctx, sqlcgen.SeesFolderParams{
		ActorID: actor.ID, GroupIds: groups(actor), Space: string(folder.Space), Path: folder.Path,
	})
	if err != nil {
		return false, fmt.Errorf("check the folder: %w", err)
	}
	return sees, nil
}

// ReportInput is a gap to report.
type ReportInput struct {
	Folder string
	Topic  string
}

// Reported is what a report did.
type Reported struct {
	Gap
	// Reopened says the gap had been answered or dismissed.
	Reopened bool
	// New says nobody had reported it before.
	New bool
}

// Report keeps a gap from a person's AI tool, over MCP, or from an agent
// account, and tells automations on gap.reported of it.
func (s *Service) Report(ctx context.Context, actor domain.Actor, in ReportInput) (Reported, error) {
	if actor.IsManagement() {
		return Reported{}, domain.Denied("report a gap", domain.Decision{Reason: domain.ReasonManagement})
	}
	if actor.ViewedBy != uuid.Nil {
		return Reported{}, domain.Denied("report a gap", domain.Decision{Reason: "seeing as an agent sees is only reading"})
	}
	via := viaAgent
	if !actor.IsAgent() {
		via = domain.ViaFrom(ctx)
		if !strings.HasPrefix(via, domain.ViaMCP) {
			return Reported{}, domain.Invalid("a gap is reported by an AI tool over MCP")
		}
	}
	folder, err := ParseFolder(in.Folder)
	if err != nil {
		return Reported{}, err
	}
	topic := strings.Join(strings.Fields(in.Topic), " ")
	switch {
	case topic == "":
		return Reported{}, domain.Invalid("say what was missing, in general words: the topic, not the person's question")
	case utf8.RuneCountInString(topic) > MaxTopicChars:
		return Reported{}, domain.Invalid("a topic takes at most %d characters: say what was missing, briefly", MaxTopicChars)
	case !utf8.ValidString(topic):
		return Reported{}, domain.Invalid("the topic is not valid text")
	}
	sees, err := s.Sees(ctx, actor, folder)
	if err != nil {
		return Reported{}, err
	}
	if !sees {
		return Reported{}, notFound("no folder %s:%s with a page you can read: name the folder where the answer belongs, one list_documents shows you", folder.Space, folder.Path)
	}
	now := s.now()
	n, err := s.store.CountGapReportsSince(ctx, sqlcgen.CountGapReportsSinceParams{UserID: actor.ID, Since: now.Add(-time.Hour)})
	if err != nil {
		return Reported{}, fmt.Errorf("count reports: %w", err)
	}
	if n >= MaxPerHour {
		return Reported{}, domain.Conflict("%d gaps in the last hour is the most there can be: wait a while", n)
	}

	key := TopicKey(topic)
	var out Reported
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		before, err := q.GapByTopic(ctx, sqlcgen.GapByTopicParams{Space: string(folder.Space), Path: folder.Path, TopicKey: key})
		switch {
		case err == nil:
			out.Reopened = before.Status != Open
		case errors.Is(err, pgx.ErrNoRows):
			out.New = true
		default:
			return err
		}
		row, err := q.UpsertGap(ctx, sqlcgen.UpsertGapParams{
			ID: domain.NewID(), Space: string(folder.Space), Path: folder.Path, Topic: topic, TopicKey: key, At: now,
		})
		if err != nil {
			return err
		}
		out.ID = row.ID
		if err := q.AddGapReport(ctx, sqlcgen.AddGapReportParams{GapID: row.ID, UserID: actor.ID, Via: via, At: now}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return Reported{}, fmt.Errorf("keep the gap: %w", err)
	}
	g, err := s.one(ctx, actor, out.ID)
	if err != nil {
		return Reported{}, err
	}
	out.Gap = g
	payload, err := json.Marshal(map[string]any{"gap": map[string]any{
		"id": g.ID.String(), "topic": g.Topic, "folder": g.FolderString(),
		"reports": g.Reports, "people": g.People, "reopened": out.Reopened,
	}})
	if err != nil {
		return Reported{}, err
	}
	// No actor: who a tool spoke for is not named (docs/adr/0058). The
	// folder rides in the payload, for automations' scope and their owners'
	// right to see it.
	if _, err := s.store.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventReported, SubjectType: "gap", SubjectID: &g.ID, Payload: payload,
	}); err != nil {
		return Reported{}, fmt.Errorf("tell automations: %w", err)
	}
	return out, nil
}

// ListFilter narrows a list of gaps.
type ListFilter struct {
	// Folder is a wiki folder and everything beneath it; empty is all the
	// gaps the actor may see.
	Folder string
	// Status is open, answered or dismissed; empty is any.
	Status string
	Limit  int32
}

// List is the gaps actor may see.
func (s *Service) List(ctx context.Context, actor domain.Actor, f ListFilter) ([]Gap, error) {
	if actor.IsManagement() || actor.ViewedBy != uuid.Nil {
		return []Gap{}, nil
	}
	params := sqlcgen.VisibleGapsParams{ActorID: actor.ID, GroupIds: groups(actor), RowLimit: MaxListed}
	if f.Limit > 0 && f.Limit < MaxListed {
		params.RowLimit = f.Limit
	}
	if strings.TrimSpace(f.Folder) != "" {
		folder, err := ParseFolder(f.Folder)
		if err != nil {
			return nil, err
		}
		params.Path = &folder.Path
	}
	switch f.Status {
	case "":
	case Open, Answered, Dismissed:
		status := f.Status
		params.Status = &status
	default:
		return nil, domain.Invalid("status is open, answered or dismissed, not %q", f.Status)
	}
	rows, err := s.store.VisibleGaps(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list gaps: %w", err)
	}
	out := make([]Gap, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.view(ctx, actor, r))
	}
	return out, nil
}

// one is a gap actor may see, or not found.
func (s *Service) one(ctx context.Context, actor domain.Actor, id uuid.UUID) (Gap, error) {
	row, err := s.store.GetGap(ctx, id)
	if err != nil {
		if store.IsNotFound(err) {
			return Gap{}, notFound("no gap %s you can see", id)
		}
		return Gap{}, fmt.Errorf("load the gap: %w", err)
	}
	path := row.Path
	rows, err := s.store.VisibleGaps(ctx, sqlcgen.VisibleGapsParams{
		ActorID: actor.ID, GroupIds: groups(actor), Path: &path, RowLimit: MaxListed,
	})
	if err != nil {
		return Gap{}, fmt.Errorf("load the gap: %w", err)
	}
	for _, r := range rows {
		if r.ID == id {
			return s.view(ctx, actor, r), nil
		}
	}
	return Gap{}, notFound("no gap %s you can see", id)
}

// Get is one gap actor may see.
func (s *Service) Get(ctx context.Context, actor domain.Actor, id uuid.UUID) (Gap, error) {
	if actor.IsManagement() || actor.ViewedBy != uuid.Nil {
		return Gap{}, notFound("no gap %s you can see", id)
	}
	return s.one(ctx, actor, id)
}

// CloseInput closes a gap: answered by a page, or dismissed with a reason.
type CloseInput struct {
	Answer  string
	Dismiss string
}

// Close marks a gap answered by a wiki page the actor can read, or, for a
// person, dismissed with a reason. Closing is named.
func (s *Service) Close(ctx context.Context, actor domain.Actor, id uuid.UUID, in CloseInput) (Gap, error) {
	g, err := s.Get(ctx, actor, id)
	if err != nil {
		return Gap{}, err
	}
	answer, dismiss := strings.TrimSpace(in.Answer), strings.TrimSpace(in.Dismiss)
	params := sqlcgen.CloseGapParams{ID: g.ID, ClosedBy: &actor.ID}
	switch {
	case answer != "" && dismiss != "":
		return Gap{}, domain.Invalid("give the page that answers it, or a reason to dismiss it; not both")
	case answer != "":
		doc, err := s.docs.Get(ctx, actor, answer)
		if err != nil {
			return Gap{}, err
		}
		if doc.Address.Space != domain.SpaceWiki {
			return Gap{}, domain.Invalid("a gap is answered by a wiki page; %s is in %s", doc.Address, doc.Address.Space)
		}
		params.Status, params.AnswerID = Answered, &doc.ID
	case dismiss != "":
		if actor.WritesAsAgent() {
			return Gap{}, domain.Denied("dismiss a gap", domain.Decision{Reason: "an agent account or an unattended run may say a page answers a gap, never dismiss one"})
		}
		if len(dismiss) > MaxReasonBytes {
			return Gap{}, domain.Invalid("a reason takes at most %d bytes", MaxReasonBytes)
		}
		params.Status, params.Reason = Dismissed, &dismiss
	default:
		return Gap{}, domain.Invalid("give the page that answers it (answer), or a reason to dismiss it (dismiss)")
	}
	if _, err := s.store.CloseGap(ctx, params); err != nil {
		return Gap{}, fmt.Errorf("close the gap: %w", err)
	}
	return s.one(ctx, actor, g.ID)
}

// SeesGap says whether actor may see the gap with id: whether an automation
// owner hears of it.
func (s *Service) SeesGap(ctx context.Context, actor domain.Actor, id uuid.UUID) (Gap, bool) {
	g, err := s.Get(ctx, actor, id)
	return g, err == nil
}

func (s *Service) view(ctx context.Context, actor domain.Actor, r sqlcgen.VisibleGapsRow) Gap {
	g := Gap{
		ID: r.ID, Folder: domain.Address{Space: domain.Space(r.Space), Path: r.Path}, Topic: r.Topic,
		Status: r.Status, Reports: r.Reports, People: r.People, FirstAt: r.FirstAt, LastAt: r.LastAt,
		ClosedBy: r.ClosedByName, ClosedAt: r.ClosedAt, Tools: []string{},
	}
	seen := map[string]bool{}
	for _, via := range r.Vias {
		name := toolName(via)
		if !seen[name] {
			seen[name] = true
			g.Tools = append(g.Tools, name)
		}
	}
	if r.Reason != nil {
		g.Reason = *r.Reason
	}
	if r.AnswerID != nil {
		if doc, err := s.docs.Get(ctx, actor, r.AnswerID.String()); err == nil {
			g.Answer = &doc
		}
	}
	return g
}

// toolName names a tool as reads do (docs/adr/0033), and every agent
// account as "an agent": a gap names nobody.
func toolName(via string) string {
	switch {
	case via == viaAgent:
		return "an agent"
	case via == domain.ViaMCP:
		return "an AI tool"
	}
	name, _ := strings.CutPrefix(via, domain.ViaMCP+":")
	return name
}

// notFound is a gap or folder the actor cannot see, said as missing: one
// they may not see and one that is not there are the same answer.
func notFound(format string, args ...any) error {
	return fmt.Errorf(format+": %w", append(args, domain.ErrNotFound)...)
}

func groups(a domain.Actor) []uuid.UUID {
	if a.GroupIDs == nil {
		return []uuid.UUID{}
	}
	return a.GroupIDs
}
