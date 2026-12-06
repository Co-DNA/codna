// Package reads records which AI tool read a page, and shows it to the
// people who may see it (docs/adr/0033).
//
// A tool is known by the name it gave in MCP initialize, kept against the
// OAuth client its token came from. A read is a page a person's AI tool
// opened (get_document, get_file), counted per person, tool, page and day:
// never what it was asked. Everyone who can read a page sees what read it
// by tool, with no one named; each person sees their own reads; colleagues
// are named only when the instance turns that on (reads.names).
package reads

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Kept is how long reads are kept: as long as agents' (people.AgentActivityKept),
// and pruned with them.
const Kept = 90 * 24 * time.Hour

// settingNames turns naming colleagues on ("on") or off (anything else).
const settingNames = "reads.names"

// Service records and reports. A nil *Service records nothing.
type Service struct {
	store *store.Store
	log   *slog.Logger
	now   func() time.Time

	mu    sync.Mutex
	tools map[string]string // OAuth client id -> the tool's label
}

// New returns a Service over the store.
func New(st *store.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: st, log: log, now: time.Now, tools: map[string]string{}}
}

/* --------------------------------------------------------- which tool -- */

// NoteClient keeps what an AI tool said it was when it connected through
// the OAuth client clientID. A client CoDNA cannot tell apart (no client id)
// is not kept.
func (s *Service) NoteClient(ctx context.Context, clientID, name, version string) {
	if s == nil || clientID == "" || strings.TrimSpace(name) == "" {
		return
	}
	label := Label(name)
	s.mu.Lock()
	known := s.tools[clientID] == label
	s.tools[clientID] = label
	s.mu.Unlock()
	if known {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.NoteMCPClient(ctx, sqlcgen.NoteMCPClientParams{
		ClientID: clientID, Name: clip(name, 100), Version: clip(version, 50), At: s.now(),
	}); err != nil {
		s.log.Warn("could not note an AI tool's name", "client", clientID, "error", err)
	}
}

// Tool is the label of the AI tool behind clientID, "" when CoDNA has not
// heard it say what it is.
func (s *Service) Tool(ctx context.Context, clientID string) string {
	if s == nil || clientID == "" {
		return ""
	}
	s.mu.Lock()
	label, ok := s.tools[clientID]
	s.mu.Unlock()
	if ok {
		return label
	}
	name, err := s.store.MCPClientName(ctx, clientID)
	if err != nil {
		if !store.IsNotFound(err) {
			s.log.Warn("could not look up an AI tool's name", "client", clientID, "error", err)
		}
		return ""
	}
	label = Label(name)
	s.mu.Lock()
	s.tools[clientID] = label
	s.mu.Unlock()
	return label
}

// Label is how people say a tool's name, from what it calls itself in
// initialize: claude-ai is Claude, openai-mcp is ChatGPT. A name it does not
// know is kept as given, cut to letters, digits and a little punctuation.
func Label(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "claude-code"), strings.Contains(n, "claude code"):
		return "Claude Code"
	case strings.Contains(n, "claude"):
		return "Claude"
	case strings.Contains(n, "openai"), strings.Contains(n, "chatgpt"):
		return "ChatGPT"
	case strings.Contains(n, "codex"):
		return "Codex"
	case strings.Contains(n, "gemini"):
		return "Gemini"
	case strings.Contains(n, "cursor"):
		return "Cursor"
	case strings.Contains(n, "copilot"):
		return "Copilot"
	case strings.Contains(n, "windsurf"):
		return "Windsurf"
	}
	return clip(strings.TrimSpace(unsafeChars.ReplaceAllString(name, "")), 40)
}

var unsafeChars = regexp.MustCompile(`[^\p{L}\p{N} ._\-]`)

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// ToolOf is the label in a via ("mcp:Claude" is Claude), or "" for a via
// that is not an AI tool's.
func ToolOf(via string) string {
	if via == domain.ViaMCP {
		return "an AI tool"
	}
	if t, ok := strings.CutPrefix(via, domain.ViaMCP+":"); ok {
		return t
	}
	return ""
}

/* --------------------------------------------------------- recording -- */

// Read counts a page a person's AI tool opened. Agents are counted apart
// (usage.AgentRead), and so is nothing a browser reads.
func (s *Service) Read(ctx context.Context, userID, documentID uuid.UUID, via string) {
	if s == nil || via == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.RecordDocumentRead(ctx, sqlcgen.RecordDocumentReadParams{
		DocumentID: documentID, UserID: userID, Via: via, At: s.now(),
	}); err != nil {
		s.log.Warn("could not count an AI tool's read", "document", documentID, "error", err)
	}
}

/* ------------------------------------------------------------ policy -- */

// Policy is what the instance shows of who read a page.
type Policy struct {
	// Names says whether a page's Reads list who each tool read it for.
	Names bool `json:"names"`
}

// Policy is the instance's. Anyone may ask: it says what the Reads tab
// shows them.
func (s *Service) Policy(ctx context.Context) (Policy, error) {
	v, err := s.store.GetSetting(ctx, settingNames)
	if err != nil && !store.IsNotFound(err) {
		return Policy{}, fmt.Errorf("read whether reads name people: %w", err)
	}
	return Policy{Names: v == "on"}, nil
}

// SetPolicy turns naming colleagues on or off. Management only, audited.
func (s *Service) SetPolicy(ctx context.Context, actor domain.Actor, names bool) (Policy, error) {
	if !actor.IsManagement() {
		return Policy{}, domain.Denied("set whether reads name people", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	value := "off"
	if names {
		value = "on"
	}
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingNames, Value: value}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "reads.policy", Details: map[string]any{"names": names}})
	})
	if err != nil {
		return Policy{}, fmt.Errorf("set whether reads name people: %w", err)
	}
	return Policy{Names: names}, nil
}

/* ------------------------------------------------------------ a page -- */

// ByTool is how much one tool read a page.
type ByTool struct {
	Via    string    `json:"via"`
	Tool   string    `json:"tool"`
	Reads  int64     `json:"reads"`
	People int64     `json:"people"`
	LastAt time.Time `json:"last_at"`
}

// ForPerson is one tool reading a page for one person, shown only when the
// instance names people.
type ForPerson struct {
	Via    string    `json:"via"`
	Tool   string    `json:"tool"`
	Person Person    `json:"person"`
	Reads  int64     `json:"reads"`
	LastAt time.Time `json:"last_at"`
}

// Person is who a tool read for.
type Person struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
}

// Mine is one of the caller's own tools reading a page on a day.
type Mine struct {
	Via    string    `json:"via"`
	Tool   string    `json:"tool"`
	Day    string    `json:"day"`
	Reads  int64     `json:"reads"`
	LastAt time.Time `json:"last_at"`
}

// Agent is an agent account that read a page.
type Agent struct {
	ID     uuid.UUID `json:"id"`
	Slug   string    `json:"slug"`
	Name   string    `json:"name"`
	Reads  int64     `json:"reads"`
	LastAt time.Time `json:"last_at"`
}

// Page is what read a page: this week and the last 30 days by tool, agent
// accounts by name, the caller's own reads, and, when the instance says so,
// who each tool read for.
type Page struct {
	Week   []ByTool    `json:"week"`
	Month  []ByTool    `json:"month"`
	Agents []Agent     `json:"agents"`
	Mine   []Mine      `json:"mine"`
	Names  bool        `json:"names"`
	People []ForPerson `json:"people,omitempty"`
	// Feedback is what AI tools said of the page in the last 30 days
	// (docs/adr/0057), named as readers are.
	Feedback PageFeedback `json:"feedback"`
}

// ForPage is what read the page documentID, for a caller who can read it.
// The caller must have been allowed to read it already; this checks nothing.
func (s *Service) ForPage(ctx context.Context, actor domain.Actor, documentID uuid.UUID) (Page, error) {
	now := s.now().UTC()
	week, month := day(now.AddDate(0, 0, -6)), day(now.AddDate(0, 0, -29))
	out := Page{Week: []ByTool{}, Month: []ByTool{}, Agents: []Agent{}, Mine: []Mine{}}
	for _, span := range []struct {
		since pgtype.Date
		into  *[]ByTool
	}{{week, &out.Week}, {month, &out.Month}} {
		rows, err := s.store.DocumentReadsByTool(ctx, sqlcgen.DocumentReadsByToolParams{DocumentID: documentID, Since: span.since})
		if err != nil {
			return Page{}, fmt.Errorf("read what read the page: %w", err)
		}
		for _, r := range rows {
			*span.into = append(*span.into, ByTool{Via: r.Via, Tool: ToolOf(r.Via), Reads: r.Reads, People: r.People, LastAt: r.LastAt})
		}
	}
	agents, err := s.store.DocumentAgentReads(ctx, sqlcgen.DocumentAgentReadsParams{DocumentID: documentID, Since: month})
	if err != nil {
		return Page{}, fmt.Errorf("read which agents read the page: %w", err)
	}
	for _, r := range agents {
		out.Agents = append(out.Agents, Agent{ID: r.AgentID, Slug: r.Slug, Name: r.Name, Reads: r.Reads, LastAt: r.LastAt})
	}
	if actor.Kind == domain.KindPerson {
		mine, err := s.store.MyDocumentReads(ctx, sqlcgen.MyDocumentReadsParams{DocumentID: documentID, UserID: actor.ID, Since: month})
		if err != nil {
			return Page{}, fmt.Errorf("read your reads of the page: %w", err)
		}
		for _, r := range mine {
			out.Mine = append(out.Mine, Mine{Via: r.Via, Tool: ToolOf(r.Via), Day: r.Day.Time.Format(time.DateOnly), Reads: r.Count, LastAt: r.LastAt})
		}
	}
	policy, err := s.Policy(ctx)
	if err != nil {
		return Page{}, err
	}
	out.Names = policy.Names
	if out.Feedback, err = s.FeedbackForPage(ctx, actor, documentID, policy.Names); err != nil {
		return Page{}, err
	}
	if policy.Names {
		people, err := s.store.DocumentReadsByPerson(ctx, sqlcgen.DocumentReadsByPersonParams{DocumentID: documentID, Since: month})
		if err != nil {
			return Page{}, fmt.Errorf("read who the page was read for: %w", err)
		}
		out.People = []ForPerson{}
		for _, r := range people {
			out.People = append(out.People, ForPerson{
				Via: r.Via, Tool: ToolOf(r.Via), Reads: r.Reads, LastAt: r.LastAt,
				Person: Person{ID: r.UserID, Name: r.Name, Email: r.Email},
			})
		}
	}
	return out, nil
}

/* ------------------------------------------------------- your week -- */

// Touched is a page one of the caller's tools read or edited.
type Touched struct {
	ID       uuid.UUID      `json:"id"`
	Address  domain.Address `json:"-"`
	Title    string         `json:"title"`
	Count    int64          `json:"count"`
	LastAt   time.Time      `json:"last_at"`
	Location string         `json:"address"`
}

// Tool is one of the caller's AI tools this week: the pages it read and
// the pages it changed.
type Tool struct {
	Via    string    `json:"via"`
	Tool   string    `json:"tool"`
	Reads  int64     `json:"reads"`
	Read   []Touched `json:"read"`
	Edited []Touched `json:"edited"`
}

// Gate says which pages a person may read now: document.Service.Readable,
// the check search confirms its hits with.
type Gate interface {
	Readable(ctx context.Context, actor domain.Actor, ids []uuid.UUID) (map[uuid.UUID]bool, error)
}

// Week is what the caller's own AI tools read and edited in the last seven
// days, a Tool each, the busiest first. Only pages the caller can read now
// are in it, by gate: a page unshared from them since, perhaps renamed or
// moved as well, is not theirs to see, title, address or count.
func (s *Service) Week(ctx context.Context, actor domain.Actor, gate Gate) ([]Tool, error) {
	if actor.Kind != domain.KindPerson {
		return nil, domain.Invalid("only a person's own AI tools are summed up")
	}
	now := s.now().UTC()
	reads, err := s.store.MyAIReads(ctx, sqlcgen.MyAIReadsParams{UserID: actor.ID, Since: day(now.AddDate(0, 0, -6))})
	if err != nil {
		return nil, fmt.Errorf("read what your AI tools read: %w", err)
	}
	edits, err := s.store.MyAIEdits(ctx, sqlcgen.MyAIEditsParams{AuthorID: &actor.ID, Since: now.AddDate(0, 0, -7)})
	if err != nil {
		return nil, fmt.Errorf("read what your AI tools edited: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(reads)+len(edits))
	for _, r := range reads {
		ids = append(ids, r.ID)
	}
	for _, r := range edits {
		ids = append(ids, r.ID)
	}
	readable, err := gate.Readable(ctx, actor, ids)
	if err != nil {
		return nil, fmt.Errorf("check which pages you can read: %w", err)
	}
	byVia := map[string]*Tool{}
	order := []string{}
	get := func(via string) *Tool {
		t, ok := byVia[via]
		if !ok {
			t = &Tool{Via: via, Tool: ToolOf(via), Read: []Touched{}, Edited: []Touched{}}
			byVia[via] = t
			order = append(order, via)
		}
		return t
	}
	for _, r := range reads {
		if !readable[r.ID] {
			continue
		}
		t := get(r.Via)
		t.Reads += r.Reads
		t.Read = append(t.Read, touched(r.ID, string(r.Space), r.Path, r.Slug, r.Title, r.Reads, r.LastAt))
	}
	for _, r := range edits {
		if !readable[r.ID] {
			continue
		}
		via := ""
		if r.Via != nil {
			via = *r.Via
		}
		t := get(via)
		t.Edited = append(t.Edited, touched(r.ID, string(r.Space), r.Path, r.Slug, r.Title, r.Versions, r.LastAt))
	}
	out := make([]Tool, 0, len(order))
	for _, v := range order {
		out = append(out, *byVia[v])
	}
	// The busiest tool first: most pages read, then edited.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && busier(out[j], out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

func busier(a, b Tool) bool {
	if a.Reads != b.Reads {
		return a.Reads > b.Reads
	}
	return len(a.Edited) > len(b.Edited)
}

func touched(id uuid.UUID, space, path, slug, title string, count int64, at time.Time) Touched {
	addr := domain.Address{Space: domain.Space(space), Path: path, Slug: slug}
	return Touched{ID: id, Address: addr, Location: addr.String(), Title: title, Count: count, LastAt: at}
}

func day(t time.Time) pgtype.Date {
	return pgtype.Date{Time: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}
