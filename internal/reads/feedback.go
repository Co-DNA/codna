package reads

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Whether a page helped the AI tools that used it (docs/adr/0057). After
// using a wiki or output page, a person's AI tool or an agent account says
// it helped, or fell short and what was missing. One verdict is kept per
// person, tool, page and day. It is shown as reads are: by tool, with no
// names unless the instance names readers; agent accounts are named. Nobody
// is told: a page that is wrong is marked outdated (docs/adr/0056).

// The verdicts.
const (
	Helped    = "helped"
	FellShort = "fell_short"
)

// EventFeedback is the outbox event a verdict appends: what an automation on
// document.feedback hears.
const EventFeedback = "document.feedback"

// viaAgent is how an agent account's verdicts are kept: by its account,
// which is named, not by a tool.
const viaAgent = "agent"

// Limits.
const (
	// MaxNoteBytes is the most a note holds.
	MaxNoteBytes = 1 << 10
	// MaxFeedbackPerHour is how many verdicts one account may give in an
	// hour: an agent can read faster than anyone writes.
	MaxFeedbackPerHour = 200
	// notesShown is the most notes a page lists.
	notesShown = 50
)

// FeedbackInput is a verdict on a page the actor has already been allowed
// to read.
type FeedbackInput struct {
	DocumentID uuid.UUID
	Space      domain.Space
	Version    int32
	Verdict    string
	Note       string
}

// Feedback keeps a verdict from a person's AI tool, over MCP, or from an
// agent account, and tells automations on document.feedback of it.
func (s *Service) Feedback(ctx context.Context, actor domain.Actor, in FeedbackInput) error {
	if s == nil {
		return domain.Invalid("feedback is not kept on this server")
	}
	switch {
	case actor.IsManagement():
		return domain.Denied("give feedback on a page", domain.Decision{Reason: domain.ReasonManagement})
	case actor.ViewedBy != uuid.Nil:
		return domain.Denied("give feedback on a page", domain.Decision{Reason: "seeing a page as an agent sees it is only reading"})
	case in.Space == domain.SpaceRaw:
		return domain.Invalid("raw is evidence, kept whether it helps or not: say what you concluded in a wiki page")
	case in.Space != domain.SpaceWiki && in.Space != domain.SpaceOutput:
		return domain.Invalid("feedback is for wiki and output pages")
	}
	via := viaAgent
	if !actor.IsAgent() {
		via = domain.ViaFrom(ctx)
		if !strings.HasPrefix(via, domain.ViaMCP) {
			return domain.Invalid("feedback comes from an AI tool over MCP; in the web pages, comment instead")
		}
	}
	var note *string
	switch in.Verdict {
	case Helped:
		if strings.TrimSpace(in.Note) != "" {
			return domain.Invalid("a page that helped needs no note; a note is for saying what fell short")
		}
	case FellShort:
		n := strings.TrimSpace(in.Note)
		switch {
		case n == "":
			return domain.Invalid("say what fell short: what was missing, unclear or hard to use, and what you were trying to find out")
		case len(n) > MaxNoteBytes:
			return domain.Invalid("a note takes at most %d bytes: say what was missing, briefly", MaxNoteBytes)
		case !utf8.ValidString(n):
			return domain.Invalid("the note is not valid text")
		}
		note = &n
	default:
		return domain.Invalid("verdict is helped or fell_short, not %q; a page that is wrong is marked outdated with check_document", in.Verdict)
	}
	now := s.now()
	given, err := s.store.CountDocumentFeedbackSince(ctx, sqlcgen.CountDocumentFeedbackSinceParams{UserID: actor.ID, Since: now.Add(-time.Hour)})
	if err != nil {
		return fmt.Errorf("count verdicts: %w", err)
	}
	if given >= MaxFeedbackPerHour {
		return domain.Conflict("%d verdicts in the last hour is the most there can be: wait a while", given)
	}
	event := map[string]any{"verdict": in.Verdict, "version": in.Version, "tool": ToolOf(via)}
	if note != nil {
		event["note"] = *note
	}
	if actor.IsAgent() {
		event["agent"] = actor.Name
	}
	payload, err := json.Marshal(map[string]any{"feedback": event})
	if err != nil {
		return err
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.RecordDocumentFeedback(ctx, sqlcgen.RecordDocumentFeedbackParams{
			DocumentID: in.DocumentID, UserID: actor.ID, Via: via, At: now,
			Verdict: in.Verdict, Note: note, Version: in.Version,
		}); err != nil {
			return err
		}
		// No actor on the event: who a tool spoke for is not named
		// (docs/adr/0033), not even to the automations that hear of it.
		_, err := q.AppendEvent(ctx, sqlcgen.AppendEventParams{
			ID: domain.NewID(), EventType: EventFeedback, SubjectType: "document", SubjectID: &in.DocumentID,
			DocumentID: &in.DocumentID, Payload: payload,
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("keep the verdict: %w", err)
	}
	return nil
}

// FeedbackByTool is how one tool's verdicts on a page went.
type FeedbackByTool struct {
	Via       string    `json:"via"`
	Tool      string    `json:"tool"`
	Helped    int64     `json:"helped"`
	FellShort int64     `json:"fell_short"`
	People    int64     `json:"people"`
	LastAt    time.Time `json:"last_at"`
}

// AgentFeedback is how one agent account's verdicts on a page went.
type AgentFeedback struct {
	ID        uuid.UUID `json:"id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Helped    int64     `json:"helped"`
	FellShort int64     `json:"fell_short"`
	LastAt    time.Time `json:"last_at"`
}

// FeedbackNote is what fell short, on a day, by which tool, at which
// version. Person is set where the instance names people; Agent for an
// agent account, always.
type FeedbackNote struct {
	Day     string    `json:"day"`
	Via     string    `json:"via"`
	Tool    string    `json:"tool"`
	Version int32     `json:"version"`
	Note    string    `json:"note"`
	At      time.Time `json:"at"`
	Person  *Person   `json:"person,omitempty"`
	Agent   string    `json:"agent,omitempty"`
}

// MyFeedback is one of the caller's own tools' verdicts on a page.
type MyFeedback struct {
	Day     string    `json:"day"`
	Via     string    `json:"via"`
	Tool    string    `json:"tool"`
	Verdict string    `json:"verdict"`
	Note    string    `json:"note,omitempty"`
	Version int32     `json:"version"`
	At      time.Time `json:"at"`
}

// PageFeedback is what AI tools said of a page in the last 30 days.
type PageFeedback struct {
	ByTool []FeedbackByTool `json:"by_tool"`
	Agents []AgentFeedback  `json:"agents"`
	Notes  []FeedbackNote   `json:"notes"`
	Mine   []MyFeedback     `json:"mine"`
}

// FeedbackForPage is what AI tools said of the page documentID, for a
// caller who can read it, named as the instance names readers. The caller
// must have been allowed to read it already; this checks nothing.
func (s *Service) FeedbackForPage(ctx context.Context, actor domain.Actor, documentID uuid.UUID, names bool) (PageFeedback, error) {
	out := PageFeedback{ByTool: []FeedbackByTool{}, Agents: []AgentFeedback{}, Notes: []FeedbackNote{}, Mine: []MyFeedback{}}
	if s == nil {
		return out, nil
	}
	month := day(s.now().UTC().AddDate(0, 0, -29))
	tools, err := s.store.DocumentFeedbackByTool(ctx, sqlcgen.DocumentFeedbackByToolParams{DocumentID: documentID, Since: month})
	if err != nil {
		return out, fmt.Errorf("read what tools said of the page: %w", err)
	}
	for _, r := range tools {
		out.ByTool = append(out.ByTool, FeedbackByTool{Via: r.Via, Tool: ToolOf(r.Via), Helped: r.Helped, FellShort: r.FellShort, People: r.People, LastAt: r.LastAt})
	}
	agents, err := s.store.DocumentAgentFeedback(ctx, sqlcgen.DocumentAgentFeedbackParams{DocumentID: documentID, Since: month})
	if err != nil {
		return out, fmt.Errorf("read what agents said of the page: %w", err)
	}
	for _, r := range agents {
		out.Agents = append(out.Agents, AgentFeedback{ID: r.AgentID, Slug: r.Slug, Name: r.Name, Helped: r.Helped, FellShort: r.FellShort, LastAt: r.LastAt})
	}
	notes, err := s.store.DocumentFeedbackNotes(ctx, sqlcgen.DocumentFeedbackNotesParams{DocumentID: documentID, Since: month, RowLimit: notesShown})
	if err != nil {
		return out, fmt.Errorf("read what fell short on the page: %w", err)
	}
	for _, r := range notes {
		n := FeedbackNote{Day: r.Day.Time.Format(time.DateOnly), Via: r.Via, Tool: ToolOf(r.Via), Version: r.Version, At: r.At}
		if r.Note != nil {
			n.Note = *r.Note
		}
		switch {
		case r.Agent != "":
			n.Agent, n.Tool = r.Agent, "agent:"+r.Agent
		case names || r.UserID == actor.ID:
			n.Person = &Person{ID: r.UserID, Name: r.Name, Email: r.Email}
		}
		out.Notes = append(out.Notes, n)
	}
	if actor.Kind == domain.KindPerson {
		mine, err := s.store.MyDocumentFeedback(ctx, sqlcgen.MyDocumentFeedbackParams{DocumentID: documentID, UserID: actor.ID, Since: month})
		if err != nil {
			return out, fmt.Errorf("read your tools' verdicts: %w", err)
		}
		for _, r := range mine {
			m := MyFeedback{Day: r.Day.Time.Format(time.DateOnly), Via: r.Via, Tool: ToolOf(r.Via), Verdict: r.Verdict, Version: r.Version, At: r.At}
			if r.Note != nil {
				m.Note = *r.Note
			}
			out.Mine = append(out.Mine, m)
		}
	}
	return out, nil
}

// FeedbackLine is get_document's feedback: line for a page, or "" when no
// tool said anything of it in the last 30 days, or it cannot be read.
func (s *Service) FeedbackLine(ctx context.Context, documentID uuid.UUID) string {
	if s == nil {
		return ""
	}
	t, err := s.store.DocumentFeedbackTotals(ctx, sqlcgen.DocumentFeedbackTotalsParams{
		DocumentID: documentID, Since: day(s.now().UTC().AddDate(0, 0, -29)),
	})
	if err != nil {
		s.log.Warn("could not count a page's feedback", "document", documentID, "error", err)
		return ""
	}
	if t.Helped == 0 && t.FellShort == 0 {
		return ""
	}
	line := fmt.Sprintf("feedback: 30 days: helped %d, fell short %d", t.Helped, t.FellShort)
	if t.FellShort > 0 {
		line += "; read the notes with feedback: true"
	}
	return line + "\n"
}
