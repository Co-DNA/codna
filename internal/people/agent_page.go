package people

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// What an agent's responsible people see of it (docs/adr/0021): what it
// knows and who gave it each page, what it wrote, what it read, and who else
// looked through its eyes. They answer for what it can say, so they see all
// of it, in full: anyone who can talk to the agent can draw it out anyway.

// How far back the agent page looks, and how much it lists.
const (
	agentPageLimit    = 500
	agentReadsWindow  = 30 * 24 * time.Hour
	agentToolsWindow  = 14 * 24 * time.Hour
	agentViewsWindow  = 30 * 24 * time.Hour
	AgentActivityKept = 90 * 24 * time.Hour
)

// AgentPage is everything the agent page shows.
type AgentPage struct {
	Agent     Agent
	Knowledge []AgentKnowledge
	Pages     []AgentPageRef
	Reads     []AgentRead
	Tools     []AgentToolDay
	Views     []AgentView
}

// AgentPageRef is a page, by address and title.
type AgentPageRef struct {
	ID        uuid.UUID
	Address   domain.Address
	Title     string
	UpdatedAt time.Time
}

// AgentKnowledge is one page shared with the agent, and who shared it.
type AgentKnowledge struct {
	Page       AgentPageRef
	Permission domain.Permission
	Reason     string
	GrantedAt  time.Time
	// GrantedBy is nil when whoever shared it is gone.
	GrantedBy *Person
}

// AgentRead is a page the agent opened lately.
type AgentRead struct {
	Page   AgentPageRef
	Count  int64
	LastAt time.Time
}

// AgentToolDay is how often it used one tool on one day.
type AgentToolDay struct {
	Day   time.Time
	Tool  string
	Count int64
}

// AgentView is a responsible person who viewed as the agent lately.
type AgentView struct {
	Person   Person
	LastAt   time.Time
	Requests int64
}

// AgentsAnsweredFor is AgentsFor with each agent whole, for the list of a
// person's agents.
func (s *Service) AgentsAnsweredFor(ctx context.Context, actor domain.Actor) ([]Agent, error) {
	mine, err := s.AgentsFor(ctx, actor)
	if err != nil || len(mine) == 0 {
		return mine, err
	}
	out := make([]Agent, 0, len(mine))
	ids := make([]uuid.UUID, 0, len(mine))
	for _, a := range mine {
		row, err := s.agentRow(ctx, a.ID.String())
		if err != nil {
			return nil, err
		}
		out = append(out, agentFrom(row))
		ids = append(ids, a.ID)
	}
	if err := s.fillResponsible(ctx, out, ids); err != nil {
		return nil, err
	}
	return out, nil
}

// AgentPageFor is the agent page, for one of the agent's responsible people.
// Anyone else is told there is no such agent: who answers for what is not
// theirs to learn by probing.
func (s *Service) AgentPageFor(ctx context.Context, actor domain.Actor, ref string, now time.Time) (AgentPage, error) {
	row, err := s.agentForSteward(ctx, actor, ref)
	if err != nil {
		return AgentPage{}, err
	}
	page := AgentPage{Agent: agentFrom(row)}
	agents := []Agent{page.Agent}
	if err := s.fillResponsible(ctx, agents, []uuid.UUID{row.UserID}); err != nil {
		return AgentPage{}, err
	}
	page.Agent = agents[0]

	knowledge, err := s.store.AgentKnowledge(ctx, sqlcgen.AgentKnowledgeParams{PrincipalID: row.UserID, RowLimit: agentPageLimit})
	if err != nil {
		return AgentPage{}, fmt.Errorf("load what it knows: %w", err)
	}
	page.Knowledge = make([]AgentKnowledge, 0, len(knowledge))
	for _, k := range knowledge {
		item := AgentKnowledge{
			Page:       AgentPageRef{ID: k.ID, Address: address(k.Space, k.Path, k.Slug), Title: k.Title},
			Permission: domain.Permission(k.Permission), Reason: k.GrantReason, GrantedAt: k.GrantedAt,
		}
		if k.GrantedByID != nil {
			item.GrantedBy = &Person{ID: *k.GrantedByID, Name: deref(k.GrantedByName), Email: deref(k.GrantedByEmail)}
		}
		page.Knowledge = append(page.Knowledge, item)
	}

	pages, err := s.store.AgentPages(ctx, sqlcgen.AgentPagesParams{CreatedBy: row.UserID, RowLimit: agentPageLimit})
	if err != nil {
		return AgentPage{}, fmt.Errorf("load what it wrote: %w", err)
	}
	page.Pages = make([]AgentPageRef, 0, len(pages))
	for _, p := range pages {
		page.Pages = append(page.Pages, AgentPageRef{ID: p.ID, Address: address(p.Space, p.Path, p.Slug), Title: p.Title, UpdatedAt: p.UpdatedAt})
	}

	reads, err := s.store.AgentReads(ctx, sqlcgen.AgentReadsParams{
		AgentID: row.UserID, Since: day(now.Add(-agentReadsWindow)), RowLimit: agentPageLimit,
	})
	if err != nil {
		return AgentPage{}, fmt.Errorf("load what it read: %w", err)
	}
	page.Reads = make([]AgentRead, 0, len(reads))
	for _, r := range reads {
		page.Reads = append(page.Reads, AgentRead{
			Page:  AgentPageRef{ID: r.ID, Address: address(r.Space, r.Path, r.Slug), Title: r.Title},
			Count: r.Count, LastAt: r.LastAt,
		})
	}

	tools, err := s.store.AgentToolCounts(ctx, sqlcgen.AgentToolCountsParams{UserID: row.UserID, Since: day(now.Add(-agentToolsWindow))})
	if err != nil {
		return AgentPage{}, fmt.Errorf("load how it used its tools: %w", err)
	}
	page.Tools = make([]AgentToolDay, 0, len(tools))
	for _, t := range tools {
		page.Tools = append(page.Tools, AgentToolDay{Day: t.Day.Time, Tool: t.Tool, Count: t.Count})
	}

	views, err := s.store.AgentViews(ctx, sqlcgen.AgentViewsParams{AgentID: row.UserID, Since: now.Add(-agentViewsWindow)})
	if err != nil {
		return AgentPage{}, fmt.Errorf("load who viewed as it: %w", err)
	}
	page.Views = make([]AgentView, 0, len(views))
	for _, v := range views {
		page.Views = append(page.Views, AgentView{Person: Person{ID: v.ID, Name: v.Name, Email: v.Email}, LastAt: v.LastAt, Requests: v.Requests})
	}
	return page, nil
}

// AgentToView is the agent a responsible person may view as: its actor, read
// only, with the person recorded as who is looking.
func (s *Service) AgentToView(ctx context.Context, actor domain.Actor, ref string) (domain.Actor, error) {
	row, err := s.agentForSteward(ctx, actor, ref)
	if err != nil {
		return domain.Actor{}, err
	}
	return domain.Actor{
		ID: row.UserID, Email: agentEmail(row.UserID), Name: row.Name,
		Kind: domain.KindAgent, Via: domain.AuthViewAs, ViewedBy: actor.ID,
	}, nil
}

// agentForSteward loads a live agent the actor answers for; any other, to
// them, does not exist.
func (s *Service) agentForSteward(ctx context.Context, actor domain.Actor, ref string) (sqlcgen.GetAgentRow, error) {
	if actor.Kind != domain.KindPerson {
		return sqlcgen.GetAgentRow{}, domain.DeniedRead("agent")
	}
	row, err := s.agentRow(ctx, ref)
	if err != nil {
		return sqlcgen.GetAgentRow{}, err
	}
	ok, err := s.store.IsAgentResponsible(ctx, sqlcgen.IsAgentResponsibleParams{AgentID: row.UserID, UserID: actor.ID})
	if err != nil {
		return sqlcgen.GetAgentRow{}, fmt.Errorf("check who answers for it: %w", err)
	}
	if !ok {
		return sqlcgen.GetAgentRow{}, domain.DeniedRead("agent")
	}
	return row, nil
}

func address(space sqlcgen.Space, path, slug string) domain.Address {
	return domain.Address{Space: domain.Space(space), Path: path, Slug: slug}
}

func day(t time.Time) pgtype.Date {
	return pgtype.Date{Time: t.UTC().Truncate(24 * time.Hour), Valid: true}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
