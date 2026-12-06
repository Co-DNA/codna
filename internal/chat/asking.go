package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// An agent account can be asked (docs/adr/0051). Its responsible people give
// it a page of instructions and a model, and share asking it with people and
// groups; CoDNA then runs it, read only, for whoever asks. Asking is not
// reading: it opens none of the agent's pages.

// NotifyAskable is the inbox notice that someone may now ask an agent.
const NotifyAskable = "agent.askable"

// QuestionsKept is how long an agent's questions and answers are kept for
// its responsible people.
const QuestionsKept = 90 * 24 * time.Hour

// WithSharing is how the chat resolves whom asking an agent is shared with.
func WithSharing(s *sharing.Service) Option { return func(c *Service) { c.sharing = s } }

// AgentAsking is an agent account as its responsible people set it up to be
// asked, and as management sees its month.
type AgentAsking struct {
	AgentID uuid.UUID `json:"agent_id"`
	Slug    string    `json:"slug"`
	Name    string    `json:"name"`
	// Instructions is the page of its instructions; About is that page's
	// first paragraph, which askers' tools are given. Neither is shown to
	// management.
	Instructions *PageRef `json:"instructions"`
	About        string   `json:"about,omitempty"`
	// Model is the model it answers on, nil until one is given; Models are
	// those it may be given, the chat's.
	Model  *string  `json:"model"`
	Models []string `json:"models"`
	// Ready says CoDNA can run it: active, with instructions and a model the
	// chat can still use.
	Ready bool `json:"ready"`
	// Askers are those asking is shared with; AskersCount how many people
	// that is, Everyone counted as every person. Knows is how many pages
	// are shared with it: what askers can learn.
	Askers      []Asker `json:"askers"`
	AskersCount int     `json:"askers_count"`
	Knows       int     `json:"knows"`
	// CapCents is management's monthly cap on asking it, nil for none.
	CapCents *int64    `json:"cap_cents"`
	Month    time.Time `json:"month"`
	// Asks, AskedBy and SpentMicros are its month: how many asks, by how
	// many people, and what they cost. Who asked is not said.
	Asks        int   `json:"asks"`
	AskedBy     int   `json:"asked_by"`
	SpentMicros int64 `json:"spent_micros"`
}

// Asker is a person or group asking an agent is shared with.
type Asker struct {
	Type  string    `json:"type"`
	ID    uuid.UUID `json:"id"`
	Label string    `json:"label"`
	Name  string    `json:"name"`
	At    time.Time `json:"at"`
}

// AgentQuestion is one question an agent was asked and its answer, without
// who asked.
type AgentQuestion struct {
	ID       uuid.UUID `json:"id"`
	Question string    `json:"question"`
	Answer   string    `json:"answer"`
	At       time.Time `json:"at"`
}

// AskableAgent is an agent someone may ask, as their tools are told of it.
type AskableAgent struct {
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	About string `json:"about"`
}

// agentFor is an agent account by id or slug, for its responsible people,
// or for management when manage is set.
func (s *Service) agentFor(ctx context.Context, actor domain.Actor, ref string, manage bool) (sqlcgen.GetAgentRow, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "agent:"))
	params := sqlcgen.GetAgentParams{Slug: &ref}
	if id, err := uuid.Parse(ref); err == nil {
		params = sqlcgen.GetAgentParams{ID: &id}
	}
	row, err := s.store.GetAgent(ctx, params)
	if store.IsNotFound(err) {
		return row, domain.DeniedRead("agent")
	}
	if err != nil {
		return row, fmt.Errorf("load agent: %w", err)
	}
	if manage && actor.IsManagement() {
		return row, nil
	}
	if actor.Kind != domain.KindPerson {
		return row, domain.DeniedRead("agent")
	}
	ok, err := s.store.IsAgentResponsible(ctx, sqlcgen.IsAgentResponsibleParams{AgentID: row.UserID, UserID: actor.ID})
	if err != nil {
		return row, fmt.Errorf("check who answers for it: %w", err)
	}
	if !ok {
		return row, domain.DeniedRead("agent")
	}
	return row, nil
}

// AgentAsking answers how an agent is set up to be asked: for its
// responsible people, whole; for management, without its instructions.
func (s *Service) AgentAsking(ctx context.Context, actor domain.Actor, ref string) (AgentAsking, error) {
	row, err := s.agentFor(ctx, actor, ref, true)
	if err != nil {
		return AgentAsking{}, err
	}
	return s.agentAsking(ctx, row, !actor.IsManagement())
}

func (s *Service) agentAsking(ctx context.Context, row sqlcgen.GetAgentRow, steward bool) (AgentAsking, error) {
	out := AgentAsking{AgentID: row.UserID, Slug: row.Slug, Name: row.Name, Askers: []Asker{}, Month: monthStart(s.now())}
	st, err := s.models.Settings(ctx)
	if err != nil {
		return out, err
	}
	out.Models = chatModels(st)
	set, err := s.store.GetAgentAsking(ctx, row.UserID)
	switch {
	case err == nil:
		out.Model, out.CapCents = set.Model, set.CapCents
		if set.InstructionsID != nil && steward && s.docs != nil {
			if d, err := s.docs.Instructions(ctx, *set.InstructionsID); err == nil {
				out.Instructions = &PageRef{DocumentID: d.ID.String(), Address: d.Address.String(), Title: d.Title, Version: d.Version}
				out.About = d.Description(300)
			}
		}
		out.Ready = row.IsActive && set.InstructionsID != nil && set.Model != nil && slices.Contains(out.Models, *set.Model)
	case !store.IsNotFound(err):
		return out, fmt.Errorf("read how the agent is asked: %w", err)
	}
	askers, err := s.store.AgentAskers(ctx, row.UserID)
	if err != nil {
		return out, fmt.Errorf("read who may ask the agent: %w", err)
	}
	for _, a := range askers {
		label := a.Email
		if a.PrincipalType == "group" {
			label = "group:" + a.Slug
			if a.Slug == "everyone" {
				label = "everyone"
			}
		}
		out.Askers = append(out.Askers, Asker{Type: a.PrincipalType, ID: a.PrincipalID, Label: label, Name: a.Name, At: a.GrantedAt})
	}
	count, err := s.store.CountAgentAskers(ctx, row.UserID)
	if err != nil {
		return out, err
	}
	out.AskersCount = int(count)
	knows, err := s.store.AgentKnowledge(ctx, sqlcgen.AgentKnowledgeParams{PrincipalID: row.UserID, RowLimit: 10000})
	if err != nil {
		return out, err
	}
	out.Knows = len(knows)
	stats, err := s.store.AgentAskStats(ctx, sqlcgen.AgentAskStatsParams{AgentID: &row.UserID, Since: out.Month})
	if err != nil {
		return out, err
	}
	out.Asks, out.AskedBy, out.SpentMicros = int(stats.Asks), int(stats.Askers), stats.CostMicros
	return out, nil
}

// SetAgentAsking gives an agent its instructions and model, by its
// responsible people: a page they may edit, and a model the chat may use;
// nil takes either away, and the agent cannot be asked without both.
// Audited.
func (s *Service) SetAgentAsking(ctx context.Context, actor domain.Actor, ref string, instructions, model *string) (AgentAsking, error) {
	row, err := s.agentFor(ctx, actor, ref, false)
	if err != nil {
		return AgentAsking{}, err
	}
	var pageID *uuid.UUID
	if instructions != nil && strings.TrimSpace(*instructions) != "" {
		if s.docs == nil {
			return AgentAsking{}, domain.Invalid("this server reads no pages")
		}
		d, err := s.docs.Get(ctx, actor, strings.TrimSpace(*instructions))
		if err != nil {
			return AgentAsking{}, err
		}
		if !d.Access.CanWrite {
			return AgentAsking{}, domain.Invalid("the instructions are a page you may edit; %s is not", d.Address)
		}
		if d.Address.Space == domain.SpaceRaw {
			return AgentAsking{}, domain.Invalid("the instructions are a page in the wiki or output, which can be edited; raw cannot")
		}
		pageID = &d.ID
	}
	if model != nil {
		m := strings.TrimSpace(*model)
		model = &m
		if m == "" {
			model = nil
		}
	}
	if model != nil {
		st, err := s.models.Settings(ctx)
		if err != nil {
			return AgentAsking{}, err
		}
		if models := chatModels(st); !slices.Contains(models, *model) {
			return AgentAsking{}, domain.Invalid("%s is not among the chat's models: %s", *model, strings.Join(models, ", "))
		}
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetAgentAsking(ctx, sqlcgen.SetAgentAskingParams{AgentID: row.UserID, InstructionsID: pageID, Model: model}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "agent.asking", User: &row.UserID, Details: map[string]any{
			"agent": row.Slug, "instructions": pageID, "model": model,
		}})
	})
	if err != nil {
		return AgentAsking{}, fmt.Errorf("set how the agent is asked: %w", err)
	}
	return s.agentAsking(ctx, row, true)
}

// ShareAsking lets a person or group (Everyone too) ask an agent, by its
// responsible people. They are told in their inbox; the agent's pages stay
// as closed to them as before. Audited.
func (s *Service) ShareAsking(ctx context.Context, actor domain.Actor, ref, with string) (AgentAsking, error) {
	return s.askers(ctx, actor, ref, with, true)
}

// UnshareAsking stops a person or group asking an agent. Audited.
func (s *Service) UnshareAsking(ctx context.Context, actor domain.Actor, ref, with string) (AgentAsking, error) {
	return s.askers(ctx, actor, ref, with, false)
}

func (s *Service) askers(ctx context.Context, actor domain.Actor, ref, with string, add bool) (AgentAsking, error) {
	row, err := s.agentFor(ctx, actor, ref, false)
	if err != nil {
		return AgentAsking{}, err
	}
	if s.sharing == nil {
		return AgentAsking{}, domain.Invalid("this server shares nothing")
	}
	p, err := s.sharing.ResolvePrincipal(ctx, with)
	if err != nil {
		return AgentAsking{}, err
	}
	if p.Agent {
		return AgentAsking{}, domain.Invalid("an agent asks no agent: share asking with people and groups")
	}
	kind := "user"
	if p.Type == domain.PrincipalGroup {
		kind = "group"
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var n int64
		var err error
		if add {
			n, err = q.AddAgentAsker(ctx, sqlcgen.AddAgentAskerParams{AgentID: row.UserID, PrincipalType: kind, PrincipalID: p.ID, GrantedBy: &actor.ID})
		} else {
			n, err = q.RemoveAgentAsker(ctx, sqlcgen.RemoveAgentAskerParams{AgentID: row.UserID, PrincipalType: kind, PrincipalID: p.ID})
		}
		if err != nil || n == 0 {
			return err
		}
		action := "agent.ask.share"
		if !add {
			action = "agent.ask.unshare"
		}
		if err := audit.Record(ctx, q, actor, audit.Entry{Action: action, User: &row.UserID, Details: map[string]any{
			"agent": row.Slug, "with": p.Label,
		}}); err != nil {
			return err
		}
		if !add {
			return nil
		}
		return s.tellAskable(ctx, q, actor, row, p)
	})
	if err != nil {
		return AgentAsking{}, fmt.Errorf("share asking the agent: %w", err)
	}
	return s.agentAsking(ctx, row, true)
}

// tellAskable tells each person a share reaches that they may ask the
// agent. Everyone has no member rows, so a share with it tells nobody, as
// a share of a page with it does.
func (s *Service) tellAskable(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, row sqlcgen.GetAgentRow, p sharing.Principal) error {
	recipients, err := s.sharing.ExpandPrincipal(ctx, p)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"agent": map[string]any{"id": row.UserID, "slug": row.Slug, "name": row.Name},
		"by":    map[string]any{"id": actor.ID, "email": actor.Email, "name": actor.Name},
		"with":  map[string]any{"type": p.Type, "label": p.Label, "name": p.Name},
	})
	if err != nil {
		return err
	}
	for _, id := range recipients {
		if id == actor.ID {
			continue
		}
		if _, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: id, Type: NotifyAskable,
			SubjectType: "agent", SubjectID: &row.UserID, Payload: payload,
		}); err != nil {
			return err
		}
	}
	return nil
}

// SetAgentCap sets management's monthly cap on asking an agent, in cents;
// nil takes it away. Audited.
func (s *Service) SetAgentCap(ctx context.Context, actor domain.Actor, ref string, cents *int64) (AgentAsking, error) {
	if !actor.IsManagement() {
		return AgentAsking{}, domain.Denied("cap an agent", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	if cents != nil && *cents < 0 {
		return AgentAsking{}, domain.Invalid("a cap is a sum of money, not less than nothing")
	}
	row, err := s.agentFor(ctx, actor, ref, true)
	if err != nil {
		return AgentAsking{}, err
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetAgentCap(ctx, sqlcgen.SetAgentCapParams{AgentID: row.UserID, CapCents: cents}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "agent.cap", User: &row.UserID, Details: map[string]any{
			"agent": row.Slug, "cents": cents,
		}})
	})
	if err != nil {
		return AgentAsking{}, fmt.Errorf("cap the agent: %w", err)
	}
	return s.agentAsking(ctx, row, false)
}

// AgentQuestions answers an agent's responsible people the questions it was
// asked in the last 90 days and its answers, never who asked.
func (s *Service) AgentQuestions(ctx context.Context, actor domain.Actor, ref string) ([]AgentQuestion, error) {
	row, err := s.agentFor(ctx, actor, ref, false)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.AgentQuestions(ctx, sqlcgen.AgentQuestionsParams{AgentID: row.UserID, Since: s.now().Add(-QuestionsKept)})
	if err != nil {
		return nil, fmt.Errorf("read the agent's questions: %w", err)
	}
	out := make([]AgentQuestion, 0, len(rows))
	for _, r := range rows {
		out = append(out, AgentQuestion{ID: r.ID, Question: r.Question, Answer: r.Answer, At: r.CreatedAt})
	}
	return out, nil
}

// Askable answers the agents a person may ask that can be run, each with
// the first paragraph of its instructions: what it knows and when to ask.
func (s *Service) Askable(ctx context.Context, actor domain.Actor) ([]AskableAgent, error) {
	out, _, err := s.askableUpTo(ctx, actor, 0)
	return out, err
}

// MaxListedAgents is the most agents a person is told they may ask, in an
// AI tool's instructions and on the chat's page alike; the rest are counted.
const MaxListedAgents = 20

// AskableListed is the first MaxListedAgents agents the person may ask, by
// name, and how many there are in all.
func (s *Service) AskableListed(ctx context.Context, actor domain.Actor) ([]AskableAgent, int, error) {
	return s.askableUpTo(ctx, actor, MaxListedAgents)
}

// askableUpTo is the agents the person may ask, at most limit of them when
// limit is above 0, each with the first paragraph of its instructions, and
// how many there are in all.
func (s *Service) askableUpTo(ctx context.Context, actor domain.Actor, limit int) ([]AskableAgent, int, error) {
	out := []AskableAgent{}
	if actor.Kind != domain.KindPerson {
		return out, 0, nil
	}
	rows, err := s.store.AgentsAskableBy(ctx, sqlcgen.AgentsAskableByParams{PersonID: actor.ID, GroupIds: actor.GroupIDs})
	if err != nil {
		return nil, 0, fmt.Errorf("read the agents you may ask: %w", err)
	}
	for i, r := range rows {
		if limit > 0 && i == limit {
			break
		}
		a := AskableAgent{Slug: r.Slug, Name: r.Name}
		if r.InstructionsID != nil && s.docs != nil {
			if d, err := s.docs.Instructions(ctx, *r.InstructionsID); err == nil {
				a.About = d.Description(300)
			}
		}
		out = append(out, a)
	}
	return out, len(rows), nil
}

// AskersCount is how many people may ask an agent, for the share dialog's
// warning when a page is shared with it.
func (s *Service) AskersCount(ctx context.Context, agentID uuid.UUID) (int, error) {
	n, err := s.store.CountAgentAskers(ctx, agentID)
	return int(n), err
}
