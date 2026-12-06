// Package sharing grants and revokes access, and proposes what else a
// recipient is likely to need.
package sharing

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Principal is who access is granted to.
type Principal struct {
	Type  domain.PrincipalType
	ID    uuid.UUID
	Label string // email or group slug, for display and audit
	// Name is what people call them: a person's name, or a group's ("Ops
	// team" rather than "ops-team"). Empty when not known.
	Name string
	// Agent marks an agent (adr/0021): a user principal, labelled
	// agent:<slug>, that only its responsible people share with, and only
	// to read.
	Agent bool
	// Responsible is, for an agent, who answers for it -- as far as the
	// asker may know: themself, and the people they could already name when
	// sharing (people.Known). Filled in by ListAccess only.
	Responsible []Named
}

// Named is a person as a share list shows them: by name, else by email.
type Named struct {
	ID   uuid.UUID
	Name string
}

func (p Principal) AclKey() domain.AclKey { return domain.NewAclKey(p.Type, p.ID) }

// Ref is how a principal is written back to whoever asked: an email address,
// or group:slug -- the form a share takes.
func (p Principal) Ref() string {
	if p.Type == domain.PrincipalGroup {
		return "group:" + p.Label
	}
	return p.Label // an email, or agent:<slug>
}

func agentPrincipal(id uuid.UUID, slug, name string) Principal {
	return Principal{Type: domain.PrincipalUser, ID: id, Label: "agent:" + slug, Name: name, Agent: true}
}

// ResolvePrincipal accepts the forms a person or an agent would actually type:
// an email address, a user id, "group:ops", a group id, "everyone", or
// "agent:support-bot" for an agent (adr/0021).
//
// Ambiguity is resolved by checking for the explicit "group:" prefix first, so
// a group whose slug happens to look like an email cannot shadow a user. Only
// people and groups resolve: management is never shared with.
func (s *Service) ResolvePrincipal(ctx context.Context, ref string) (Principal, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Principal{}, domain.Invalid("no principal given")
	}
	if strings.EqualFold(ref, "everyone") {
		return s.resolveGroup(ctx, "everyone")
	}

	if rest, ok := strings.CutPrefix(ref, "group:"); ok {
		return s.resolveGroup(ctx, rest)
	}
	if rest, ok := strings.CutPrefix(ref, "agent:"); ok {
		a, err := s.store.GetAgentBySlug(ctx, strings.ToLower(strings.TrimSpace(rest)))
		if store.IsNotFound(err) {
			return Principal{}, domain.Invalid("no agent %q", rest)
		}
		if err != nil {
			return Principal{}, fmt.Errorf("resolve agent: %w", err)
		}
		return agentPrincipal(a.UserID, a.Slug, a.Name), nil
	}

	if id, err := uuid.Parse(ref); err == nil {
		if u, err := s.store.GetUser(ctx, id); err == nil {
			if u.Kind == string(domain.KindAgent) {
				return s.resolveAgentByID(ctx, u)
			}
			if u.Kind != string(domain.KindPerson) {
				return Principal{}, domain.Invalid("no user or group with id %s", ref)
			}
			return Principal{Type: domain.PrincipalUser, ID: u.ID, Label: u.Email, Name: u.Name}, nil
		} else if !store.IsNotFound(err) {
			return Principal{}, fmt.Errorf("resolve user: %w", err)
		}
		if g, err := s.store.GetGroup(ctx, id); err == nil {
			return Principal{Type: domain.PrincipalGroup, ID: g.ID, Label: g.Slug, Name: g.Name}, nil
		} else if !store.IsNotFound(err) {
			return Principal{}, fmt.Errorf("resolve group: %w", err)
		}
		return Principal{}, domain.Invalid("no user or group with id %s", ref)
	}

	if strings.Contains(ref, "@") {
		u, err := s.store.GetUserByEmail(ctx, ref)
		if err != nil {
			if store.IsNotFound(err) {
				return Principal{}, domain.Invalid("no user with email %s", ref)
			}
			return Principal{}, fmt.Errorf("resolve user: %w", err)
		}
		return Principal{Type: domain.PrincipalUser, ID: u.ID, Label: u.Email, Name: u.Name}, nil
	}

	return s.resolveGroup(ctx, ref)
}

// resolveAgentByID is an agent named by its id: a live one, by its slug.
func (s *Service) resolveAgentByID(ctx context.Context, u sqlcgen.User) (Principal, error) {
	rows, err := s.store.AgentSlugsByIDs(ctx, []uuid.UUID{u.ID})
	if err != nil {
		return Principal{}, fmt.Errorf("resolve agent: %w", err)
	}
	if len(rows) == 0 {
		return Principal{}, domain.Invalid("no user or group with id %s", u.ID)
	}
	return agentPrincipal(u.ID, rows[0].Slug, u.Name), nil
}

// checkAgentRecipient holds a share with an agent to what adr/0021 allows:
// made by one of the people responsible for it, and for reading. Sharing with
// an agent shares with everyone who can talk to it, so it is theirs to do.
func (s *Service) checkAgentRecipient(ctx context.Context, actor domain.Actor, p Principal, permission domain.Permission) error {
	if !p.Agent {
		return nil
	}
	if permission == domain.PermissionWrite {
		return domain.Invalid("%s is given read: an agent does not edit what people wrote", p.Name)
	}
	ok, err := s.store.IsAgentResponsible(ctx, sqlcgen.IsAgentResponsibleParams{AgentID: p.ID, UserID: actor.ID})
	if err != nil {
		return fmt.Errorf("check who answers for %s: %w", p.Name, err)
	}
	if !ok {
		return domain.Denied("share with "+p.Name+": only the people responsible for it can, since whoever talks to it can read what it is given",
			domain.Decision{Reason: domain.ReasonNotResponsible})
	}
	return nil
}

func (s *Service) resolveGroup(ctx context.Context, ref string) (Principal, error) {
	if id, err := uuid.Parse(ref); err == nil {
		g, err := s.store.GetGroup(ctx, id)
		if err != nil {
			if store.IsNotFound(err) {
				return Principal{}, domain.Invalid("no group with id %s", ref)
			}
			return Principal{}, fmt.Errorf("resolve group: %w", err)
		}
		return Principal{Type: domain.PrincipalGroup, ID: g.ID, Label: g.Slug, Name: g.Name}, nil
	}

	g, err := s.store.GetGroupBySlug(ctx, ref)
	if err != nil {
		if store.IsNotFound(err) {
			return Principal{}, domain.Invalid("no group %q", ref)
		}
		return Principal{}, fmt.Errorf("resolve group: %w", err)
	}
	return Principal{Type: domain.PrincipalGroup, ID: g.ID, Label: g.Slug, Name: g.Name}, nil
}

// ExpandPrincipal resolves a principal to the users it stands for, so anything
// addressed to a group reaches people rather than a group id.
func (s *Service) ExpandPrincipal(ctx context.Context, p Principal) ([]uuid.UUID, error) {
	return s.recipientUsers(ctx, p)
}

// recipientUsers expands a principal to the users who will actually gain
// access, so notifications reach people rather than a group id. Everyone has
// no member rows, so a share with it notifies nobody: otherwise one share
// would land in every inbox in the organisation.
func (s *Service) recipientUsers(ctx context.Context, p Principal) ([]uuid.UUID, error) {
	if p.Agent {
		return nil, nil // an agent has no inbox
	}
	if p.Type == domain.PrincipalUser {
		return []uuid.UUID{p.ID}, nil
	}
	ids, err := s.store.GroupMemberIDs(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("expand group: %w", err)
	}
	return ids, nil
}

func toSqlcPrincipal(t domain.PrincipalType) sqlcgen.PrincipalType {
	return sqlcgen.PrincipalType(t)
}
