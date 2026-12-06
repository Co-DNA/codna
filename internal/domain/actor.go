package domain

import (
	"slices"

	"github.com/google/uuid"
)

// AuthMethod records how an actor proved who they are. It never affects
// permissions -- an agent authenticating with an OIDC token has precisely the
// access of the person that token identifies -- but it is carried so audit
// entries can answer "who did this, and through what".
type AuthMethod string

const (
	// AuthSession is a web UI login.
	AuthSession AuthMethod = "session"
	// AuthOIDC is a bearer token from the deployment's identity provider,
	// which is how MCP clients authenticate. See docs/adr/0012.
	AuthOIDC AuthMethod = "oidc"
	// AuthAutomation is a script running as its owner.
	AuthAutomation AuthMethod = "automation"
	// AuthToken is a service token: management's credential, held by a
	// console or an operator's tooling. Accepted by the REST API only.
	AuthToken AuthMethod = "token"
	// AuthCLI is the codna command on the host, acting as management.
	AuthCLI AuthMethod = "cli"
	// AuthViewAs is a responsible person viewing as their agent, read only
	// (docs/adr/0021). The actor is the agent's; ViewedBy is the person.
	AuthViewAs AuthMethod = "view_as"
)

// Kind is what sort of principal an actor is.
type Kind string

const (
	// KindPerson signs in, and reads and writes the knowledge base: what they
	// created, and what was shared with them or with a group they are in.
	KindPerson Kind = "person"
	// KindManagement runs the instance -- people, groups, tokens, status -- and
	// never reaches what it holds. There is one, built in: every manage token
	// and the codna command on the host act as it. See docs/adr/0013.
	KindManagement Kind = "management"
	// KindAgent is an agent built elsewhere and connected over MCP as itself
	// (docs/adr/0021). It reads what its responsible people shared with it,
	// writes only to output, is in no group, and never shares.
	KindAgent Kind = "agent"
)

// ManagementID is the built-in management principal, fixed by migration 00002.
var ManagementID = uuid.MustParse("00000000-0000-0000-0000-000000000001")

// EveryoneGroupID is the built-in group every person is in, fixed by
// migration 00002. Membership is never stored: GroupIDs carries it for every
// person, so someone who joins later is in it from their first request.
var EveryoneGroupID = uuid.MustParse("00000000-0000-0000-0000-000000000002")

// TokenScopeManage is a service token's usual scope. A token is
// management's credential: it runs the instance, and no route lets it read
// or change a page. What running the instance can still reach is said in
// docs/permissions.md: management is the operator, and is trusted.
const TokenScopeManage = "manage"

// TokenScopeWatch is the scope of a token that only looks: how the instance
// is doing and how much it is used. It changes nothing, so a monitor holding
// one cannot add a person, issue a token or move what someone owns.
const TokenScopeWatch = "watch"

// Actor is the authenticated caller. Every operation in CoDNA takes one, and
// the permission policy consults nothing else.
type Actor struct {
	ID    uuid.UUID
	Email string
	Name  string
	// Kind is a person, management or an agent. The zero value is a person,
	// so an actor built for a person anywhere in the code is one.
	Kind Kind
	// GroupIDs is every group the actor belongs to, resolved at authentication
	// time. Group membership is expanded here rather than baked into the search
	// index, so adding someone to a group costs no reindexing.
	GroupIDs []uuid.UUID
	Via      AuthMethod
	// TokenID is the service token management acts through, when it does, so
	// what it did can be traced to the credential.
	TokenID uuid.UUID
	// Watching is management through a watch token (TokenScopeWatch): it
	// reaches the routes that say how the instance is doing, and no other.
	Watching bool
	// StewardOf is every agent this person answers for (docs/adr/0021),
	// resolved at authentication like GroupIDs. On those agents' pages they
	// stand in for the creator.
	StewardOf []uuid.UUID
	// ViewedBy is the person viewing as this agent, when the actor is an
	// agent seen through a responsible person's eyes: read only, whatever
	// the agent itself may do.
	ViewedBy uuid.UUID
	// Asker is the person an agent answers when CoDNA runs it for them
	// (docs/adr/0051): a page holding a connection's data is read only if
	// that person may see the data too (docs/adr/0038).
	Asker *Asker
	// Unattended is a person's AI tool on a run nobody watches, connected
	// at /mcp/unattended (docs/adr/0060). It reads as the person and writes
	// as an agent would: its own pages in output, and suggestions.
	Unattended bool
}

// Asker is the person an asked agent answers, with their groups.
type Asker struct {
	ID       uuid.UUID
	GroupIDs []uuid.UUID
}

// Management is the management principal acting through via: a service
// token (with its id) or the command line.
func Management(via AuthMethod, tokenID uuid.UUID) Actor {
	return Actor{ID: ManagementID, Name: "Management", Kind: KindManagement, Via: via, TokenID: tokenID}
}

// Watch is management looking through a watch token: nothing but the routes
// that say how the instance is doing.
func Watch(tokenID uuid.UUID) Actor {
	a := Management(AuthToken, tokenID)
	a.Watching = true
	return a
}

// IsManagement reports the management principal, which may run the instance
// and may never reach its content.
func (a Actor) IsManagement() bool { return a.Kind == KindManagement }

// IsAgent reports an agent: a member that reads what was shared with it and
// writes only its own pages in output.
func (a Actor) IsAgent() bool { return a.Kind == KindAgent }

// WritesAsAgent reports an actor held to an agent's writing: an agent, or
// a person's unattended run (docs/adr/0060). Neither changes what people
// wrote; both write their own pages in output and suggest the rest.
func (a Actor) WritesAsAgent() bool { return a.IsAgent() || a.Unattended }

// AclKeys returns every principal key that should grant this actor access:
// their own, plus one per group. Used to build Typesense filters and to match
// grants in Postgres.
//
// Management has none, so a filter built from its keys matches nothing.
func (a Actor) AclKeys() []AclKey {
	if a.IsManagement() {
		return nil
	}
	keys := make([]AclKey, 0, len(a.GroupIDs)+1)
	keys = append(keys, NewAclKey(PrincipalUser, a.ID))
	for _, g := range a.GroupIDs {
		keys = append(keys, NewAclKey(PrincipalGroup, g))
	}
	return keys
}

// Grant is one row of a document's ACL.
type Grant struct {
	PrincipalType PrincipalType
	PrincipalID   uuid.UUID
	Permission    Permission
}

// DocumentFacts is everything the policy needs about a document. It is
// storage-agnostic on purpose, so the same functions serve a row read from
// Postgres and a hit returned by Typesense.
type DocumentFacts struct {
	ID        uuid.UUID
	Space     Space
	Status    DocumentStatus
	CreatedBy uuid.UUID
	// Deleted reports whether the document is tombstoned.
	Deleted bool
	// Quarantined reports a document management took out of circulation: its
	// shares were moved aside, and none can be made until it is released.
	Quarantined bool
	Grants      []Grant
	// Sources are the connections whose data an automation wrote into it
	// (docs/adr/0038). Whoever may not see one's data does not reach the page,
	// whatever grant or ownership would let them.
	Sources []Source
}

// IsCreator reports whether the actor created this document. Creator access is
// implicit and carries no ACL row -- a self-grant on every document would be
// redundant data that can drift out of agreement with created_by.
//
// The people responsible for an agent stand in for it as the creator of what
// it wrote (docs/adr/0021): they read, edit, share and delete those pages, by
// a rule rather than by grants, so the pages follow the list as it changes.
func (d DocumentFacts) IsCreator(a Actor) bool {
	if d.CreatedBy == uuid.Nil {
		return false
	}
	return d.CreatedBy == a.ID || slices.Contains(a.StewardOf, d.CreatedBy)
}

// matchingGrant returns the grant that applies to this actor, if any,
// preferring a write grant over a read grant when both exist (a direct user
// grant of read plus a group grant of write should be treated as write).
func (d DocumentFacts) matchingGrant(a Actor) (Grant, bool) {
	keys := make(map[AclKey]struct{}, len(a.GroupIDs)+1)
	for _, k := range a.AclKeys() {
		keys[k] = struct{}{}
	}

	var found Grant
	var ok bool
	for _, g := range d.Grants {
		if _, match := keys[NewAclKey(g.PrincipalType, g.PrincipalID)]; !match {
			continue
		}
		if !ok || g.Permission == PermissionWrite {
			found, ok = g, true
		}
	}
	return found, ok
}
