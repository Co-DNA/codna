// Package people manages people and groups.
//
// Groups exist so access can be granted to a team rather than to a list of
// names. The ACL and the search index both carry "group:<uuid>" keys and never
// expand them, so adding someone to a group grants them everything the group
// can see, immediately and without reindexing anything.
//
// That is the property to keep in mind throughout: membership changes are
// cheap and take effect on the member's next request, because nothing
// downstream has memorised who is in what.
//
// Changing any of it -- adding people, deactivating them, making groups and
// filling them -- is management's, never a person's (docs/adr/0013). Every
// such change is recorded in the management audit, in the transaction that
// makes it.
package people

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Notification types raised for the person a change is about.
const (
	NotifyGroupAdded   = "group.added"
	NotifyGroupRemoved = "group.removed"
)

// Group kinds.
const (
	KindCustom = "custom"
	// KindEveryone is the built-in group every person is in. Its membership is
	// never stored, so it cannot be edited, listed, renamed or deleted.
	KindEveryone = "everyone"
)

type Service struct {
	store *store.Store
	// issuer is the identity provider an agent's service account is linked
	// at (CODNA_OIDC_ISSUER). Without one, no agent can be made.
	issuer string
}

type Option func(*Service)

// WithAgentIssuer is the identity provider agents' service accounts live at.
func WithAgentIssuer(issuer string) Option { return func(s *Service) { s.issuer = issuer } }

func New(st *store.Store, opts ...Option) *Service {
	s := &Service{store: st}
	for _, o := range opts {
		o(s)
	}
	return s
}

type Group struct {
	ID          uuid.UUID
	Slug        string
	Name        string
	Description string
	Kind        string
	MemberCount int64
	CreatedAt   time.Time
}

// BuiltIn reports the Everyone group, which nobody changes.
func (g Group) BuiltIn() bool { return g.Kind == KindEveryone }

type Member struct {
	ID      uuid.UUID
	Email   string
	Name    string
	Active  bool
	AddedAt time.Time
}

type User struct {
	ID     uuid.UUID
	Email  string
	Name   string
	Active bool
	// SSOOnly is an account with no password: it signs in only through the
	// identity provider, and management never gives it one.
	SSOOnly   bool
	Groups    []Group
	CreatedAt time.Time
}

// Person is a name for an id: what a document's creator or a revision's
// author is shown as.
type Person struct {
	ID    uuid.UUID
	Name  string
	Email string
	// Agent is the agent account's slug, when the id is one (adr/0021): a
	// version an agent wrote is shown as an AI's.
	Agent string
}

// Lookup puts names to ids. Not gated: access lists and group rosters already
// show every member's name and email to any reader, so naming the author of a
// revision someone can already read discloses nothing new. Management is
// named too, as "Management", for whatever it is recorded as having done.
func (s *Service) Lookup(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Person, error) {
	out := map[uuid.UUID]Person{}
	seen := map[uuid.UUID]bool{}
	unique := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return out, nil
	}
	rows, err := s.store.UsersByIDs(ctx, unique)
	if err != nil {
		return nil, fmt.Errorf("look up users: %w", err)
	}
	for _, r := range rows {
		out[r.ID] = Person{ID: r.ID, Name: r.Name, Email: r.Email}
	}
	agents, err := s.store.AgentSlugsByIDs(ctx, unique)
	if err != nil {
		return nil, fmt.Errorf("look up agents: %w", err)
	}
	for _, a := range agents {
		if p, ok := out[a.UserID]; ok {
			p.Agent = a.Slug
			out[a.UserID] = p
		}
	}
	return out, nil
}

func requireManagement(actor domain.Actor, action string) error {
	if !actor.IsManagement() {
		return domain.Denied(action, domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	return nil
}

func builtIn(action string) error {
	return domain.Conflict("cannot %s: Everyone is built in, and holds every person here", action)
}

/* ----------------------------------------------------------------- groups -- */

// CreateGroup registers a group. Management only.
//
// Groups are an administrative structure: a person who could create one could
// name it "leadership", add themselves, and make its name mean something it
// does not. Sharing with a named group is a statement about who those people
// are.
func (s *Service) CreateGroup(ctx context.Context, actor domain.Actor, name, slug, description string) (Group, error) {
	if err := requireManagement(actor, "create a group"); err != nil {
		return Group{}, err
	}
	if name == "" {
		return Group{}, domain.Invalid("a group needs a name")
	}
	if slug == "" {
		slug = domain.Slugify(name)
	}
	if slug == "" {
		return Group{}, domain.Invalid("%q does not reduce to a usable slug", name)
	}

	var row sqlcgen.Group
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.CreateGroup(ctx, sqlcgen.CreateGroupParams{
			ID: domain.NewID(), Slug: slug, Name: name,
			Description: optional(description), CreatedBy: &actor.ID,
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "group.create", Group: &row.ID,
			Details: map[string]any{"slug": row.Slug, "name": row.Name},
		})
	})
	if store.IsUniqueViolation(err) {
		return Group{}, domain.Conflict("a group named %q already exists", slug)
	}
	if err != nil {
		return Group{}, fmt.Errorf("create group: %w", err)
	}
	return viewGroup(row, 0), nil
}

// ListGroups returns every group with its size, Everyone first.
//
// Open to every person: someone sharing a document needs to know that
// "group:ops" exists and has eleven people in it. The membership list is a
// separate call and a separate question.
func (s *Service) ListGroups(ctx context.Context, actor domain.Actor) ([]Group, error) {
	rows, err := s.store.ListGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}
	out := make([]Group, 0, len(rows))
	for _, r := range rows {
		g := Group{
			ID: r.ID, Slug: r.Slug, Name: r.Name, Kind: r.Kind,
			MemberCount: r.MemberCount, CreatedAt: r.CreatedAt,
		}
		if r.Description != nil {
			g.Description = *r.Description
		}
		out = append(out, g)
	}
	return out, nil
}

func (s *Service) UpdateGroup(ctx context.Context, actor domain.Actor, id uuid.UUID, name, description string) (Group, error) {
	if err := requireManagement(actor, "change a group"); err != nil {
		return Group{}, err
	}
	if name == "" {
		return Group{}, domain.Invalid("a group needs a name")
	}
	if err := s.notEveryone(ctx, id, "rename it"); err != nil {
		return Group{}, err
	}

	var row sqlcgen.Group
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.UpdateGroup(ctx, sqlcgen.UpdateGroupParams{
			ID: id, Name: name, Description: optional(description),
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "group.update", Group: &id, Details: map[string]any{"name": name},
		})
	})
	if store.IsNotFound(err) {
		return Group{}, domain.DeniedRead("group")
	}
	if err != nil {
		return Group{}, fmt.Errorf("update group: %w", err)
	}
	return viewGroup(row, 0), nil
}

// DeleteGroup removes a group and every grant made to it.
//
// The grants go too, deliberately. Leaving them behind would mean a future
// group issued the same id inherits access nobody granted it -- and, less
// exotically, that "who can see this?" lists a principal that no longer exists.
func (s *Service) DeleteGroup(ctx context.Context, actor domain.Actor, id uuid.UUID) error {
	if err := requireManagement(actor, "delete a group"); err != nil {
		return err
	}
	if err := s.notEveryone(ctx, id, "delete it"); err != nil {
		return err
	}

	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		group, err := q.GetGroup(ctx, id)
		if err != nil {
			return err
		}
		affected, err := q.DocumentIDsSharedWithGroup(ctx, id)
		if err != nil {
			return err
		}
		if err := q.DeleteGroupAccess(ctx, id); err != nil {
			return err
		}
		groupRevoked, err := json.Marshal(map[string]any{
			"principal_type": string(domain.PrincipalGroup), "principal_id": id,
		})
		if err != nil {
			return err
		}
		// Each lost grant is a revocation like any other: recorded, so "who
		// could see this, and when did that stop?" stays answerable, and sent
		// through the outbox, because the index carries the group's acl key on
		// every one of these documents. Through the outbox rather than a
		// reindex here, so a deletion from the command line converges too.
		for _, docID := range affected {
			if err := q.RecordAccessEvent(ctx, sqlcgen.RecordAccessEventParams{
				ID: domain.NewID(), DocumentID: docID,
				PrincipalType: sqlcgen.PrincipalTypeGroup, PrincipalID: id,
				Action: "revoked", ActorID: &actor.ID,
			}); err != nil {
				return err
			}
			// Named, like every access event; a group is nobody's recipient.
			if _, err := q.AppendEvent(ctx, sqlcgen.AppendEventParams{
				ID: domain.NewID(), EventType: "access.revoked", SubjectType: "access",
				DocumentID: &docID, ActorID: &actor.ID, Payload: groupRevoked,
			}); err != nil {
				return err
			}
		}
		if err := q.DeleteGroup(ctx, id); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "group.delete", Group: &id,
			Details: map[string]any{"slug": group.Slug, "grants_removed": len(affected)},
		})
	})
	if store.IsNotFound(err) {
		return domain.DeniedRead("group")
	}
	if err != nil {
		return fmt.Errorf("delete group: %w", err)
	}
	return nil
}

// notEveryone refuses an edit to the Everyone group.
func (s *Service) notEveryone(ctx context.Context, id uuid.UUID, action string) error {
	group, err := s.store.GetGroup(ctx, id)
	if store.IsNotFound(err) {
		return domain.DeniedRead("group")
	}
	if err != nil {
		return fmt.Errorf("load group: %w", err)
	}
	if group.Kind == KindEveryone {
		return builtIn(action)
	}
	return nil
}

/* ---------------------------------------------------------------- members -- */

// Members lists a group's people. Open to every person and to management, for
// any group but Everyone: listing it would make the knowledge base a staff
// directory, and its size is on the group itself.
func (s *Service) Members(ctx context.Context, actor domain.Actor, id uuid.UUID) ([]Member, error) {
	if err := s.notEveryone(ctx, id, "list its members"); err != nil {
		return nil, err
	}
	rows, err := s.store.GroupMembers(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	out := make([]Member, 0, len(rows))
	for _, r := range rows {
		out = append(out, Member{
			ID: r.ID, Email: r.Email, Name: r.Name, Active: r.IsActive, AddedAt: r.AddedAt,
		})
	}
	return out, nil
}

// AddMember puts someone in a group, and tells them.
//
// Everything the group can see becomes visible to them on their next request:
// the ACL is checked against their live membership and the index filter uses
// the group key, so nothing has to be recomputed. Being told is the point of
// the notification: a group is a set of documents someone can now read.
func (s *Service) AddMember(ctx context.Context, actor domain.Actor, groupID uuid.UUID, userRef string) (Member, error) {
	if err := requireManagement(actor, "change group membership"); err != nil {
		return Member{}, err
	}
	group, err := s.store.GetGroup(ctx, groupID)
	if err != nil {
		return Member{}, domain.DeniedRead("group")
	}
	if group.Kind == KindEveryone {
		return Member{}, builtIn("add members")
	}
	user, err := s.resolvePerson(ctx, userRef)
	if err != nil {
		return Member{}, err
	}

	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.AddGroupMember(ctx, sqlcgen.AddGroupMemberParams{
			GroupID: groupID, UserID: user.ID,
		}); err != nil {
			return err
		}
		if err := notify(ctx, q, user.ID, NotifyGroupAdded, group); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "group.member_add", Group: &groupID, User: &user.ID,
		})
	})
	if err != nil {
		return Member{}, fmt.Errorf("add member: %w", err)
	}
	return Member{
		ID: user.ID, Email: user.Email, Name: user.Name,
		Active: user.IsActive, AddedAt: time.Now().UTC(),
	}, nil
}

// RemoveMember takes someone out of a group, and tells them.
func (s *Service) RemoveMember(ctx context.Context, actor domain.Actor, groupID uuid.UUID, userRef string) error {
	if err := requireManagement(actor, "change group membership"); err != nil {
		return err
	}
	group, err := s.store.GetGroup(ctx, groupID)
	if err != nil {
		return domain.DeniedRead("group")
	}
	if group.Kind == KindEveryone {
		return builtIn("remove members")
	}
	user, err := s.resolvePerson(ctx, userRef)
	if err != nil {
		return err
	}
	// No reindex: the index filters on the group key, which is unchanged. The
	// person simply stops presenting it, from their next request onward.
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.RemoveGroupMember(ctx, sqlcgen.RemoveGroupMemberParams{
			GroupID: groupID, UserID: user.ID,
		})
		if err != nil || n == 0 {
			return err // not a member: nothing to say, and nobody to tell
		}
		if err := notify(ctx, q, user.ID, NotifyGroupRemoved, group); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "group.member_remove", Group: &groupID, User: &user.ID,
		})
	})
	if err != nil {
		return fmt.Errorf("remove member: %w", err)
	}
	return nil
}

func notify(ctx context.Context, q *sqlcgen.Queries, userID uuid.UUID, kind string, group sqlcgen.Group) error {
	payload, err := json.Marshal(map[string]any{
		"group": map[string]any{"id": group.ID, "slug": group.Slug, "name": group.Name},
		"by":    "management",
	})
	if err != nil {
		return err
	}
	_, err = q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: userID, Type: kind,
		SubjectType: "group", SubjectID: &group.ID, Payload: payload,
	})
	return err
}

/* ----------------------------------------------------------------- people -- */

// ListUsers is management's: the roster of a company is not something every
// person needs, and a knowledge base is not a directory. People only.
func (s *Service) ListUsers(ctx context.Context, actor domain.Actor, limit, offset int32) ([]User, error) {
	if err := requireManagement(actor, "list people"); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	rows, err := s.store.ListUsers(ctx, sqlcgen.ListUsersParams{
		RowLimit: limit, RowOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}

	out := make([]User, 0, len(rows))
	for _, r := range rows {
		u := userFrom(r)
		groups, err := s.store.GroupsForUser(ctx, r.ID)
		if err != nil {
			return nil, fmt.Errorf("load memberships: %w", err)
		}
		for _, g := range groups {
			u.Groups = append(u.Groups, viewGroup(g, 0))
		}
		out = append(out, u)
	}
	return out, nil
}

// MyGroups is how a person finds out why they can see what they can see.
// Everyone included.
func (s *Service) MyGroups(ctx context.Context, actor domain.Actor) ([]Group, error) {
	rows, err := s.store.GroupsForUser(ctx, actor.ID)
	if err != nil {
		return nil, fmt.Errorf("load memberships: %w", err)
	}
	// The counts come from the same place ListGroups takes them, so the two
	// lists cannot disagree about one group: they did, the second saying 0.
	all, err := s.ListGroups(ctx, actor)
	if err != nil {
		return nil, err
	}
	members := make(map[uuid.UUID]int64, len(all))
	for _, g := range all {
		members[g.ID] = g.MemberCount
	}
	out := make([]Group, 0, len(rows))
	for _, g := range rows {
		out = append(out, viewGroup(g, members[g.ID]))
	}
	return out, nil
}

// knownLimit bounds the people a share field is offered. Someone with more
// than this within reach types the rest: a share still takes any address.
const knownLimit = 500

// Known is the people a person can name when sharing, by name and email, so
// a share field can offer "Dana" rather than wait for a full address.
//
// It reveals nothing a person could not already list. Everyone in a named
// group is on that group's roster, which any person may read (Members); the
// people they have shared with are the addresses they typed; and the people
// who have shared with them were named in the notification that told them.
// Everyone's members are not on it, for the reason Members refuses them: the
// whole organisation, listed, is a staff directory. ListUsers stays
// management's.
func (s *Service) Known(ctx context.Context, actor domain.Actor) ([]Person, error) {
	if actor.IsManagement() {
		// Management is never shared with and shares nothing, so it has
		// nobody to name.
		return nil, domain.Denied("list people to share with", domain.Decision{Reason: domain.ReasonManagement})
	}
	rows, err := s.store.KnownPeople(ctx, sqlcgen.KnownPeopleParams{UserID: actor.ID, RowLimit: knownLimit})
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	out := make([]Person, 0, len(rows))
	for _, r := range rows {
		out = append(out, Person{ID: r.ID, Name: r.Name, Email: r.Email})
	}
	return out, nil
}

// SetActive deactivates or reactivates someone. Management only.
//
// Deactivation rather than deletion: a departed colleague authored documents,
// made grants, and owns automations, and deleting the row would leave all of
// that attributed to nobody. A deactivated person cannot sign in, their
// sessions end, and their automations wait.
func (s *Service) SetActive(ctx context.Context, actor domain.Actor, id uuid.UUID, active bool) (User, error) {
	if err := requireManagement(actor, "change an account"); err != nil {
		return User{}, err
	}
	if _, err := s.person(ctx, id); err != nil {
		return User{}, err
	}

	action := "user.deactivate"
	if active {
		action = "user.activate"
	}
	var row sqlcgen.User
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.SetUserActive(ctx, sqlcgen.SetUserActiveParams{ID: id, IsActive: active})
		if err != nil {
			return err
		}
		if !active {
			// An inactive account's sessions are refused, but they would come
			// back to life on reactivation. Deactivating ends them.
			if _, err := q.DeleteUserSessions(ctx, id); err != nil {
				return err
			}
			// What they asked is withdrawn, and what waits on them goes to
			// whoever else it reached (docs/adr/0045).
			if err := question.Leaving(ctx, q, id); err != nil {
				return err
			}
			// Their conversations with the chat go with them; what the chat
			// cost stays on record (docs/adr/0050).
			if err := chat.Leaving(ctx, q, id); err != nil {
				return err
			}
			// The voices they named go with them, and what their
			// recordings kept of each speaker (docs/adr/0067).
			if err := recording.Leaving(ctx, q, id); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: action, User: &id})
	})
	if store.IsNotFound(err) {
		return User{}, domain.DeniedRead("person")
	}
	if err != nil {
		return User{}, fmt.Errorf("set active: %w", err)
	}
	return userFrom(row), nil
}

// person loads a person by id; management, or nobody, is not found.
func (s *Service) person(ctx context.Context, id uuid.UUID) (sqlcgen.User, error) {
	user, err := s.store.GetUser(ctx, id)
	if store.IsNotFound(err) || (err == nil && user.Kind != string(domain.KindPerson)) {
		return sqlcgen.User{}, domain.DeniedRead("person")
	}
	if err != nil {
		return sqlcgen.User{}, fmt.Errorf("load person: %w", err)
	}
	return user, nil
}

// resolvePerson finds a person by id or email. Management is never one.
func (s *Service) resolvePerson(ctx context.Context, ref string) (sqlcgen.User, error) {
	if id, err := uuid.Parse(ref); err == nil {
		user, err := s.store.GetUser(ctx, id)
		if store.IsNotFound(err) || (err == nil && user.Kind != string(domain.KindPerson)) {
			return sqlcgen.User{}, domain.Invalid("no person with id %s", ref)
		}
		return user, err
	}
	user, err := s.store.GetUserByEmail(ctx, ref)
	if store.IsNotFound(err) {
		return sqlcgen.User{}, domain.Invalid("no person %q", ref)
	}
	return user, err
}

func userFrom(r sqlcgen.User) User {
	return User{
		ID: r.ID, Email: r.Email, Name: r.Name, Active: r.IsActive,
		SSOOnly:   r.PasswordHash == nil || *r.PasswordHash == "",
		CreatedAt: r.CreatedAt,
	}
}

func viewGroup(g sqlcgen.Group, members int64) Group {
	out := Group{
		ID: g.ID, Slug: g.Slug, Name: g.Name, Kind: g.Kind,
		MemberCount: members, CreatedAt: g.CreatedAt,
	}
	if g.Description != nil {
		out.Description = *g.Description
	}
	return out
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
