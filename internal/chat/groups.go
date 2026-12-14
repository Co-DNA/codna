package chat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Groups stand for departments (docs/adr/0050, step 2). Management can give
// one a chat model, which its members chat with by default, and a monthly
// budget, counted for each member who has none of their own.

// modelsFor are the models a person may chat with, their default first: the
// models their groups are given, by group name, then the chat's default
// (chatModels' first). Someone in no such group has the default alone. A
// group's model the instance no longer allows is passed over.
func (s *Service) modelsFor(ctx context.Context, personID uuid.UUID, st model.Settings) ([]string, error) {
	all := chatModels(st)
	if len(all) == 0 {
		return all, nil
	}
	groups, err := s.store.ChatGroupsOf(ctx, personID)
	if err != nil {
		return nil, fmt.Errorf("read a person's groups: %w", err)
	}
	out := []string{}
	for _, g := range groups {
		if g.Model != nil && slices.Contains(all, *g.Model) && !slices.Contains(out, *g.Model) {
			out = append(out, *g.Model)
		}
	}
	if !slices.Contains(out, all[0]) {
		out = append(out, all[0])
	}
	return out, nil
}

// highestBudget is the group with the highest budget among a person's, if
// any of them has one.
func highestBudget(groups []sqlcgen.ChatGroupsOfRow) (sqlcgen.ChatGroupsOfRow, bool) {
	var best sqlcgen.ChatGroupsOfRow
	found := false
	for _, g := range groups {
		if g.BudgetCents != nil && (!found || *g.BudgetCents > *best.BudgetCents) {
			best, found = g, true
		}
	}
	return best, found
}

// GroupSettings is a group as management sets its chat: its model and its
// members' budget, and what its members spent this month.
type GroupSettings struct {
	ID      uuid.UUID `json:"id"`
	Slug    string    `json:"slug"`
	Name    string    `json:"name"`
	Members int       `json:"members"`
	// Model is the model its members chat with by default, nil for the
	// instance's default alone.
	Model *string `json:"model"`
	// BudgetCents is each member's monthly budget, nil for none.
	BudgetCents *int64 `json:"budget_cents"`
	// SpentMicros and Messages are its members' chats this month; a person
	// in two groups counts in both.
	SpentMicros int64 `json:"spent_micros"`
	Messages    int   `json:"messages"`
}

// ModelUse is what one person's chat cost on one model this month.
type ModelUse struct {
	PersonID   uuid.UUID `json:"person_id"`
	Email      string    `json:"email"`
	Name       string    `json:"name"`
	Model      string    `json:"model"`
	Messages   int       `json:"messages"`
	TokensIn   int64     `json:"tokens_in"`
	TokensOut  int64     `json:"tokens_out"`
	CostMicros int64     `json:"cost_micros"`
}

// groupSettings is every group, with its chat settings and spending.
func (s *Service) groupSettings(ctx context.Context, month time.Time) ([]GroupSettings, error) {
	rows, err := s.store.ChatGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("read groups: %w", err)
	}
	spent, err := s.store.ChatSpentByGroupSince(ctx, month)
	if err != nil {
		return nil, fmt.Errorf("read what groups' chats cost: %w", err)
	}
	by := map[uuid.UUID]sqlcgen.ChatSpentByGroupSinceRow{}
	for _, sp := range spent {
		by[sp.GroupID] = sp
	}
	out := make([]GroupSettings, 0, len(rows))
	for _, r := range rows {
		// Everyone's budget and model are the instance's defaults.
		if r.ID == domain.EveryoneGroupID {
			continue
		}
		sp := by[r.ID]
		out = append(out, GroupSettings{ID: r.ID, Slug: r.Slug, Name: r.Name, Members: int(r.Members), Model: r.Model,
			BudgetCents: r.BudgetCents, SpentMicros: sp.CostMicros, Messages: int(sp.Messages)})
	}
	return out, nil
}

// uses is what everyone's chat cost this month, by person and model.
func (s *Service) uses(ctx context.Context, month time.Time) ([]ModelUse, error) {
	rows, err := s.store.ChatSpentByPersonModelSince(ctx, month)
	if err != nil {
		return nil, fmt.Errorf("read what chats cost: %w", err)
	}
	out := make([]ModelUse, 0, len(rows))
	for _, r := range rows {
		out = append(out, ModelUse{PersonID: r.PersonID, Email: r.Email, Name: r.Name, Model: r.Model, Messages: int(r.Messages),
			TokensIn: r.TokensIn, TokensOut: r.TokensOut, CostMicros: r.CostMicros})
	}
	return out, nil
}

// SetGroup gives a group, by id or slug, a chat model and a budget for each
// of its members; nil for either sets none, and both nil clear the group.
// The model must be one the chat can use. Management only, and audited.
func (s *Service) SetGroup(ctx context.Context, actor domain.Actor, which string, ref *string, cents *int64) (GroupSettings, error) {
	if !actor.IsManagement() {
		return GroupSettings{}, domain.Denied("set a group's chat", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	g, err := s.findGroup(ctx, which)
	if err != nil {
		return GroupSettings{}, err
	}
	if g.ID == domain.EveryoneGroupID {
		return GroupSettings{}, domain.Invalid("everyone's chat is the default budget and the chat's default model; set those instead")
	}
	if ref != nil {
		r := strings.TrimSpace(*ref)
		ref = &r
		if r == "" {
			ref = nil
		}
	}
	if ref != nil {
		st, err := s.models.Settings(ctx)
		if err != nil {
			return GroupSettings{}, err
		}
		if models := chatModels(st); !slices.Contains(models, *ref) {
			if len(models) == 0 {
				return GroupSettings{}, domain.Invalid("no model is ready for the chat yet; allow one and add its provider's key first")
			}
			return GroupSettings{}, domain.Invalid("%s is not among the chat's models: %s", *ref, strings.Join(models, ", "))
		}
	}
	if cents != nil && *cents < 0 {
		return GroupSettings{}, domain.Invalid("a budget is a sum of money, not less than nothing")
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if ref == nil && cents == nil {
			if _, err := q.DeleteChatGroup(ctx, g.ID); err != nil {
				return err
			}
		} else if err := q.SetChatGroup(ctx, sqlcgen.SetChatGroupParams{GroupID: g.ID, Model: ref, BudgetCents: cents}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "chat.group", Details: map[string]any{
			"group": g.Slug, "model": ref, "cents": cents,
		}})
	})
	if err != nil {
		return GroupSettings{}, fmt.Errorf("set a group's chat: %w", err)
	}
	all, err := s.groupSettings(ctx, monthStart(s.now()))
	if err != nil {
		return GroupSettings{}, err
	}
	for _, gs := range all {
		if gs.ID == g.ID {
			return gs, nil
		}
	}
	return GroupSettings{}, domain.ErrNotFound
}

// findGroup is a group by id or slug.
func (s *Service) findGroup(ctx context.Context, which string) (sqlcgen.Group, error) {
	which = strings.TrimSpace(which)
	var (
		g   sqlcgen.Group
		err error
	)
	if id, perr := uuid.Parse(which); perr == nil {
		g, err = s.store.GetGroup(ctx, id)
	} else {
		g, err = s.store.GetGroupBySlug(ctx, strings.ToLower(which))
	}
	if store.IsNotFound(err) {
		return sqlcgen.Group{}, domain.Invalid("there is no group called %s here", which)
	}
	return g, err
}

// ChooseModel keeps the model the person's chat starts with, among those
// they may use now; "" goes back to the default (docs/adr/0071).
func (s *Service) ChooseModel(ctx context.Context, actor domain.Actor, ref string) error {
	if err := person(actor); err != nil {
		return err
	}
	ref = strings.TrimSpace(ref)
	if ref != "" {
		st, err := s.models.Settings(ctx)
		if err != nil {
			return err
		}
		c, err := s.choices(ctx, actor, st)
		if err != nil {
			return err
		}
		if models := c.all(); !slices.Contains(models, ref) && !slices.Contains(c.instanceAll, ref) {
			return domain.Invalid("%s is not among your chat's models: %s", ref, strings.Join(models, ", "))
		}
	}
	return s.models.SetModelChoice(ctx, actor.ID, ref)
}
