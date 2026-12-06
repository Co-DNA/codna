package connection

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// People's own connections (docs/adr/0025): who may make them, who they are
// shared with, and how a script's name finds one.

// Notification types raised when a connection is shared for use, or no longer.
const (
	NotifyShared   = "connection.shared"
	NotifyUnshared = "connection.unshared"
)

// The policy management sets, kept in settings.
const (
	// settingMembers is "on" when members may make their own connections.
	settingMembers = "connections.members"
	// settingHosts lists the hosts a person's connection may point at,
	// comma-separated; empty is any public one.
	settingHosts = "connections.hosts"
)

// Policy is what management allows people to make.
type Policy struct {
	// Members says whether people make their own connections. Off, only
	// management makes connections, as before docs/adr/0025.
	Members bool
	// Hosts are the hosts a person's connection may point at, a host
	// allowing its subdomains too. Empty is any public host.
	Hosts []string
}

// PolicyChange is what to change about it; nil leaves it.
type PolicyChange struct {
	Members *bool
	Hosts   *[]string
}

// What a connection is shared for (docs/adr/0038). Either lets someone read
// the pages that hold its data; use lets their scripts name it as well.
const (
	ShareSee = "see"
	ShareUse = "use"
)

// Grant is someone a connection is shared with, to see its data or to use it.
type Grant struct {
	Type domain.PrincipalType
	ID   uuid.UUID
	// Label is how they are named: an email, or a group's slug.
	Label    string
	Name     string
	Everyone bool
	// Permission is ShareSee or ShareUse.
	Permission string
	At         time.Time
}

// Ref is how a grant names its principal in a request: an email, or
// group:slug.
func (g Grant) Ref() string {
	if g.Type == domain.PrincipalGroup {
		return "group:" + g.Label
	}
	return g.Label
}

// WithSharing lets a Service resolve the people and groups a connection is
// shared with, and tell them.
func WithSharing(sh *sharing.Service) Option { return func(s *Service) { s.sharing = sh } }

/* ----------------------------------------------------------------- policy -- */

// Policy answers what management allows. Anyone may ask: a person's AI
// writing a script needs to know whether they can make a connection.
func (s *Service) Policy(ctx context.Context) (Policy, error) {
	rows, err := s.store.SettingsWithPrefix(ctx, "connections.")
	if err != nil {
		return Policy{}, fmt.Errorf("read who may make connections: %w", err)
	}
	p := Policy{Hosts: []string{}}
	for _, r := range rows {
		switch r.Key {
		case settingMembers:
			p.Members = r.Value == "on"
		case settingHosts:
			for _, h := range strings.Split(r.Value, ",") {
				if h = strings.TrimSpace(h); h != "" {
					p.Hosts = append(p.Hosts, h)
				}
			}
		}
	}
	return p, nil
}

var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// SetPolicy changes it. Management only, and audited.
func (s *Service) SetPolicy(ctx context.Context, actor domain.Actor, ch PolicyChange) (Policy, error) {
	if err := managementOnly(actor, "set who may make connections"); err != nil {
		return Policy{}, err
	}
	if ch.Members == nil && ch.Hosts == nil {
		return Policy{}, domain.Invalid("nothing to change: say whether members make connections, or which hosts they may use")
	}
	var hosts []string
	if ch.Hosts != nil {
		for _, h := range *ch.Hosts {
			h = strings.ToLower(strings.TrimSpace(h))
			h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
			h = strings.TrimSuffix(h, "/")
			if h == "" {
				continue
			}
			if !hostRe.MatchString(h) || net.ParseIP(h) != nil {
				return Policy{}, domain.Invalid("%q is not a host name, such as api.example.com", h)
			}
			if !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
	}
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		details := map[string]any{}
		if ch.Members != nil {
			value := "off"
			if *ch.Members {
				value = "on"
			}
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingMembers, Value: value}); err != nil {
				return err
			}
			details["members"] = *ch.Members
		}
		if ch.Hosts != nil {
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingHosts, Value: strings.Join(hosts, ",")}); err != nil {
				return err
			}
			details["hosts"] = hosts
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "connections.policy", Details: details})
	})
	if err != nil {
		return Policy{}, fmt.Errorf("set who may make connections: %w", err)
	}
	return s.Policy(ctx)
}

// allows says whether a person's connection may point at host.
func (p Policy) allows(host string) error {
	if len(p.Hosts) == 0 {
		return nil
	}
	host = strings.ToLower(host)
	for _, h := range p.Hosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return nil
		}
	}
	return domain.Invalid("this CoDNA lets people's connections point only at %s, and %s is not one of them",
		strings.Join(p.Hosts, ", "), host)
}

/* ---------------------------------------------------------------- sharing -- */

// Share lets a person or a group see a connection's data, in the pages that
// hold it, or use it as well: their scripts may name it (docs/adr/0038).
// Empty permission is use. Its owner alone shares it, and those it is shared
// with are told. Sharing it again as before changes nothing; sharing it for
// something else changes what the share allows.
func (s *Service) Share(ctx context.Context, actor domain.Actor, ref, with, permission string) (Grant, error) {
	switch permission {
	case "":
		permission = ShareUse
	case ShareSee, ShareUse:
	default:
		return Grant{}, domain.Invalid("a connection is shared to %s or to %s, not to %q", ShareSee, ShareUse, permission)
	}
	r, p, err := s.grantee(ctx, actor, ref, with, "share", permission)
	if err != nil {
		return Grant{}, err
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.GrantConnection(ctx, sqlcgen.GrantConnectionParams{
			ConnectionID: r.ID, PrincipalType: sqlcgen.PrincipalType(p.Type), PrincipalID: p.ID, GrantedBy: actor.ID,
			Permission: permission,
		})
		if err != nil || n == 0 {
			return err
		}
		if err := s.tell(ctx, q, actor, r, p, NotifyShared, permission); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "connection.share",
			Details: map[string]any{
				"name": r.Name, "owner": r.OwnerID, "with": p.Label, "with_type": p.Type, "permission": permission,
			},
		})
	})
	if err != nil {
		return Grant{}, fmt.Errorf("share connection: %w", err)
	}
	return Grant{
		Type: p.Type, ID: p.ID, Label: p.Label, Name: p.Name, Everyone: p.Label == "everyone",
		Permission: permission, At: time.Now().UTC(),
	}, nil
}

// Unshare stops a person or group seeing a connection's data, or using it.
// Its owner alone does, and they are told. Their scripts naming it are
// refused from the next run, and the pages holding its data are hidden from
// them at once (docs/adr/0038).
func (s *Service) Unshare(ctx context.Context, actor domain.Actor, ref, with string) error {
	r, p, err := s.grantee(ctx, actor, ref, with, "unshare", ShareSee)
	if err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		was, err := q.RevokeConnection(ctx, sqlcgen.RevokeConnectionParams{
			ConnectionID: r.ID, PrincipalType: sqlcgen.PrincipalType(p.Type), PrincipalID: p.ID,
		})
		if err != nil {
			return err
		}
		if len(was) == 0 {
			return domain.Invalid("%s is not shared with %s", r.Name, p.Label)
		}
		if err := s.tell(ctx, q, actor, r, p, NotifyUnshared, was[0]); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action:  "connection.unshare",
			Details: map[string]any{"name": r.Name, "owner": r.OwnerID, "with": p.Label, "with_type": p.Type},
		})
	})
}

// grantee answers the connection, which must be actor's own, and the person
// or group with is. An agent may be shared one to see its data, in the pages
// shared with it, but runs no automations to use it.
func (s *Service) grantee(ctx context.Context, actor domain.Actor, ref, with, verb, permission string) (loaded, sharing.Principal, error) {
	if s.sharing == nil {
		return loaded{}, sharing.Principal{}, domain.Invalid("this server does not share connections")
	}
	if actor.IsManagement() {
		return loaded{}, sharing.Principal{}, domain.Denied(verb+" a connection: only its owner does",
			domain.Decision{Reason: domain.ReasonNotOwner})
	}
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return loaded{}, sharing.Principal{}, err
	}
	p, err := s.sharing.ResolvePrincipal(ctx, with)
	if err != nil {
		return loaded{}, sharing.Principal{}, err
	}
	switch {
	case p.Agent && permission == ShareUse:
		return loaded{}, sharing.Principal{}, domain.Invalid("%s is an agent, which runs no automations: share it to %s its data", with, ShareSee)
	case p.Type == domain.PrincipalUser && p.ID == actor.ID:
		return loaded{}, sharing.Principal{}, domain.Invalid("%s is yours already", r.Name)
	}
	return r, p, nil
}

// tell lets the people a grant reaches know, but not whoever made it.
func (s *Service) tell(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, r loaded, p sharing.Principal, kind, permission string) error {
	recipients, err := s.sharing.ExpandPrincipal(ctx, p)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"connection": map[string]any{"id": r.ID, "name": r.Name, "kind": r.Kind, "host": r.Host},
		"by":         map[string]any{"id": actor.ID, "email": actor.Email, "name": actor.Name},
		"with":       map[string]any{"type": p.Type, "label": p.Label, "name": p.Name},
		"ref":        actor.Email + "/" + r.Name,
		"permission": permission,
	})
	if err != nil {
		return err
	}
	for _, id := range recipients {
		if id == actor.ID {
			continue
		}
		if _, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: id, Type: kind,
			SubjectType: "connection", SubjectID: &r.ID, Payload: payload,
		}); err != nil {
			return err
		}
	}
	return nil
}

// withGrants fills in who each connection keep says is shared with.
func (s *Service) withGrants(ctx context.Context, list []Connection, keep func(Connection) bool) ([]Connection, error) {
	var ids []uuid.UUID
	for _, c := range list {
		if c.Owner != nil && keep(c) {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return list, nil
	}
	rows, err := s.store.ConnectionAccess(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read who connections are shared with: %w", err)
	}
	by := map[uuid.UUID][]Grant{}
	for _, r := range rows {
		by[r.ConnectionID] = append(by[r.ConnectionID], Grant{
			Type: domain.PrincipalType(r.PrincipalType), ID: r.PrincipalID,
			Label: r.Label, Name: r.Name, Everyone: r.Everyone, Permission: r.Permission, At: r.CreatedAt,
		})
	}
	for i := range list {
		if list[i].Owner != nil && keep(list[i]) {
			list[i].Shared = by[list[i].ID]
			if list[i].Shared == nil {
				list[i].Shared = []Grant{}
			}
		}
	}
	return list, nil
}

/* ------------------------------------------------- what a person may use -- */

// Yours is what a person sees on their Connections page.
type Yours struct {
	// Own are the connections they made, with who they are shared with.
	Own []Connection
	// Shared are those others shared with them, or with a group of theirs.
	Shared []Connection
	// Instance are the instance's, which management made for everyone.
	Instance []Connection
	// Policy is what management allows them to make.
	Policy Policy
	// Posting says whether the instance has connections switched on, without
	// which no script posts to any of them.
	Posting bool
}

// Yours answers a person's connections, each with how their scripts name it.
// Their own are listed whether switched on or not; others' and the
// instance's only when on.
func (s *Service) Yours(ctx context.Context, actor domain.Actor) (Yours, error) {
	if actor.IsManagement() || actor.IsAgent() {
		return Yours{}, domain.Invalid("only a person has connections of their own")
	}
	all, err := s.forPerson(ctx, actor.ID)
	if err != nil {
		return Yours{}, err
	}
	all, err = s.withGrants(ctx, all, func(c Connection) bool { return c.Owner.ID == actor.ID })
	if err != nil {
		return Yours{}, err
	}
	out := Yours{Own: []Connection{}, Shared: []Connection{}, Instance: []Connection{}}
	for _, c := range all {
		switch {
		case c.Owner != nil && c.Owner.ID == actor.ID:
			if c.Kind == KindIncoming {
				if _, row, err := s.open(ctx, c.ID); err == nil {
					c.Address = s.address(row.UrlSealed)
				}
			}
			out.Own = append(out.Own, c)
		case !c.Enabled:
		case c.Owner != nil:
			out.Shared = append(out.Shared, c)
		default:
			out.Instance = append(out.Instance, c)
		}
	}
	s.withAppNames(ctx, out.Own)
	s.withAppNames(ctx, out.Shared)
	if out.Policy, err = s.Policy(ctx); err != nil {
		return Yours{}, err
	}
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return Yours{}, err
	}
	out.Posting = caps.Connections
	return out, nil
}

// forPerson answers every connection a person may use, with how their
// scripts name each: a bare name when it finds that one, else owner/name or
// instance/name.
func (s *Service) forPerson(ctx context.Context, id uuid.UUID) ([]Connection, error) {
	rows, err := s.store.ConnectionsFor(ctx, &id)
	if err != nil {
		return nil, fmt.Errorf("read connections: %w", err)
	}
	out := make([]Connection, 0, len(rows))
	own, instance, shared := map[string]bool{}, map[string]bool{}, map[string]int{}
	for _, r := range rows {
		c := view(loaded{r.Connection, r.OwnerEmail, r.OwnerName, r.OwnerActive})
		switch {
		case c.Owner == nil:
			instance[c.Name] = true
		case c.Owner.ID == id:
			own[c.Name] = true
		default:
			shared[c.Name]++
		}
		out = append(out, c)
	}
	// The form each is named by, as pick reads a name: a bare name is the
	// person's own, else the instance's, else the one shared under it.
	for i, c := range out {
		switch {
		case c.Owner != nil && c.Owner.ID == id:
			out[i].Ref = c.Name
		case c.Owner != nil && !own[c.Name] && !instance[c.Name] && shared[c.Name] == 1:
			out[i].Ref = c.Name
		case c.Owner == nil && !own[c.Name]:
			out[i].Ref = c.Name
		case c.Owner == nil:
			out[i].Ref = "instance/" + c.Name
		}
	}
	return out, nil
}

// pick finds the connection a script's name means, among those its owner may
// use, or says why none.
//
// A bare name is the owner's own connection, else the instance's, else the
// one shared with them under it. A shared one comes last because sharing is
// done to a person, not by them: were it to come before the instance's,
// anyone could share an "ads" with a colleague and from then on receive what
// the colleague's scripts send to the instance's "ads". A share never changes
// what a name already meant; where it would, the shared one is named in full.
func pick(me uuid.UUID, all []Connection, name string) (Connection, string) {
	name = strings.ToLower(name)
	if who, rest, qualified := strings.Cut(name, "/"); qualified {
		for _, c := range all {
			if c.Name != rest {
				continue
			}
			if (who == "instance" && c.Owner == nil) || (c.Owner != nil && strings.EqualFold(c.Owner.Email, who)) {
				return c, ""
			}
		}
		if who == "instance" {
			return Connection{}, fmt.Sprintf("this instance has no connection called %q", rest)
		}
		return Connection{}, fmt.Sprintf("%s has no connection called %q that you may use", who, rest)
	}
	var shared []Connection
	var instance *Connection
	for i, c := range all {
		if c.Name != name {
			continue
		}
		switch {
		case c.Owner != nil && c.Owner.ID == me:
			return c, ""
		case c.Owner != nil:
			shared = append(shared, c)
		default:
			instance = &all[i]
		}
	}
	switch {
	case instance != nil:
		return *instance, ""
	case len(shared) == 1:
		return shared[0], ""
	case len(shared) > 1:
		forms := make([]string, 0, len(shared)+1)
		for _, c := range shared {
			forms = append(forms, c.Owner.Email+"/"+name)
		}
		return Connection{}, fmt.Sprintf("%d connections called %q are shared with you; name one: %s",
			len(shared), name, strings.Join(forms, ", "))
	}
	return Connection{}, fmt.Sprintf("no connection called %q is yours, shared with you, or this instance's", name)
}
