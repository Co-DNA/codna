package people

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Skill writers (docs/adr/0022): the people whose skills reach others. A
// skill is a page an AI tool is told to follow, and anyone can write a page
// in wiki:skills and share it with everyone, so sharing alone does not decide
// whose guidance a colleague's tool is given. Whoever runs the instance names
// the people it comes from. A skill anyone else saved last is listed for
// that person alone, and is an ordinary page to everyone it is shared with.

// settingSkillWriters holds the writers' ids, comma-separated.
const settingSkillWriters = "skills.writers"

// SkillWriters is who management named, by name. Anyone may ask: someone
// whose skill is listed only for them needs to know whom to ask.
func (s *Service) SkillWriters(ctx context.Context) ([]Person, error) {
	ids, err := s.skillWriterIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := []Person{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.store.UsersByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the skill writers: %w", err)
	}
	for _, r := range rows {
		out = append(out, Person{ID: r.ID, Name: r.Name, Email: r.Email})
	}
	slices.SortFunc(out, func(a, b Person) int { return strings.Compare(a.Email, b.Email) })
	return out, nil
}

// SetSkillWriters names them: the whole list, each by email or id, and none
// to leave every skill with its writer alone. Management only, and audited.
// Whoever leaves the list takes their skills out of other people's lists at
// once, since a skill is looked up when it is asked for.
func (s *Service) SetSkillWriters(ctx context.Context, actor domain.Actor, refs []string) ([]Person, error) {
	if !actor.IsManagement() {
		return nil, domain.Denied("name the skill writers", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	writers := []Person{}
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
			return nil, domain.Invalid("%s is deactivated, and cannot write skills for others", u.Email)
		}
		if slices.ContainsFunc(writers, func(p Person) bool { return p.ID == u.ID }) {
			continue
		}
		writers = append(writers, Person{ID: u.ID, Name: u.Name, Email: u.Email})
	}
	ids, emails := make([]string, len(writers)), make([]string, len(writers))
	for i, w := range writers {
		ids[i], emails[i] = w.ID.String(), w.Email
	}
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingSkillWriters, Value: strings.Join(ids, ",")}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "skills.writers", Details: map[string]any{"writers": emails}})
	})
	if err != nil {
		return nil, fmt.Errorf("name the skill writers: %w", err)
	}
	return s.SkillWriters(ctx)
}

// SkillSavers is whose saving puts a skill in front of actor: the skill
// writers, the actor itself, and for an agent the people who answer for it,
// who direct it in any case. A skill counts as saved by whoever wrote the
// version that stands, so a page a writer made stops being one of theirs
// when someone else edits it, until a writer saves it again.
func (s *Service) SkillSavers(ctx context.Context, actor domain.Actor) ([]uuid.UUID, error) {
	ids, err := s.skillWriterIDs(ctx)
	if err != nil {
		return nil, err
	}
	ids = append(ids, actor.ID)
	if actor.IsAgent() {
		rows, err := s.store.AgentResponsible(ctx, []uuid.UUID{actor.ID})
		if err != nil {
			return nil, fmt.Errorf("read who answers for the agent: %w", err)
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

func (s *Service) skillWriterIDs(ctx context.Context) ([]uuid.UUID, error) {
	value, err := s.store.GetSetting(ctx, settingSkillWriters)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the skill writers: %w", err)
	}
	var ids []uuid.UUID
	for _, part := range strings.Split(value, ",") {
		if id, err := uuid.Parse(strings.TrimSpace(part)); err == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
