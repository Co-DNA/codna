package connection

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// An agent account's answers (docs/adr/0045, step 3): when a question an
// agent asked ends, CoDNA posts what went back to the connection set on the
// agent. Whoever set it lends it: a responsible person one of the
// connections they may use, management one of the instance's.

// EventQuestionDelivery carries one answer out to an agent's connection. Its
// subject is the question_deliveries row.
const EventQuestionDelivery = "question.delivery"

// AnswerKinds are the kinds an agent's answers may go to: an agent is
// software, which takes a webhook or runs as a Claude routine. Slack and
// Teams are for people, and reach them through a notice automation.
var AnswerKinds = []string{KindWebhook, KindClaudeRoutine}

// ForAnswers is what actor may choose for an agent's answers: for a person
// the connections of those kinds they may use, for management the
// instance's own.
func (s *Service) ForAnswers(ctx context.Context, actor domain.Actor) ([]Connection, error) {
	all, err := s.List(ctx, actor)
	if err != nil {
		return nil, err
	}
	out := []Connection{}
	for _, c := range all {
		if !slices.Contains(AnswerKinds, c.Kind) || !c.Enabled {
			continue
		}
		if actor.IsManagement() && c.Owner != nil {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// ForAnswer resolves the connection actor names for an agent's answers, or
// says why it will not do.
func (s *Service) ForAnswer(ctx context.Context, actor domain.Actor, ref string) (Connection, error) {
	ref = strings.TrimSpace(ref)
	choices, err := s.ForAnswers(ctx, actor)
	if err != nil {
		return Connection{}, err
	}
	for _, c := range choices {
		if c.ID.String() == ref || strings.EqualFold(c.Ref, ref) || strings.EqualFold(c.Label(), ref) {
			return c, nil
		}
	}
	if c, reason := s.lookup(ctx, actor, ref); reason == "" && !slices.Contains(AnswerKinds, c.Kind) {
		return Connection{}, domain.Invalid("%s is a %s connection; an agent's answers go to a webhook or a Claude routine", c.Ref, c.Kind)
	}
	if actor.IsManagement() {
		return Connection{}, domain.Invalid("no connection of the instance's called %s takes answers: choose a webhook or a Claude routine of the instance's", ref)
	}
	return Connection{}, domain.Invalid("no connection called %s that you may use takes answers: choose a webhook or a Claude routine", ref)
}

// MayPostAnswer says why an answer may no longer go to connection id, lent
// by setBy (nil: management, from the instance's), or "" when it may.
func (s *Service) MayPostAnswer(ctx context.Context, setBy *uuid.UUID, id uuid.UUID) (Connection, string) {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return Connection{}, "could not read what this instance allows"
	}
	if !caps.Connections {
		return Connection{}, "this instance has connections switched off"
	}
	if setBy == nil {
		row, err := s.store.GetConnection(ctx, id)
		if store.IsNotFound(err) {
			return Connection{}, "its connection was removed"
		}
		if err != nil {
			return Connection{}, "could not read its connection"
		}
		c := view(loaded{Connection: row})
		if row.OwnerID != nil {
			return Connection{}, fmt.Sprintf("the connection %s is no longer the instance's", c.Name)
		}
		if !c.Enabled {
			return Connection{}, fmt.Sprintf("the connection %s is switched off", c.Name)
		}
		return c, ""
	}
	all, err := s.forPerson(ctx, *setBy)
	if err != nil {
		return Connection{}, "could not read the connections"
	}
	for _, c := range all {
		if c.ID != id {
			continue
		}
		if !c.Enabled {
			return Connection{}, fmt.Sprintf("the connection %s is switched off", c.Label())
		}
		if c.Owner != nil && !c.Owner.Active {
			return Connection{}, fmt.Sprintf("the connection %s stopped when %s left", c.Label(), c.Owner.Email)
		}
		return c, ""
	}
	return Connection{}, "whoever set it may no longer use its connection"
}

// AnswerStopped says why an answer would not go to the connection set says
// an agent's answers go to, or "" when it may: whoever set it must still be
// active, answer for the agent and be able to use the connection; for
// management, it must still be the instance's. It is asked when an answer
// is queued and again when it is sent. q reads in the caller's transaction,
// when it has one.
func (s *Service) AnswerStopped(ctx context.Context, q *sqlcgen.Queries, agentID uuid.UUID, set sqlcgen.GetAgentAnswersRow) string {
	var setBy *uuid.UUID
	if !set.ByManagement {
		if set.SetBy == nil {
			return "whoever set it has left"
		}
		u, err := q.GetUser(ctx, *set.SetBy)
		if err != nil || !u.IsActive {
			return "whoever set it has left"
		}
		ok, err := q.IsAgentResponsible(ctx, sqlcgen.IsAgentResponsibleParams{AgentID: agentID, UserID: *set.SetBy})
		if err != nil {
			return "could not check who answers for it"
		}
		if !ok {
			return "whoever set it no longer answers for the agent"
		}
		setBy = set.SetBy
	}
	_, reason := s.MayPostAnswer(ctx, setBy, set.ConnectionID)
	return reason
}

// answerStopped says why a queued answer may no longer go out: the agent's
// answers were taken away or now go to another connection, or whoever lent
// the connection may no longer lend it (AnswerStopped).
func (d *Deliverer) answerStopped(ctx context.Context, row sqlcgen.QuestionDelivery) (string, error) {
	if row.ConnectionID == nil {
		return "", nil // removed: post says so
	}
	set, err := d.store.GetAgentAnswers(ctx, row.AgentID)
	if store.IsNotFound(err) {
		return "the agent's answers no longer go to a connection", nil
	}
	if err != nil {
		return "", fmt.Errorf("read where the agent's answers go: %w", err)
	}
	if set.ConnectionID != *row.ConnectionID {
		return "the agent's answers go to another connection now", nil
	}
	return d.svc.AnswerStopped(ctx, d.store.Queries, row.AgentID, set), nil
}

// Named is one connection by id, with its owner, to show which one an
// agent's answers go to. It says nothing about who may use it.
func (s *Service) Named(ctx context.Context, id uuid.UUID) (Connection, error) {
	r, err := s.store.GetConnectionWithOwner(ctx, id)
	if err != nil {
		return Connection{}, err
	}
	c := view(loaded{r.Connection, r.OwnerEmail, r.OwnerName, r.OwnerActive})
	c.Ref = c.Label()
	return c, nil
}
