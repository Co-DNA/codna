// Package chat is a person's chat (docs/adr/0050): one conversation at a
// time, on the instance's models, within a monthly budget of the person's own.
//
// The chat is an AI tool its person uses, as their Claude connected over MCP
// is. It reaches CoDNA's own MCP tools in this process, as its person, with
// their grants and never more (mcpserver.Session). A tool that only reads
// runs straight away; one that changes anything waits until the person says
// Do it. Every message is recorded with what it cost; what was written never
// is, and management never reads a conversation.
package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/suggest"
)

// Limits on a chat (docs/adr/0050).
const (
	// MaxToolCalls is how many tools one message may call.
	MaxToolCalls = 25
	// MaxContextTokens is how much of the conversation the model is sent
	// with each call, about; the oldest turns are left out first.
	MaxContextTokens = 100_000
	// MaxToolResult is how much of one tool's answer the model is given.
	MaxToolResult = 40_000
	// OldResultChars is how much of a tool's answer, or of a value the
	// model wrote into a call, the model is given again once the person
	// has written since (history.go).
	OldResultChars = 2_000
	// MaxMessage is how long a person's message may be.
	MaxMessage = 20_000
	// ConversationKept is how long a closed conversation is kept.
	ConversationKept = 90 * 24 * time.Hour
)

// settingDefaultBudget is everyone's monthly chat budget, in cents, unless
// management set a person one of their own. 0, the default, turns the chat
// off.
const settingDefaultBudget = "chat.budget_cents"

// Tools opens a session with CoDNA's MCP tools as a person: the MCP server
// in this process (mcpserver.Server.Session).
type Tools interface {
	Session(ctx context.Context, actor domain.Actor, scope string) (*mcp.ClientSession, error)
}

type Service struct {
	store  *store.Store
	models *model.Service
	tools  Tools
	// docs looks up the page a person writes about, as them; nil keeps no
	// page with a message.
	docs *document.Service
	// sharing resolves whom asking an agent is shared with (docs/adr/0051).
	sharing *sharing.Service
	// suggest suggests the change an improvement found (docs/adr/0053).
	suggest *suggest.Service
	// automations reads the automation a change is asked to, as the person,
	// to show what the change does to its script; nil shows the new script.
	automations *automation.Service
	orgName     string
	log         *slog.Logger
	now         func() time.Time

	// answers are the answers this process runs (docs/adr/0070).
	answers *answers
}

type Option func(*Service)

func WithLogger(l *slog.Logger) Option    { return func(s *Service) { s.log = l } }
func WithClock(f func() time.Time) Option { return func(s *Service) { s.now = f } }

// WithOrgName is whose CoDNA this is, for the chat's frame.
func WithOrgName(name string) Option { return func(s *Service) { s.orgName = name } }

// WithDocuments is how the chat looks up the page a person writes about.
func WithDocuments(d *document.Service) Option { return func(s *Service) { s.docs = d } }

// WithAutomations is how the chat reads the automation a change is asked to.
func WithAutomations(a *automation.Service) Option { return func(s *Service) { s.automations = a } }

func New(st *store.Store, models *model.Service, tools Tools, opts ...Option) *Service {
	s := &Service{
		store: st, models: models, tools: tools, log: slog.Default(),
		now:     func() time.Time { return time.Now().UTC() },
		answers: newAnswers(),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// person refuses anyone but a person: management never chats, and an agent
// account is not a person's tool.
func person(actor domain.Actor) error {
	if actor.IsManagement() {
		return domain.Denied("use the chat", domain.Decision{Reason: domain.ReasonManagement})
	}
	if actor.IsAgent() {
		return domain.Denied("use the chat", domain.Decision{Reason: domain.ReasonAgent})
	}
	return nil
}

/* ------------------------------------------------------------- budgets -- */

// Budget is a person's monthly chat budget and what they spent of it.
type Budget struct {
	Cents int64 `json:"cents"`
	// Own says management set this person's budget, in place of the
	// instance's default for everyone.
	Own bool `json:"own"`
	// Group names the group whose budget this is, when it is a group's: the
	// highest of the person's groups' (docs/adr/0050).
	Group       string    `json:"group,omitempty"`
	SpentMicros int64     `json:"spent_micros"`
	Month       time.Time `json:"month"`
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// defaultBudget is everyone's monthly budget in cents, unless their own is set.
func (s *Service) defaultBudget(ctx context.Context) (int64, error) {
	rows, err := s.store.SettingsWithPrefix(ctx, settingDefaultBudget)
	if err != nil {
		return 0, fmt.Errorf("read the chat budget: %w", err)
	}
	for _, r := range rows {
		if r.Key == settingDefaultBudget {
			v, _ := strconv.ParseInt(r.Value, 10, 64)
			return v, nil
		}
	}
	return 0, nil
}

// budgetOf is a person's budget this month (docs/adr/0050): their own, if
// management set one; otherwise the highest budget on any of their groups;
// otherwise the instance's default.
func (s *Service) budgetOf(ctx context.Context, personID uuid.UUID) (Budget, error) {
	b := Budget{Month: monthStart(s.now())}
	own, err := s.store.ChatBudget(ctx, personID)
	switch {
	case err == nil:
		b.Cents, b.Own = own.BudgetCents, true
	case store.IsNotFound(err):
		groups, err := s.store.ChatGroupsOf(ctx, personID)
		if err != nil {
			return Budget{}, fmt.Errorf("read a person's groups: %w", err)
		}
		if g, ok := highestBudget(groups); ok {
			b.Cents, b.Group = *g.BudgetCents, g.Name
		} else if b.Cents, err = s.defaultBudget(ctx); err != nil {
			return Budget{}, err
		}
	default:
		return Budget{}, fmt.Errorf("read a chat budget: %w", err)
	}
	if b.SpentMicros, err = s.store.ChatSpentBy(ctx, sqlcgen.ChatSpentByParams{PersonID: personID, Since: b.Month}); err != nil {
		return Budget{}, fmt.Errorf("read what the chat cost: %w", err)
	}
	return b, nil
}

// refusal is why a person may not send a message now, "" when they may: no
// budget, their month spent, the instance's spent.
func refusal(b Budget, st model.Settings) string {
	month := b.Month.Format("January 2006")
	switch {
	case b.Cents <= 0 && b.Own:
		return "The chat is switched off for you. Management can set you a budget."
	case b.Cents <= 0 && b.Group != "":
		return fmt.Sprintf("The chat is switched off for %s. Management can set a budget.", b.Group)
	case b.Cents <= 0:
		return "No chat budget is set yet. Management sets one."
	case b.SpentMicros >= b.Cents*10000:
		return fmt.Sprintf("Your chat budget for %s is spent.", month)
	case st.BudgetCents <= 0:
		return "This instance has no model budget set yet. Management sets one."
	case st.SpentMicros >= st.BudgetCents*10000:
		return fmt.Sprintf("This instance's model budget for %s is spent.", month)
	}
	return ""
}

// chatModels are the models the chat can use: those the instance allows
// whose provider a chat can talk to, with a key and a known price. The
// instance's default comes first when it is among them, and is the chat's
// default; otherwise the first of them is. Which of them a person may pick
// is modelsFor's to say.
func chatModels(st model.Settings) []string {
	out := []string{}
	for _, m := range st.Allowed {
		p, _, _ := strings.Cut(m, "/")
		if _, ok := st.Keys[p]; !ok || !model.CanConverse(m) {
			continue
		}
		if _, ok := st.Prices[m]; !ok {
			continue
		}
		if m == st.Default {
			out = append([]string{m}, out...)
		} else {
			out = append(out, m)
		}
	}
	return out
}

// Settings is management's view of the chat: everyone's budget, each
// group's model and budget, the people with a budget of their own or who
// spent something this month, and what was spent by person and model.
type Settings struct {
	DefaultBudgetCents int64 `json:"default_budget_cents"`
	// Models are the models a group can be given, the instance's default
	// first.
	Models []string `json:"models"`
	// Providers are the providers the chat can talk to, so a page that
	// says which models to allow need not know.
	Providers []string        `json:"providers"`
	Groups    []GroupSettings `json:"groups"`
	People    []PersonBudget  `json:"people"`
	Uses      []ModelUse      `json:"uses"`
	// Memory is the instance's memory settings (docs/adr/0052).
	Memory MemorySettings `json:"memory"`
	// KeeperOn is whether people's keepers may run (docs/adr/0063).
	KeeperOn bool `json:"keeper_on"`
	// Review is the model Improve proposes and compares with
	// (docs/adr/0053).
	Review ReviewSettings `json:"review"`
	Month  time.Time      `json:"month"`
}

// PersonBudget is a person management set a budget for, or who spent
// something on the chat this month.
type PersonBudget struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email"`
	Name  string    `json:"name"`
	// BudgetCents is their own budget, nil for the default.
	BudgetCents *int64 `json:"budget_cents"`
	// EffectiveCents is the budget they have, and Group the group it comes
	// from when it is a group's.
	EffectiveCents int64  `json:"effective_cents"`
	Group          string `json:"group,omitempty"`
	SpentMicros    int64  `json:"spent_micros"`
	Messages       int    `json:"messages"`
}

// Budgets answers management: the default, everyone with a budget of their
// own, and everyone who spent something this month. Never what anyone wrote.
func (s *Service) Budgets(ctx context.Context, actor domain.Actor) (Settings, error) {
	if !actor.IsManagement() {
		return Settings{}, domain.Denied("read chat budgets", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	out := Settings{Month: monthStart(s.now()), People: []PersonBudget{}}
	var err error
	if out.DefaultBudgetCents, err = s.defaultBudget(ctx); err != nil {
		return Settings{}, err
	}
	own, err := s.store.ChatBudgets(ctx)
	if err != nil {
		return Settings{}, fmt.Errorf("read chat budgets: %w", err)
	}
	spent, err := s.store.ChatSpentByPersonSince(ctx, out.Month)
	if err != nil {
		return Settings{}, fmt.Errorf("read what chats cost: %w", err)
	}
	spentBy := map[uuid.UUID]sqlcgen.ChatSpentByPersonSinceRow{}
	for _, sp := range spent {
		spentBy[sp.PersonID] = sp
	}
	for _, b := range own {
		cents := b.BudgetCents
		sp := spentBy[b.PersonID]
		delete(spentBy, b.PersonID)
		out.People = append(out.People, PersonBudget{ID: b.PersonID, Email: b.Email, Name: b.Name, BudgetCents: &cents,
			SpentMicros: sp.CostMicros, Messages: int(sp.Messages)})
	}
	for id, sp := range spentBy {
		u, err := s.store.GetUser(ctx, id)
		if err != nil {
			continue
		}
		out.People = append(out.People, PersonBudget{ID: u.ID, Email: u.Email, Name: u.Name, SpentMicros: sp.CostMicros, Messages: int(sp.Messages)})
	}
	slices.SortFunc(out.People, func(a, b PersonBudget) int { return strings.Compare(a.Email, b.Email) })
	for i := range out.People {
		b, err := s.budgetOf(ctx, out.People[i].ID)
		if err != nil {
			return Settings{}, err
		}
		out.People[i].EffectiveCents, out.People[i].Group = b.Cents, b.Group
	}
	st, err := s.models.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	out.Models, out.Providers = chatModels(st), slices.Clone(model.ConverseProviders)
	if out.Groups, err = s.groupSettings(ctx, out.Month); err != nil {
		return Settings{}, err
	}
	if out.Uses, err = s.uses(ctx, out.Month); err != nil {
		return Settings{}, err
	}
	if out.KeeperOn, err = s.keeperAllowed(ctx); err != nil {
		return Settings{}, err
	}
	if out.Memory, err = s.memorySettings(ctx); err != nil {
		return Settings{}, err
	}
	if out.Review, err = s.reviewSettings(ctx, st); err != nil {
		return Settings{}, err
	}
	return out, nil
}

// SetDefaultBudget sets everyone's monthly budget, in cents. Management only,
// and audited.
func (s *Service) SetDefaultBudget(ctx context.Context, actor domain.Actor, cents int64) error {
	if !actor.IsManagement() {
		return domain.Denied("set the chat budget", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	if cents < 0 {
		return domain.Invalid("a budget is a sum of money, not less than nothing")
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingDefaultBudget, Value: strconv.FormatInt(cents, 10)}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "chat.budget", Details: map[string]any{"default_cents": cents}})
	})
}

// SetBudget sets one person's monthly budget, in cents, in place of the
// default; nil goes back to the default. Management only, and audited.
func (s *Service) SetBudget(ctx context.Context, actor domain.Actor, who string, cents *int64) (PersonBudget, error) {
	if !actor.IsManagement() {
		return PersonBudget{}, domain.Denied("set a chat budget", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	u, err := s.findPerson(ctx, who)
	if err != nil {
		return PersonBudget{}, err
	}
	if cents != nil && *cents < 0 {
		return PersonBudget{}, domain.Invalid("a budget is a sum of money, not less than nothing")
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		details := map[string]any{"cents": cents}
		if cents == nil {
			if _, err := q.DeleteChatBudget(ctx, u.ID); err != nil {
				return err
			}
		} else if err := q.SetChatBudget(ctx, sqlcgen.SetChatBudgetParams{PersonID: u.ID, BudgetCents: *cents}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "chat.budget", User: &u.ID, Details: details})
	})
	if err != nil {
		return PersonBudget{}, fmt.Errorf("set a chat budget: %w", err)
	}
	b, err := s.budgetOf(ctx, u.ID)
	if err != nil {
		return PersonBudget{}, err
	}
	out := PersonBudget{ID: u.ID, Email: u.Email, Name: u.Name, SpentMicros: b.SpentMicros, EffectiveCents: b.Cents, Group: b.Group}
	if b.Own {
		out.BudgetCents = &b.Cents
	}
	return out, nil
}

// findPerson is a person by id or email.
func (s *Service) findPerson(ctx context.Context, who string) (sqlcgen.User, error) {
	who = strings.TrimSpace(who)
	var (
		u   sqlcgen.User
		err error
	)
	if id, perr := uuid.Parse(who); perr == nil {
		u, err = s.store.GetUser(ctx, id)
	} else {
		u, err = s.store.GetUserByEmail(ctx, strings.ToLower(who))
	}
	if store.IsNotFound(err) {
		return sqlcgen.User{}, domain.Invalid("there is nobody called %s here", who)
	}
	if err != nil {
		return sqlcgen.User{}, err
	}
	if u.Kind != "person" {
		return sqlcgen.User{}, domain.Invalid("%s is not a person: only people chat", who)
	}
	return u, nil
}

/* ---------------------------------------------------------------- state -- */

// State is what the Chat page shows a person.
type State struct {
	// Conversation is the person's latest open conversation, in full.
	Conversation *Conversation `json:"conversation"`
	// Open is all their open conversations, the latest first, Conversation
	// among them (docs/adr/0070, phase 2).
	Open   []OpenOne   `json:"open"`
	Closed []ClosedOne `json:"closed"`
	// Models are those the person may chat with, the instance's first,
	// then those on their own keys as own: references (docs/adr/0072);
	// Model is the one a new message goes to.
	Models []string `json:"models"`
	Model  string   `json:"model"`
	// OwnKeys says the instance lets the person add keys of their own.
	OwnKeys bool   `json:"own_keys"`
	Budget  Budget `json:"budget"`
	// Memory is the person's chat memory (docs/adr/0052): on or off, its
	// page, and what last night changed.
	Memory Memory `json:"memory"`
	// Refusal is why the person cannot send a message now, "" when they can.
	Refusal string `json:"refusal"`
	Busy    bool   `json:"busy"`
	// Agents is the agent accounts the person may ask through the chat
	// (docs/adr/0051), the first MaxListedAgents by name, as their AI tools
	// are told; empty when there are none or the person cannot send now.
	// MoreAgents counts those beyond.
	Agents     []AskableAgent `json:"agents"`
	MoreAgents int            `json:"more_agents,omitempty"`
}

// Conversation is one conversation as its person reads it.
type Conversation struct {
	ID        uuid.UUID  `json:"id"`
	Title     string     `json:"title"`
	Items     []Item     `json:"items"`
	CreatedAt time.Time  `json:"created_at"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
	// Long says the model no longer gets the whole conversation, only its
	// latest part.
	Long bool `json:"long"`
	// State is the conversation's (docs/adr/0070): idle, working, waiting
	// on the person, failed or stopped; StateReason says why it failed or
	// stopped.
	State       string `json:"state"`
	StateReason string `json:"state_reason,omitempty"`
	// Unseen says it failed or stopped since its person last looked.
	Unseen bool `json:"unseen,omitempty"`
	// Parent is the conversation that started it, when it is a sub-session
	// (docs/adr/0070): Name and Mode are then its, and Report what it left
	// when it last ended. Subs is the sub-sessions it started.
	Parent *uuid.UUID `json:"parent,omitempty"`
	Name   string     `json:"name,omitempty"`
	Mode   string     `json:"mode,omitempty"`
	Report *Report    `json:"report,omitempty"`
	Subs   []Sub      `json:"subs,omitempty"`
	// Running is the answer under way in it, when this server runs it:
	// Items end where it began, and following its stream from the start
	// (events after 0) draws the rest. Seq is how many events it has sent.
	Running *Running `json:"running,omitempty"`
}

// Running is an answer under way, to follow.
type Running struct {
	Seq int `json:"seq"`
}

// ClosedOne is a closed conversation in the list beneath.
type ClosedOne struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	ClosedAt  time.Time `json:"closed_at"`
}

// Item is one turn as the page shows it: what the person wrote, or what the
// chat wrote and the tools it called.
type Item struct {
	// ID is the message's, for the Wrong mark on an answer (docs/adr/0052).
	ID    uuid.UUID  `json:"id"`
	Role  string     `json:"role"`
	Text  string     `json:"text"`
	Model string     `json:"model,omitempty"`
	Tools []ToolView `json:"tools,omitempty"`
	// Context is what the person was looking at when they wrote it.
	Context *Context `json:"context,omitempty"`
	// Wrong is the person's mark on an answer, when they made one.
	Wrong *Wrong    `json:"wrong,omitempty"`
	At    time.Time `json:"at"`
}

// Context is what a person was looking at when they wrote: a page, a
// passage of it they selected, or a folder. The page is given by id and
// kept with the title and address it had, looked up as the person, so a
// page they cannot read is never named.
type Context struct {
	DocumentID string `json:"document_id,omitempty"`
	Address    string `json:"address,omitempty"`
	Title      string `json:"title,omitempty"`
	Version    int32  `json:"version,omitempty"`
	// Selection is a passage of the page, at most MaxSelection characters.
	Selection string `json:"selection,omitempty"`
	// Folder is a folder they were in, as space:path ("wiki:hr").
	Folder string `json:"folder,omitempty"`
	// Pages are pages the person pointed the message at: ones they added
	// to raw from the chat, or picked with @.
	Pages []PageRef `json:"pages,omitempty"`
	// Local is the folder on their computer the conversation works in,
	// sent by the desktop app (docs/adr/0071).
	Local *Local `json:"local,omitempty"`
}

// PageRef is a page a message points to, named as the person may see it.
type PageRef struct {
	DocumentID string `json:"document_id"`
	Address    string `json:"address,omitempty"`
	Title      string `json:"title,omitempty"`
	Version    int32  `json:"version,omitempty"`
	// Added says the person added it to raw from the chat, with this
	// message: source material, just given.
	Added bool `json:"added,omitempty"`
}

// MaxSelection is how much of a selected passage goes with a message.
const MaxSelection = 4000

// MaxPages is how many pages one message may point to.
const MaxPages = 10

func (c *Context) empty() bool {
	return c == nil || (c.DocumentID == "" && c.Folder == "" && c.Selection == "" && len(c.Pages) == 0 && c.Local == nil)
}

// note is what the model is told of the context, ahead of the message.
func (c *Context) note() string {
	var b strings.Builder
	switch {
	case c.DocumentID != "":
		fmt.Fprintf(&b, "[Where the person is as they write this: the page %q, %s, version %d. \"This\", \"it\" and \"here\" mean that page. Read it with get_document before answering about it.", c.Title, c.Address, c.Version)
		if c.Selection != "" {
			fmt.Fprintf(&b, " They selected this passage of it, which is what they ask about:\n\n%s\n", c.Selection)
		}
		b.WriteString("]")
	case c.Folder != "":
		fmt.Fprintf(&b, "[Where the person is as they write this: the folder %s. \"Here\" means that folder; list it with list_documents.]", c.Folder)
	case c.Selection != "":
		fmt.Fprintf(&b, "[The person selected this passage, which is what they ask about:\n\n%s\n]", c.Selection)
	}
	var added, picked []string
	for _, p := range c.Pages {
		ref := fmt.Sprintf("%q (%s)", p.Title, p.Address)
		if p.Added {
			added = append(added, ref)
		} else {
			picked = append(picked, ref)
		}
	}
	if len(added) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "[With this message the person added to raw, as source material: %s. Read them with get_document. A recording's page fills in once it is transcribed.]", strings.Join(added, ", "))
	}
	if len(picked) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "[The person points this message at these pages: %s. Read them with get_document.]", strings.Join(picked, ", "))
	}
	if c.Local != nil {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "[Written from the folder %q on the person's computer: \"here\" and \"this\" mean that folder, unless a page is named.]", c.Local.Name)
	}
	return b.String()
}

// The states a tool call shows.
const (
	ToolRunning  = "running"
	ToolDone     = "done"
	ToolRefused  = "refused"
	ToolWaiting  = "waiting"
	ToolDeclined = "declined"
)

// ToolView is a tool call as the person sees it: one plain sentence.
type ToolView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Sentence string `json:"sentence"`
	// Asks says it changes something, so it waits for the person.
	Asks  bool   `json:"asks"`
	State string `json:"state"`
	// Page is the page the call read, or changed when Changed says so, as
	// the person may see it: the answer's sources.
	Page    *PageRef `json:"page,omitempty"`
	Changed bool     `json:"changed,omitempty"`
	// Preview is what a change waiting for the person would do.
	Preview *Preview `json:"preview,omitempty"`
	// Input is what a call handed to the desktop app was given, for the
	// app to run it in the folder (docs/adr/0071): only for those.
	Input json.RawMessage `json:"input,omitempty"`
}

// State answers the Chat page.
func (s *Service) State(ctx context.Context, actor domain.Actor) (State, error) {
	if err := person(actor); err != nil {
		return State{}, err
	}
	st, err := s.models.Settings(ctx)
	if err != nil {
		return State{}, err
	}
	out := State{Open: []OpenOne{}, Closed: []ClosedOne{}, Agents: []AskableAgent{}, OwnKeys: st.OwnKeys}
	c, err := s.choices(ctx, actor, st)
	if err != nil {
		return State{}, err
	}
	// The instance's models are listed even while a budget refuses them,
	// so the page can say so; a new message goes to one that may answer.
	out.Models = append(slices.Clone(c.instanceAll), c.own...)
	if usable := c.all(); len(usable) > 0 {
		out.Model = c.start(usable)
	} else if len(out.Models) > 0 {
		out.Model = out.Models[0]
	}
	if out.Budget, err = s.budgetOf(ctx, actor.ID); err != nil {
		return State{}, err
	}
	if out.Memory, err = s.MemoryOf(ctx, actor); err != nil {
		return State{}, err
	}
	// The instance's refusal stands only where no own key answers instead.
	if len(c.own) == 0 {
		out.Refusal = c.refusal
	}
	if out.Refusal == "" && len(out.Models) == 0 {
		out.Refusal = "No model is ready for the chat yet. Management allows one and adds its provider's key."
		if st.OwnKeys {
			out.Refusal = "No model is ready for the chat yet. Add a key of your own in Settings, or management allows one."
		}
	}
	// An ask is paid from the person's chat budget: with no message the
	// instance's models may answer, there is no agent to ask either.
	if c.refusal == "" && len(c.instanceAll) > 0 {
		agents, all, err := s.AskableListed(ctx, actor)
		if err != nil {
			return State{}, err
		}
		out.Agents, out.MoreAgents = agents, all-len(agents)
	}

	row, err := s.store.OpenChatConversation(ctx, actor.ID)
	switch {
	case err == nil:
		c, err := s.view(ctx, actor, row)
		if err != nil {
			return State{}, err
		}
		out.Conversation = &c
		out.Busy = c.State == StateWorking
	case !store.IsNotFound(err):
		return State{}, fmt.Errorf("read the conversation: %w", err)
	}
	open, err := s.store.OpenChatConversations(ctx, actor.ID)
	if err != nil {
		return State{}, fmt.Errorf("read open conversations: %w", err)
	}
	subs, err := s.store.OpenSubSessions(ctx, actor.ID)
	if err != nil {
		return State{}, fmt.Errorf("read open sub-sessions: %w", err)
	}
	byParent := map[uuid.UUID][]Sub{}
	for _, c := range subs {
		byParent[*c.ParentID] = append(byParent[*c.ParentID], s.sub(c))
	}
	for _, c := range open {
		state, reason := s.stateOf(c)
		out.Open = append(out.Open, OpenOne{ID: c.ID, Title: c.Title, State: state, StateReason: reason, Unseen: unseen(c, state), Asking: asking(c, state), CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, Subs: byParent[c.ID]})
	}
	closed, err := s.store.ClosedChatConversations(ctx, actor.ID)
	if err != nil {
		return State{}, fmt.Errorf("read closed conversations: %w", err)
	}
	for _, c := range closed {
		out.Closed = append(out.Closed, ClosedOne{ID: c.ID, Title: c.Title, CreatedAt: c.CreatedAt, ClosedAt: *c.ClosedAt})
	}
	return out, nil
}

// Closed answers one of the person's conversations, to read: a closed one,
// or since docs/adr/0070 an open one too.
func (s *Service) Closed(ctx context.Context, actor domain.Actor, id uuid.UUID) (Conversation, error) {
	if err := person(actor); err != nil {
		return Conversation{}, err
	}
	row, err := s.store.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: id, OwnerID: actor.ID})
	if store.IsNotFound(err) {
		return Conversation{}, domain.DeniedRead("conversation")
	}
	if err != nil {
		return Conversation{}, fmt.Errorf("read a conversation: %w", err)
	}
	return s.view(ctx, actor, row)
}

// StartOver closes the latest open conversation; the next message without
// a conversation named opens a new one.
func (s *Service) StartOver(ctx context.Context, actor domain.Actor) error {
	return s.Close(ctx, actor, uuid.Nil)
}

// Leaving deletes a person's conversations as their account is switched off
// (docs/adr/0050); what they spent stays on record.
func Leaving(ctx context.Context, q *sqlcgen.Queries, personID uuid.UUID) error {
	if _, err := q.DeleteChatConversationsOf(ctx, personID); err != nil {
		return err
	}
	// Their memory goes with them, not to whoever gets their pages
	// (docs/adr/0052): its page is deleted, to be purged at once.
	mem, err := q.GetChatMemory(ctx, personID)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if mem.DocumentID != nil {
		if _, err := q.SoftDeleteDocument(ctx, sqlcgen.SoftDeleteDocumentParams{ID: *mem.DocumentID, Retention: pgtype.Interval{Valid: true}}); err != nil && !store.IsNotFound(err) {
			return err
		}
	}
	return q.DeleteChatMemory(ctx, personID)
}

// view is a conversation as its person reads it, a change that waits for
// them with what it would do.
func (s *Service) view(ctx context.Context, actor domain.Actor, row sqlcgen.ChatConversation) (Conversation, error) {
	rows, err := s.store.ChatMessages(ctx, row.ID)
	if err != nil {
		return Conversation{}, fmt.Errorf("read the conversation: %w", err)
	}
	msgs := make([]stored, 0, len(rows))
	for _, r := range rows {
		m, err := fromRow(r)
		if err != nil {
			return Conversation{}, err
		}
		msgs = append(msgs, m)
	}
	w := readWaiting(row.Waiting)
	c := Conversation{ID: row.ID, Title: row.Title, CreatedAt: row.CreatedAt, ClosedAt: row.ClosedAt}
	c.State, c.StateReason = s.stateOf(row)
	c.Unseen = unseen(row, c.State)
	if row.ParentID != nil {
		sub := s.sub(row)
		c.Parent, c.Name, c.Mode, c.Report = row.ParentID, row.Name, row.Mode, sub.Report
	} else {
		subs, err := s.store.SubSessions(ctx, &row.ID)
		if err != nil {
			return Conversation{}, fmt.Errorf("read the sub-sessions: %w", err)
		}
		for _, sc := range subs {
			c.Subs = append(c.Subs, s.sub(sc))
		}
	}
	if a := s.running(row.ID); a != nil && c.State == StateWorking {
		// What the answer has written so far comes from following it.
		c.Running = &Running{Seq: a.seq()}
		for len(msgs) > 0 && msgs[len(msgs)-1].Seq > a.base {
			msgs = msgs[:len(msgs)-1]
		}
	}
	c.Items = items(msgs, w, func(call model.Block) *Preview { return s.preview(ctx, actor, call) })
	_, cut := fit(trimmed(msgs))
	c.Long = cut
	return c, nil
}

// stored is a message as kept: what was said, by which model.
type stored struct {
	model.Message
	ID      uuid.UUID
	Seq     int32
	Model   string
	Context *Context
	Wrong   *Wrong
	At      time.Time
}

func fromRow(r sqlcgen.ChatMessage) (stored, error) {
	var blocks []model.Block
	if err := json.Unmarshal(r.Content, &blocks); err != nil {
		return stored{}, fmt.Errorf("read a message: %w", err)
	}
	m := stored{Message: model.Message{Role: r.Role, Blocks: blocks}, ID: r.ID, Seq: r.Seq, Model: r.Model, At: r.CreatedAt}
	if len(r.Wrong) > 0 {
		var w Wrong
		if json.Unmarshal(r.Wrong, &w) == nil {
			m.Wrong = &w
		}
	}
	if len(r.Context) > 0 {
		var c Context
		if json.Unmarshal(r.Context, &c) == nil && !c.empty() {
			m.Context = &c
		}
	}
	return m, nil
}

// items are the turns the page shows, each tool call with how it went and
// the page it read or changed; a call that waits, with preview's account of
// what it would do, when preview is given.
func items(msgs []stored, w *waiting, preview func(model.Block) *Preview) []Item {
	results := map[string]model.Block{}
	for _, m := range msgs {
		for _, b := range m.Blocks {
			if b.Type == model.BlockToolResult {
				results[b.ID] = b
			}
		}
	}
	asked := map[string]bool{}
	if w != nil {
		for id, r := range w.Results {
			results[id] = r
		}
		for _, c := range w.Calls {
			if _, held := w.Sessions[c.ID]; held {
				continue
			}
			if w.Device[c.ID] {
				continue
			}
			if _, done := w.Results[c.ID]; !done {
				asked[c.ID] = true
			}
		}
	}
	out := []Item{}
	for _, m := range msgs {
		var text strings.Builder
		var tools []ToolView
		for _, b := range m.Blocks {
			switch b.Type {
			case model.BlockText:
				if text.Len() > 0 && b.Text != "" {
					text.WriteString("\n\n")
				}
				text.WriteString(b.Text)
			case model.BlockToolUse:
				if b.Name == moreToolsName {
					continue // turning tools on is the chat's own business
				}
				v := ToolView{ID: b.ID, Name: b.Name, Sentence: Describe(b.Name, b.Input), State: ToolDone}
				switch r, ok := results[b.ID]; {
				case asked[b.ID]:
					v.State, v.Asks = ToolWaiting, true
					if preview != nil {
						v.Preview = preview(b)
					}
				case w != nil && w.devicePending(b.ID):
					// Handed to the desktop app, which runs it in the
					// folder and answers (docs/adr/0071).
					v.State, v.Input, v.Asks = ToolLocal, b.Input, localAsks[b.Name]
				case w != nil && !ok && w.Sessions[b.ID].IDs != nil:
					// Waits for sub-sessions, not for the person.
					v.State = ToolRunning
				case !ok:
					v.State = ToolRefused
				case r.Text == declinedText || r.Text == unansweredText || r.Text == localUnansweredText:
					v.State, v.Asks = ToolDeclined, true
				case r.IsError:
					v.State = ToolRefused
				default:
					v.Page, v.Changed = keptOf(r)
				}
				tools = append(tools, v)
			}
		}
		if text.Len() == 0 && len(tools) == 0 {
			continue
		}
		out = append(out, Item{ID: m.ID, Role: m.Role, Text: text.String(), Model: m.Model, Tools: tools, Context: m.Context, Wrong: m.Wrong, At: m.At})
	}
	return out
}

/* -------------------------------------------------------------- waiting -- */

// waiting is a turn the person has been asked about: every tool call the
// model made in it, in order, and the results of those already run or
// decided. Once every call has a result, the turn goes on.
type waiting struct {
	Calls   []model.Block          `json:"calls"`
	Results map[string]model.Block `json:"results"`
	Model   string                 `json:"model"`
	// Count is how many tools the message has called so far.
	Count int `json:"count"`
	// Sessions is the calls of wait_sessions that wait for sub-sessions,
	// by call: the turn goes on when they have ended (docs/adr/0070).
	Sessions map[string]sessionWait `json:"sessions,omitempty"`
	// Device is the calls handed to the desktop app to run in the person's
	// folder: the turn goes on when it has answered them (docs/adr/0071).
	Device map[string]bool `json:"device,omitempty"`
}

func readWaiting(raw []byte) *waiting {
	if len(raw) == 0 {
		return nil
	}
	var w waiting
	if json.Unmarshal(raw, &w) != nil || len(w.Calls) == 0 {
		return nil
	}
	if w.Results == nil {
		w.Results = map[string]model.Block{}
	}
	return &w
}

// What a tool call the person was asked about answers the model when they
// said Don't, or wrote again instead of deciding.
const (
	declinedText   = "The person chose not to do this. Do not try another way to do the same thing; ask them what they want instead."
	unansweredText = "The person did not decide on this and wrote a new message instead, so it was not done."
)
