package domain

import "github.com/google/uuid"

// The permission policy. Every surface -- the REST API, the MCP server, the
// automation sandbox -- routes through these functions, and the search index
// mirrors the same rules as ACL keys. One place to fix a rule is what makes
// those surfaces provably agree. See docs/permissions.md.

// Reason explains a permission decision. Decisions carry their reason so
// "why can this person see this?" is answerable long after the grant was made,
// and so a denial can be logged without guessing at the cause.
type Reason string

const (
	ReasonCreator     Reason = "creator"
	ReasonGrantedUser Reason = "granted_user"
	// ReasonGrantedGroup: reached through group membership rather than a
	// direct grant. Worth distinguishing -- it is the answer to "I never
	// shared this with them".
	ReasonGrantedGroup Reason = "granted_group"

	ReasonNoGrant Reason = "no_grant"
	// ReasonReadOnlyGrant: the actor can see it but not change it, nor share
	// it.
	ReasonReadOnlyGrant Reason = "read_only_grant"
	// ReasonImmutableSpace: raw is never writable, by anyone.
	ReasonImmutableSpace Reason = "immutable_space"
	// ReasonDeleted: the document is tombstoned and hidden.
	ReasonDeleted Reason = "deleted"
	// ReasonNotDeleted: restore was attempted on a document that is not deleted.
	ReasonNotDeleted Reason = "not_deleted"
	// ReasonNotOwner: deletion does not travel with a write grant.
	ReasonNotOwner Reason = "not_owner"
	// ReasonManageToken: the credential runs the instance and may not reach
	// its content, nor widen itself into a credential that could.
	ReasonManageToken Reason = "management_token"
	// ReasonWatchToken: a watch token reads how the instance is doing and
	// nothing else.
	ReasonWatchToken Reason = "watch_token"
	// ReasonManagement: management runs the instance and never reaches what it
	// holds. Every decision about a document says no to it first.
	ReasonManagement Reason = "management"
	// ReasonManagementOnly: running the instance is management's, and no
	// person's -- not even the first one.
	ReasonManagementOnly Reason = "management_only"
	// ReasonAgent: an agent reads what it was given and writes its own pages
	// in output; it shares, deletes and restores nothing (adr/0021).
	ReasonAgent Reason = "agent"
	// ReasonSignInToken: an AI tool's sign-in is for MCP, and the REST API
	// does not take it.
	ReasonSignInToken Reason = "sign_in_token"
	// ReasonAgentOutputOnly: an agent writes only to output.
	ReasonAgentOutputOnly Reason = "agent_output_only"
	// ReasonUnattended: a run nobody watches writes only its own pages in
	// output, and suggests the rest (adr/0060).
	ReasonUnattended Reason = "unattended run: it writes only its own pages in output; suggest_edit or put_question for the rest"
	// ReasonNotResponsible: only an agent's responsible people share with it.
	ReasonNotResponsible Reason = "not_responsible"
	// ReasonOthersGrant: an editor takes back only the shares they made.
	ReasonOthersGrant Reason = "others_grant"
	// ReasonQuarantined: management took the document out of circulation.
	// Its owner still reads and edits it; nobody shares it until it is
	// released.
	ReasonQuarantined Reason = "quarantined"
	// ReasonMemoryPage: a chat's memory of its person changes only by that
	// person, in the web app or by asking the chat (adr/0052).
	ReasonMemoryPage Reason = "memory_page"
	// ReasonConnectionData: the page holds data from a connection whose
	// owner has not shared it with the actor, to see or to use (adr/0038).
	// It holds for the page's creator too.
	ReasonConnectionData Reason = "connection_data"
)

// Decision is the result of a permission check.
type Decision struct {
	Allowed bool
	Reason  Reason
}

func allow(r Reason) Decision { return Decision{Allowed: true, Reason: r} }
func deny(r Reason) Decision  { return Decision{Allowed: false, Reason: r} }

// grantReason maps a matched grant to the reason it matched.
func grantReason(g Grant) Reason {
	if g.PrincipalType == PrincipalGroup {
		return ReasonGrantedGroup
	}
	return ReasonGrantedUser
}

// ExplainRead decides whether the actor may read the document.
//
// A tombstoned document is unreadable even by its creator: it has been removed
// from search and listings, and letting it be read through a direct reference
// would make deletion mean different things depending on how you arrived.
// Restoring it is a separate, narrower permission.
func ExplainRead(a Actor, d DocumentFacts) Decision {
	if a.IsManagement() {
		return deny(ReasonManagement)
	}
	if d.Deleted {
		return deny(ReasonDeleted)
	}
	if d.hidesData(a) {
		return deny(ReasonConnectionData)
	}
	if d.IsCreator(a) {
		return allow(ReasonCreator)
	}
	if g, ok := d.matchingGrant(a); ok {
		return allow(grantReason(g))
	}
	return deny(ReasonNoGrant)
}

// ExplainWrite decides whether the actor may change the document's content.
//
// Raw is immutable for everyone. That is checked before who is asking, because
// it is a property of the material rather than of the caller.
func ExplainWrite(a Actor, d DocumentFacts) Decision {
	if a.IsManagement() {
		return deny(ReasonManagement)
	}
	if d.Deleted {
		return deny(ReasonDeleted)
	}
	if d.Space.Immutable() {
		return deny(ReasonImmutableSpace)
	}
	// A run nobody watches changes nothing outside output (adr/0060).
	if a.Unattended && d.Space != SpaceOutput {
		return deny(ReasonUnattended)
	}
	if d.hidesData(a) {
		return deny(ReasonConnectionData)
	}
	if d.IsCreator(a) {
		return allow(ReasonCreator)
	}
	if g, ok := d.matchingGrant(a); ok {
		// An agent is given read; a write grant reaching it anyway changes
		// nothing: it does not edit what people wrote. Nor does a person's
		// unattended run.
		if g.Permission == PermissionWrite && !a.WritesAsAgent() {
			return allow(grantReason(g))
		}
		return deny(ReasonReadOnlyGrant)
	}
	return deny(ReasonNoGrant)
}

// ExplainMove decides whether the actor may change a document's address.
//
// Unlike ExplainWrite this ignores space immutability. Raw is immutable in the
// sense that its *content* is evidence and must not be rewritten; where that
// evidence is filed is not part of the evidence. Ingestion files raw documents
// under YYYY/MM, and forbidding anyone from ever reorganising that would be
// immutability enforced past the point it means anything.
func ExplainMove(a Actor, d DocumentFacts) Decision {
	if a.IsManagement() {
		return deny(ReasonManagement)
	}
	if d.Deleted {
		return deny(ReasonDeleted)
	}
	if a.Unattended && d.Space != SpaceOutput {
		return deny(ReasonUnattended)
	}
	if d.hidesData(a) {
		return deny(ReasonConnectionData)
	}
	if d.IsCreator(a) {
		return allow(ReasonCreator)
	}
	if g, ok := d.matchingGrant(a); ok {
		if g.Permission == PermissionWrite && !a.WritesAsAgent() {
			return allow(grantReason(g))
		}
		return deny(ReasonReadOnlyGrant)
	}
	return deny(ReasonNoGrant)
}

// ExplainShare decides whether the actor may grant others access.
//
// The creator may, and so may anyone holding a write grant, their own or a
// group's: whoever keeps a page up can bring the next person in (adr/0020).
// A reader may not. Provenance survives as the grants themselves: each names
// who made it, an editor takes back only their own, and the creator is told
// whenever someone else widens the audience.
func ExplainShare(a Actor, d DocumentFacts) Decision {
	if a.IsManagement() {
		return deny(ReasonManagement)
	}
	if d.Deleted {
		return deny(ReasonDeleted)
	}
	// Before who is asking: a quarantine holds for the owner too, and for
	// every path that grants -- a direct share, a share by tag, an accepted
	// suggestion, an automation -- because all of them ask here.
	if d.Quarantined {
		return deny(ReasonQuarantined)
	}
	// An agent never shares, whatever it holds: what it knows was chosen by
	// the people who answer for it, and it must not pass it on (adr/0021).
	if a.IsAgent() {
		return deny(ReasonAgent)
	}
	if a.Unattended {
		return deny(ReasonUnattended)
	}
	if d.hidesData(a) {
		return deny(ReasonConnectionData)
	}
	if d.IsCreator(a) {
		return allow(ReasonCreator)
	}
	if g, ok := d.matchingGrant(a); ok {
		if g.Permission == PermissionWrite {
			return allow(grantReason(g))
		}
		return deny(ReasonReadOnlyGrant)
	}
	return deny(ReasonNoGrant)
}

// ExplainRevoke decides whether the actor may take back one grant, made by
// grantedBy (nil when whoever made it is gone).
//
// Whoever may share may take back what they gave, and the creator may take
// back any grant. An editor cannot remove a share somebody else made, the
// creator's least of all: letting editors share widens who can bring people
// in without letting them push anyone out (adr/0020).
func ExplainRevoke(a Actor, d DocumentFacts, grantedBy *uuid.UUID) Decision {
	share := ExplainShare(a, d)
	if !share.Allowed || d.IsCreator(a) {
		return share
	}
	if grantedBy != nil && *grantedBy == a.ID {
		return share
	}
	return deny(ReasonOthersGrant)
}

// ExplainDelete decides whether the actor may tombstone the document.
//
// Raw is deletable even though it is not writable. Immutability is about not
// rewriting history; it is not a reason to be unable to remove material that
// should never have been ingested.
func ExplainDelete(a Actor, d DocumentFacts) Decision {
	if a.IsManagement() {
		return deny(ReasonManagement)
	}
	if d.Deleted {
		return deny(ReasonDeleted)
	}
	// Not even its own pages: those are its responsible people's to remove.
	if a.IsAgent() {
		return deny(ReasonAgent)
	}
	// Nor a person's unattended run: deleting waits for the person.
	if a.Unattended {
		return deny(ReasonUnattended)
	}
	if d.IsCreator(a) {
		return allow(ReasonCreator)
	}
	if _, ok := d.matchingGrant(a); ok {
		return deny(ReasonNotOwner)
	}
	return deny(ReasonNoGrant)
}

// ExplainRestore decides whether the actor may clear a tombstone.
//
// Anyone who could read the document before it was deleted may restore it:
// the creator, or anyone holding a grant. Accidental deletion in a
// knowledge base costs more than accidental restoration, and every restore is
// recorded against the person who did it.
//
// Grants are what makes "had access before deletion" checkable after the fact.
// They survive a tombstone -- only a hard purge removes them -- and no person
// can add one to a deleted document, because ExplainShare denies it. So the
// grants on a tombstone are those it had at the moment of deletion, less any
// management took away since; the one exception is a release that gives back
// the shares a quarantine held, which were the document's before it was
// held.
//
// Linking to a document grants nothing. A link is text in somebody else's
// document; it conveys no relationship to the target.
func ExplainRestore(a Actor, d DocumentFacts) Decision {
	if a.IsManagement() {
		return deny(ReasonManagement)
	}
	if !d.Deleted {
		return deny(ReasonNotDeleted)
	}
	if a.IsAgent() {
		return deny(ReasonAgent)
	}
	if a.Unattended {
		return deny(ReasonUnattended)
	}
	if d.hidesData(a) {
		return deny(ReasonConnectionData)
	}
	if d.IsCreator(a) {
		return allow(ReasonCreator)
	}
	if g, ok := d.matchingGrant(a); ok {
		return allow(grantReason(g))
	}
	return deny(ReasonNoGrant)
}

// ExplainCreate decides whether the actor may create a document in a space.
//
// Raw is populated by the ingestion pipeline, which constructs documents
// internally rather than going through this path. Nobody hand-writes evidence.
func ExplainCreate(a Actor, s Space) Decision {
	if a.IsManagement() {
		return deny(ReasonManagement)
	}
	if s.Immutable() {
		return deny(ReasonImmutableSpace)
	}
	// An agent's notes and drafts, never the wiki people curate (adr/0021).
	if a.IsAgent() && s != SpaceOutput {
		return deny(ReasonAgentOutputOnly)
	}
	if a.Unattended && s != SpaceOutput {
		return deny(ReasonUnattended)
	}
	return allow(ReasonCreator)
}

// Boolean wrappers, for call sites that do not need the reason.

func CanRead(a Actor, d DocumentFacts) bool    { return ExplainRead(a, d).Allowed }
func CanWrite(a Actor, d DocumentFacts) bool   { return ExplainWrite(a, d).Allowed }
func CanMove(a Actor, d DocumentFacts) bool    { return ExplainMove(a, d).Allowed }
func CanShare(a Actor, d DocumentFacts) bool   { return ExplainShare(a, d).Allowed }
func CanDelete(a Actor, d DocumentFacts) bool  { return ExplainDelete(a, d).Allowed }
func CanRestore(a Actor, d DocumentFacts) bool { return ExplainRestore(a, d).Allowed }
func CanCreate(a Actor, s Space) bool          { return ExplainCreate(a, s).Allowed }

// Access summarises what an actor may do with a document, for returning
// alongside it in an API or MCP response.
type Access struct {
	CanRead    bool `json:"can_read"`
	CanWrite   bool `json:"can_write"`
	CanShare   bool `json:"can_share"`
	CanDelete  bool `json:"can_delete"`
	CanRestore bool `json:"can_restore"`
	// CanMove is separate from CanWrite because raw documents are never
	// written but may be refiled by whoever brought them in.
	CanMove bool `json:"can_move"`
}

func AccessFor(a Actor, d DocumentFacts) Access {
	// Viewing as an agent is looking, never doing: whatever the agent may do
	// with its own pages, the person looking through its eyes does nothing.
	if a.ViewedBy != uuid.Nil {
		return Access{CanRead: CanRead(a, d)}
	}
	return Access{
		CanRead:    CanRead(a, d),
		CanWrite:   CanWrite(a, d),
		CanShare:   CanShare(a, d),
		CanDelete:  CanDelete(a, d),
		CanRestore: CanRestore(a, d),
		CanMove:    CanMove(a, d),
	}
}
