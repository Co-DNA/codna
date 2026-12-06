package people

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Agents (docs/adr/0021). An agent built elsewhere is a member of the
// instance in its own right: it connects over MCP as a service account at the
// identity provider, reads what its responsible people shared with it, and
// writes its own pages in output. Making one, naming who answers for it and
// ending it are management's, like everything else about who is here.

// Notification types raised for the person an agent change is about. Being
// made responsible for an agent widens what someone answers for, and soon
// what they can read, so they are told, as they are told of a group.
const (
	NotifyAgentResponsibleAdded   = "agent.responsible_added"
	NotifyAgentResponsibleRemoved = "agent.responsible_removed"
)

// Agent is an agent as management sees it.
type Agent struct {
	ID          uuid.UUID
	Slug        string
	Name        string
	Description string
	Active      bool
	// Subject is its service account's subject at the identity provider.
	Subject     string
	Responsible []Person
	CreatedAt   time.Time
	// LastUsedAt is when it last called CoDNA; nil until it first does.
	LastUsedAt *time.Time
}

// AgentInput is what making an agent takes.
type AgentInput struct {
	Slug        string
	Name        string
	Description string
	Subject     string
	// Responsible are people, by email or id.
	Responsible []string
}

// AgentChange changes what is given and leaves the rest.
type AgentChange struct {
	Name        *string
	Description *string
	Active      *bool
}

var agentSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$`)

// agentEmail is the address an agent's users row carries. The column is
// required and unique; .invalid is reserved, so nothing can ever be mailed to
// it, and nothing is: an agent has no inbox.
func agentEmail(id uuid.UUID) string { return id.String() + "@agents.invalid" }

// CreateAgent makes an agent and links its service account. Management only.
func (s *Service) CreateAgent(ctx context.Context, actor domain.Actor, in AgentInput) (Agent, error) {
	if err := requireManagement(actor, "make an agent"); err != nil {
		return Agent{}, err
	}
	if s.issuer == "" {
		return Agent{}, domain.Invalid("an agent signs in through the identity provider, and this instance has none: " +
			"set CODNA_OIDC_ISSUER, and make the agent a service account there")
	}
	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	if !agentSlug.MatchString(slug) {
		return Agent{}, domain.Invalid("an agent's slug is 2 to 40 of a-z, 0-9 and -, starting and ending with a letter or digit: %q is not", in.Slug)
	}
	name, err := agentName(in.Name)
	if err != nil {
		return Agent{}, err
	}
	description, err := agentDescription(in.Description)
	if err != nil {
		return Agent{}, err
	}
	subject := strings.TrimSpace(in.Subject)
	if subject == "" {
		return Agent{}, domain.Invalid("an agent needs the subject of its service account at the identity provider")
	}
	responsible, err := s.activePeople(ctx, in.Responsible)
	if err != nil {
		return Agent{}, err
	}
	linked, err := s.store.SubjectLinked(ctx, sqlcgen.SubjectLinkedParams{Issuer: s.issuer, Subject: subject})
	if err != nil {
		return Agent{}, fmt.Errorf("check the subject: %w", err)
	}
	if linked {
		return Agent{}, domain.Conflict("subject %s is already linked to someone here", subject)
	}

	id := domain.NewID()
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.CreateAgentUser(ctx, sqlcgen.CreateAgentUserParams{ID: id, Email: agentEmail(id), Name: name}); err != nil {
			return err
		}
		if _, err := q.CreateAgent(ctx, sqlcgen.CreateAgentParams{UserID: id, Slug: slug, Description: description}); err != nil {
			return err
		}
		if err := q.LinkAgentIdentity(ctx, sqlcgen.LinkAgentIdentityParams{
			ID: domain.NewID(), UserID: id, Issuer: s.issuer, Subject: subject,
		}); err != nil {
			return err
		}
		for _, p := range responsible {
			if err := q.AddAgentResponsible(ctx, sqlcgen.AddAgentResponsibleParams{AgentID: id, UserID: p.ID}); err != nil {
				return err
			}
			if err := notifyAgent(ctx, q, p.ID, NotifyAgentResponsibleAdded, id, slug, name); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "agent.create", User: &id,
			Details: map[string]any{"slug": slug, "subject": subject, "responsible": idsOf(responsible)},
		})
	})
	if store.IsUniqueViolation(err) {
		return Agent{}, domain.Conflict("an agent called %q already exists", slug)
	}
	if err != nil {
		return Agent{}, fmt.Errorf("make agent: %w", err)
	}
	return s.Agent(ctx, actor, id.String())
}

// Agents lists the live agents. Management only.
func (s *Service) Agents(ctx context.Context, actor domain.Actor) ([]Agent, error) {
	if err := requireManagement(actor, "list agents"); err != nil {
		return nil, err
	}
	rows, err := s.store.ListAgents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	out := make([]Agent, 0, len(rows))
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		out = append(out, agentFrom(sqlcgen.GetAgentRow(r)))
		ids = append(ids, r.UserID)
	}
	if err := s.fillResponsible(ctx, out, ids); err != nil {
		return nil, err
	}
	return out, nil
}

// Agent is one live agent, by id or slug. Management only.
func (s *Service) Agent(ctx context.Context, actor domain.Actor, ref string) (Agent, error) {
	if err := requireManagement(actor, "read an agent"); err != nil {
		return Agent{}, err
	}
	row, err := s.agentRow(ctx, ref)
	if err != nil {
		return Agent{}, err
	}
	out := []Agent{agentFrom(row)}
	if err := s.fillResponsible(ctx, out, []uuid.UUID{row.UserID}); err != nil {
		return Agent{}, err
	}
	return out[0], nil
}

// UpdateAgent renames, redescribes, disables or enables an agent. Disabling
// stops its token at once: every call resolves it afresh. Management only.
func (s *Service) UpdateAgent(ctx context.Context, actor domain.Actor, ref string, change AgentChange) (Agent, error) {
	if err := requireManagement(actor, "change an agent"); err != nil {
		return Agent{}, err
	}
	row, err := s.agentRow(ctx, ref)
	if err != nil {
		return Agent{}, err
	}
	details := map[string]any{}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if change.Name != nil {
			name, err := agentName(*change.Name)
			if err != nil {
				return err
			}
			if err := q.UpdateAgentName(ctx, sqlcgen.UpdateAgentNameParams{ID: row.UserID, Name: name}); err != nil {
				return err
			}
			details["name"] = name
		}
		if change.Description != nil {
			description, err := agentDescription(*change.Description)
			if err != nil {
				return err
			}
			if err := q.UpdateAgentDescription(ctx, sqlcgen.UpdateAgentDescriptionParams{UserID: row.UserID, Description: description}); err != nil {
				return err
			}
			details["description"] = true
		}
		if change.Active != nil && *change.Active != row.IsActive {
			if err := q.SetAgentActive(ctx, sqlcgen.SetAgentActiveParams{ID: row.UserID, IsActive: *change.Active}); err != nil {
				return err
			}
			if !*change.Active {
				// Nothing is left to hear what it asked (docs/adr/0045).
				if err := q.WithdrawQuestionsAskedBy(ctx, &row.UserID); err != nil {
					return err
				}
			}
			details["active"] = *change.Active
		}
		if len(details) == 0 {
			return nil
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "agent.update", User: &row.UserID, Details: details})
	})
	if err != nil {
		return Agent{}, err
	}
	return s.Agent(ctx, actor, row.UserID.String())
}

// SetAgentResponsible makes people the whole list of who answers for an
// agent. Each person added or taken off is told. Management only.
func (s *Service) SetAgentResponsible(ctx context.Context, actor domain.Actor, ref string, people []string) (Agent, error) {
	if err := requireManagement(actor, "name who answers for an agent"); err != nil {
		return Agent{}, err
	}
	row, err := s.agentRow(ctx, ref)
	if err != nil {
		return Agent{}, err
	}
	want, err := s.activePeople(ctx, people)
	if err != nil {
		return Agent{}, err
	}
	current, err := s.store.AgentResponsible(ctx, []uuid.UUID{row.UserID})
	if err != nil {
		return Agent{}, fmt.Errorf("load who answers for it: %w", err)
	}
	had := map[uuid.UUID]bool{}
	for _, c := range current {
		had[c.ID] = true
	}
	keep := map[uuid.UUID]bool{}
	for _, p := range want {
		keep[p.ID] = true
	}

	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var added, removed []uuid.UUID
		for _, p := range want {
			if had[p.ID] {
				continue
			}
			if err := q.AddAgentResponsible(ctx, sqlcgen.AddAgentResponsibleParams{AgentID: row.UserID, UserID: p.ID}); err != nil {
				return err
			}
			if err := notifyAgent(ctx, q, p.ID, NotifyAgentResponsibleAdded, row.UserID, row.Slug, row.Name); err != nil {
				return err
			}
			added = append(added, p.ID)
		}
		for _, c := range current {
			if keep[c.ID] {
				continue
			}
			if _, err := q.RemoveAgentResponsible(ctx, sqlcgen.RemoveAgentResponsibleParams{AgentID: row.UserID, UserID: c.ID}); err != nil {
				return err
			}
			if err := notifyAgent(ctx, q, c.ID, NotifyAgentResponsibleRemoved, row.UserID, row.Slug, row.Name); err != nil {
				return err
			}
			removed = append(removed, c.ID)
		}
		if len(added)+len(removed) == 0 {
			return nil
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "agent.responsible", User: &row.UserID,
			Details: map[string]any{"added": added, "removed": removed},
		})
	})
	if err != nil {
		return Agent{}, fmt.Errorf("name who answers for the agent: %w", err)
	}
	return s.Agent(ctx, actor, row.UserID.String())
}

// DeleteAgent ends an agent: it is disabled, its service account unlinked so
// it can never sign in as it again, and what it wrote handed to a person, by
// the transfer a departing person's pages go through. All of it in one
// transaction: an agent is never gone with its pages left behind. The row
// stays, so its grants and its pages' history keep a name. Management only.
func (s *Service) DeleteAgent(ctx context.Context, actor domain.Actor, ref, transferTo string) error {
	if err := requireManagement(actor, "delete an agent"); err != nil {
		return err
	}
	row, err := s.agentRow(ctx, ref)
	if err != nil {
		return err
	}
	if strings.TrimSpace(transferTo) == "" {
		return domain.Invalid("say who gets what %s wrote: transfer_to, a person here", row.Name)
	}
	to, err := s.resolvePerson(ctx, transferTo)
	if err != nil {
		return err
	}
	if !to.IsActive {
		return domain.Invalid("%s is deactivated; hand %s's pages to someone who can sign in", to.Email, row.Name)
	}
	from, err := s.store.GetUser(ctx, row.UserID)
	if err != nil {
		return fmt.Errorf("load agent: %w", err)
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetAgentActive(ctx, sqlcgen.SetAgentActiveParams{ID: row.UserID, IsActive: false}); err != nil {
			return err
		}
		if err := q.WithdrawQuestionsAskedBy(ctx, &row.UserID); err != nil {
			return err
		}
		moved, err := moveOwned(ctx, q, actor, from, to, TransferOptions{Documents: true})
		if err != nil {
			return fmt.Errorf("hand its pages to %s: %w", to.Email, err)
		}
		if _, err := q.UnlinkIdentities(ctx, row.UserID); err != nil {
			return err
		}
		if err := q.DeleteAgent(ctx, row.UserID); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "agent.delete", User: &row.UserID,
			Details: map[string]any{"slug": row.Slug, "transfer_to": to.ID, "documents": moved.Documents},
		})
	})
	if err != nil {
		return fmt.Errorf("delete agent: %w", err)
	}
	return nil
}

// AgentsFor are the agents a person answers for: the ones they may share
// with. A person's own question, not management's.
func (s *Service) AgentsFor(ctx context.Context, actor domain.Actor) ([]Agent, error) {
	if actor.Kind != domain.KindPerson {
		return nil, nil
	}
	rows, err := s.store.AgentsResponsibleFor(ctx, actor.ID)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	out := make([]Agent, 0, len(rows))
	for _, r := range rows {
		out = append(out, Agent{ID: r.UserID, Slug: r.Slug, Name: r.Name, Description: r.Description, Active: r.IsActive})
	}
	return out, nil
}

func (s *Service) agentRow(ctx context.Context, ref string) (sqlcgen.GetAgentRow, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "agent:"))
	params := sqlcgen.GetAgentParams{Slug: &ref}
	if id, err := uuid.Parse(ref); err == nil {
		params = sqlcgen.GetAgentParams{ID: &id}
	}
	row, err := s.store.GetAgent(ctx, params)
	if store.IsNotFound(err) {
		return sqlcgen.GetAgentRow{}, domain.DeniedRead("agent")
	}
	if err != nil {
		return sqlcgen.GetAgentRow{}, fmt.Errorf("load agent: %w", err)
	}
	return row, nil
}

func (s *Service) fillResponsible(ctx context.Context, agents []Agent, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.store.AgentResponsible(ctx, ids)
	if err != nil {
		return fmt.Errorf("load who answers for them: %w", err)
	}
	for i := range agents {
		agents[i].Responsible = []Person{}
		for _, r := range rows {
			if r.AgentID == agents[i].ID {
				agents[i].Responsible = append(agents[i].Responsible, Person{ID: r.ID, Name: r.Name, Email: r.Email})
			}
		}
	}
	return nil
}

// activePeople resolves who will answer for an agent: active people, each
// once.
func (s *Service) activePeople(ctx context.Context, refs []string) ([]Person, error) {
	out := []Person{}
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		u, err := s.resolvePerson(ctx, ref)
		if err != nil {
			return nil, err
		}
		if !u.IsActive {
			return nil, domain.Invalid("%s is deactivated, and cannot answer for an agent", u.Email)
		}
		if slices.ContainsFunc(out, func(p Person) bool { return p.ID == u.ID }) {
			continue
		}
		out = append(out, Person{ID: u.ID, Name: u.Name, Email: u.Email})
	}
	return out, nil
}

func agentFrom(r sqlcgen.GetAgentRow) Agent {
	a := Agent{
		ID: r.UserID, Slug: r.Slug, Name: r.Name, Description: r.Description,
		Active: r.IsActive, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt,
	}
	if r.Subject != nil {
		a.Subject = *r.Subject
	}
	return a
}

func agentName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", domain.Invalid("an agent needs a name, so people can tell it apart")
	}
	if len([]rune(name)) > 100 {
		return "", domain.Invalid("that name is too long: 100 characters at most")
	}
	return name, nil
}

func agentDescription(d string) (string, error) {
	d = strings.TrimSpace(d)
	if len([]rune(d)) > 1000 {
		return "", domain.Invalid("that description is too long: 1000 characters at most")
	}
	return d, nil
}

func idsOf(people []Person) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(people))
	for _, p := range people {
		out = append(out, p.ID)
	}
	return out
}

func notifyAgent(ctx context.Context, q *sqlcgen.Queries, userID uuid.UUID, kind string, agentID uuid.UUID, slug, name string) error {
	payload, err := json.Marshal(map[string]any{
		"agent": map[string]any{"id": agentID, "slug": slug, "name": name},
		"by":    "management",
	})
	if err != nil {
		return err
	}
	_, err = q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: userID, Type: kind,
		SubjectType: "agent", SubjectID: &agentID, Payload: payload,
	})
	return err
}
