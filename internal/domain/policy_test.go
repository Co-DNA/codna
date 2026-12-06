package domain

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
)

// The permission matrix from docs/permissions.md, asserted exhaustively.
//
// This test enumerates every (relation x space x operation) combination rather
// than sampling interesting ones. Permission bugs are the most expensive kind
// CoDNA can have, and the failure mode of a sampled test is that the case
// nobody thought of is the case that leaks.

var (
	creatorID = uuid.MustParse("00000000-0000-0000-0000-0000000000c1")
	otherID   = uuid.MustParse("00000000-0000-0000-0000-0000000000e1")
	groupID   = uuid.MustParse("00000000-0000-0000-0000-0000000000f1")
	docID     = uuid.MustParse("00000000-0000-0000-0000-0000000000d1")
)

// relation names how the actor under test relates to the document.
type relation string

const (
	relCreator    relation = "creator"
	relGrantWrite relation = "granted_write"
	relGrantRead  relation = "granted_read"
	relGroupWrite relation = "group_write"
	relGroupRead  relation = "group_read"
	// relEveryoneRead: shared with the built-in group every person is in.
	relEveryoneRead relation = "everyone_read"
	// relEveryoneWrite: everyone may edit, so everyone may share (adr/0020).
	relEveryoneWrite relation = "everyone_write"
	relUnrelated     relation = "unrelated"
	// Management runs the instance and never reaches its content -- not with
	// nothing, not with a grant made to its id, not as a document's recorded
	// creator. None of these can happen through the services; the policy
	// refuses them anyway.
	relManagement        relation = "management"
	relManagementGranted relation = "management_with_a_grant"
	relManagementCreator relation = "management_as_creator"
	// An agent (adr/0021) reads what it was given and writes only what it
	// wrote: a write grant reaching it changes nothing, and it shares,
	// deletes and restores nothing, its own pages included.
	relAgentCreator    relation = "agent_as_creator"
	relAgentGrantRead  relation = "agent_granted_read"
	relAgentGrantWrite relation = "agent_granted_write"
	relAgentUnrelated  relation = "agent_unrelated"
	// relSteward is a person responsible for the agent that wrote the page:
	// they stand in for its creator (adr/0021).
	relSteward relation = "responsible_for_its_agent"
)

var allRelations = []relation{
	relCreator, relGrantWrite, relGrantRead, relGroupWrite, relGroupRead,
	relEveryoneRead, relEveryoneWrite, relUnrelated,
	relManagement, relManagementGranted, relManagementCreator,
	relAgentCreator, relAgentGrantRead, relAgentGrantWrite, relAgentUnrelated,
	relSteward,
}

func build(r relation, space Space, deleted bool) (Actor, DocumentFacts) {
	doc := DocumentFacts{
		ID: docID, Space: space, Status: StatusActive,
		CreatedBy: creatorID, Deleted: deleted,
	}
	actor := Actor{ID: otherID, Kind: KindPerson, Via: AuthSession}

	switch r {
	case relManagement:
		actor = Management(AuthToken, uuid.New())
	case relManagementGranted:
		actor = Management(AuthToken, uuid.New())
		doc.Grants = []Grant{{PrincipalUser, ManagementID, PermissionWrite}}
	case relManagementCreator:
		actor = Management(AuthCLI, uuid.Nil)
		doc.CreatedBy = ManagementID
	case relEveryoneRead:
		actor.GroupIDs = []uuid.UUID{EveryoneGroupID}
		doc.Grants = []Grant{{PrincipalGroup, EveryoneGroupID, PermissionRead}}
	case relEveryoneWrite:
		actor.GroupIDs = []uuid.UUID{EveryoneGroupID}
		doc.Grants = []Grant{{PrincipalGroup, EveryoneGroupID, PermissionWrite}}
	case relCreator:
		actor.ID = creatorID
	case relGrantWrite:
		doc.Grants = []Grant{{PrincipalUser, otherID, PermissionWrite}}
	case relGrantRead:
		doc.Grants = []Grant{{PrincipalUser, otherID, PermissionRead}}
	case relGroupWrite:
		actor.GroupIDs = []uuid.UUID{groupID}
		doc.Grants = []Grant{{PrincipalGroup, groupID, PermissionWrite}}
	case relGroupRead:
		actor.GroupIDs = []uuid.UUID{groupID}
		doc.Grants = []Grant{{PrincipalGroup, groupID, PermissionRead}}
	case relUnrelated:
		// no grants, not the creator
	case relAgentCreator:
		actor = Actor{ID: creatorID, Kind: KindAgent, Via: AuthOIDC}
	case relAgentGrantRead:
		actor = Actor{ID: otherID, Kind: KindAgent, Via: AuthOIDC}
		doc.Grants = []Grant{{PrincipalUser, otherID, PermissionRead}}
	case relAgentGrantWrite:
		actor = Actor{ID: otherID, Kind: KindAgent, Via: AuthOIDC}
		doc.Grants = []Grant{{PrincipalUser, otherID, PermissionWrite}}
	case relAgentUnrelated:
		actor = Actor{ID: otherID, Kind: KindAgent, Via: AuthOIDC}
	case relSteward:
		actor.StewardOf = []uuid.UUID{creatorID}
	}
	return actor, doc
}

type ops struct{ read, write, share, del bool }

// Expected outcomes for a live (non-deleted) document.
//
// Three rules cut across the table and are the ones worth staring at:
//   - raw is never writable, for anyone
//   - share travels with a write grant, and never with a read one; delete
//     never travels with any grant
//   - management reaches nothing, whatever the document says about it
var liveMatrix = map[relation]map[Space]ops{
	relManagement:        {SpaceRaw: {}, SpaceWiki: {}, SpaceOutput: {}},
	relManagementGranted: {SpaceRaw: {}, SpaceWiki: {}, SpaceOutput: {}},
	relManagementCreator: {SpaceRaw: {}, SpaceWiki: {}, SpaceOutput: {}},
	relEveryoneRead: {
		SpaceRaw:    {read: true, write: false, share: false, del: false},
		SpaceWiki:   {read: true, write: false, share: false, del: false},
		SpaceOutput: {read: true, write: false, share: false, del: false},
	},
	relEveryoneWrite: {
		SpaceRaw:    {read: true, write: false, share: true, del: false},
		SpaceWiki:   {read: true, write: true, share: true, del: false},
		SpaceOutput: {read: true, write: true, share: true, del: false},
	},
	relCreator: {
		SpaceRaw:    {read: true, write: false, share: true, del: true},
		SpaceWiki:   {read: true, write: true, share: true, del: true},
		SpaceOutput: {read: true, write: true, share: true, del: true},
	},
	relGrantWrite: {
		SpaceRaw:    {read: true, write: false, share: true, del: false},
		SpaceWiki:   {read: true, write: true, share: true, del: false},
		SpaceOutput: {read: true, write: true, share: true, del: false},
	},
	relGroupWrite: {
		SpaceRaw:    {read: true, write: false, share: true, del: false},
		SpaceWiki:   {read: true, write: true, share: true, del: false},
		SpaceOutput: {read: true, write: true, share: true, del: false},
	},
	relGrantRead: {
		SpaceRaw:    {read: true, write: false, share: false, del: false},
		SpaceWiki:   {read: true, write: false, share: false, del: false},
		SpaceOutput: {read: true, write: false, share: false, del: false},
	},
	relGroupRead: {
		SpaceRaw:    {read: true, write: false, share: false, del: false},
		SpaceWiki:   {read: true, write: false, share: false, del: false},
		SpaceOutput: {read: true, write: false, share: false, del: false},
	},
	relUnrelated: {
		SpaceRaw:    {},
		SpaceWiki:   {},
		SpaceOutput: {},
	},
	relAgentCreator: {
		SpaceRaw:    {read: true, write: false, share: false, del: false},
		SpaceWiki:   {read: true, write: true, share: false, del: false},
		SpaceOutput: {read: true, write: true, share: false, del: false},
	},
	relAgentGrantRead: {
		SpaceRaw:    {read: true},
		SpaceWiki:   {read: true},
		SpaceOutput: {read: true},
	},
	relAgentGrantWrite: {
		SpaceRaw:    {read: true},
		SpaceWiki:   {read: true},
		SpaceOutput: {read: true},
	},
	relAgentUnrelated: {
		SpaceRaw:    {},
		SpaceWiki:   {},
		SpaceOutput: {},
	},
	relSteward: {
		SpaceRaw:    {read: true, write: false, share: true, del: true},
		SpaceWiki:   {read: true, write: true, share: true, del: true},
		SpaceOutput: {read: true, write: true, share: true, del: true},
	},
}

func TestPermissionMatrix_LiveDocument(t *testing.T) {
	for _, r := range allRelations {
		for _, space := range AllSpaces {
			want, ok := liveMatrix[r][space]
			if !ok {
				t.Fatalf("matrix has no entry for %s/%s -- a relation or space was added without deciding its permissions", r, space)
			}
			actor, doc := build(r, space, false)

			t.Run(fmt.Sprintf("%s/%s", r, space), func(t *testing.T) {
				check(t, "read", CanRead(actor, doc), want.read, ExplainRead(actor, doc))
				check(t, "write", CanWrite(actor, doc), want.write, ExplainWrite(actor, doc))
				check(t, "share", CanShare(actor, doc), want.share, ExplainShare(actor, doc))
				check(t, "delete", CanDelete(actor, doc), want.del, ExplainDelete(actor, doc))
			})
		}
	}
}

// A tombstoned document is unreadable and unchangeable by everyone. Only
// restore is available, to whoever could read it before -- never management.
func TestPermissionMatrix_DeletedDocument(t *testing.T) {
	for _, r := range allRelations {
		for _, space := range AllSpaces {
			actor, doc := build(r, space, true)
			// Anyone who could read it before deletion may restore it --
			// which is everyone except an actor with no relationship at all.
			wantRestore := r != relUnrelated && r != relManagement &&
				r != relManagementGranted && r != relManagementCreator &&
				r != relAgentCreator && r != relAgentGrantRead &&
				r != relAgentGrantWrite && r != relAgentUnrelated

			t.Run(fmt.Sprintf("%s/%s", r, space), func(t *testing.T) {
				check(t, "read", CanRead(actor, doc), false, ExplainRead(actor, doc))
				check(t, "write", CanWrite(actor, doc), false, ExplainWrite(actor, doc))
				check(t, "share", CanShare(actor, doc), false, ExplainShare(actor, doc))
				check(t, "delete", CanDelete(actor, doc), false, ExplainDelete(actor, doc))
				check(t, "restore", CanRestore(actor, doc), wantRestore, ExplainRestore(actor, doc))
			})
		}
	}
}

func check(t *testing.T, op string, got, want bool, d Decision) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v (reason: %s)", op, got, want, d.Reason)
	}
}

func TestRestoreDeniedOnLiveDocument(t *testing.T) {
	actor, doc := build(relCreator, SpaceWiki, false)
	d := ExplainRestore(actor, doc)
	if d.Allowed || d.Reason != ReasonNotDeleted {
		t.Errorf("restore on a live document = %+v, want denied/not_deleted", d)
	}
}

// A group grant of write must beat a direct user grant of read. Taking the
// first matching grant instead of the strongest would silently downgrade
// someone's access depending on row order.
func TestStrongestGrantWins(t *testing.T) {
	actor := Actor{ID: otherID, GroupIDs: []uuid.UUID{groupID}}
	doc := DocumentFacts{
		ID: docID, Space: SpaceWiki, CreatedBy: creatorID,
		Grants: []Grant{
			{PrincipalUser, otherID, PermissionRead},
			{PrincipalGroup, groupID, PermissionWrite},
		},
	}
	if !CanWrite(actor, doc) {
		t.Error("read grant listed before a group write grant blocked write")
	}

	// And in the other order, to prove it is not accidentally order-dependent.
	doc.Grants[0], doc.Grants[1] = doc.Grants[1], doc.Grants[0]
	if !CanWrite(actor, doc) {
		t.Error("grant order changed the outcome")
	}
}

// A grant naming a group the actor does not belong to must not apply.
func TestGroupGrantRequiresMembership(t *testing.T) {
	actor := Actor{ID: otherID} // no groups
	doc := DocumentFacts{
		ID: docID, Space: SpaceWiki, CreatedBy: creatorID,
		Grants: []Grant{{PrincipalGroup, groupID, PermissionWrite}},
	}
	if CanRead(actor, doc) {
		t.Error("a group grant applied to a non-member")
	}
}

// A document with no creator recorded must not grant access to an actor whose
// ID is also zero. Comparing two zero UUIDs is the kind of thing that passes
// every ordinary test and fails catastrophically once.
func TestZeroUUIDIsNotCreator(t *testing.T) {
	actor := Actor{} // ID is uuid.Nil
	doc := DocumentFacts{ID: docID, Space: SpaceWiki}
	if CanRead(actor, doc) {
		t.Error("zero-valued actor matched a document with no creator")
	}
}

func TestCreateInSpace(t *testing.T) {
	actor := Actor{ID: otherID}
	for _, space := range AllSpaces {
		want := space != SpaceRaw
		if got := CanCreate(actor, space); got != want {
			t.Errorf("create in %s = %v, want %v", space, got, want)
		}
		// Management writes nothing, anywhere.
		if CanCreate(Management(AuthToken, uuid.New()), space) {
			t.Errorf("management may create in %s", space)
		}
	}
}

// Management has no keys, so a search filter built from them matches nothing.
func TestManagementHasNoAclKeys(t *testing.T) {
	for _, m := range []Actor{Management(AuthToken, uuid.New()), Management(AuthCLI, uuid.Nil)} {
		m.GroupIDs = []uuid.UUID{groupID, EveryoneGroupID} // even if something put some there
		if keys := m.AclKeys(); len(keys) != 0 {
			t.Errorf("management via %s has keys %v", m.Via, keys)
		}
	}
}

func TestAclKeys(t *testing.T) {
	a := Actor{ID: otherID, GroupIDs: []uuid.UUID{groupID}}
	keys := a.AclKeys()
	want := []AclKey{
		AclKey("user:" + otherID.String()),
		AclKey("group:" + groupID.String()),
	}
	if len(keys) != len(want) {
		t.Fatalf("got %d keys, want %d", len(keys), len(want))
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Errorf("key[%d] = %q, want %q", i, keys[i], want[i])
		}
	}
}

func TestAccessForReportsAllOperations(t *testing.T) {
	actor, doc := build(relGrantRead, SpaceWiki, false)
	got := AccessFor(actor, doc)
	want := Access{CanRead: true}
	if got != want {
		t.Errorf("AccessFor = %+v, want %+v", got, want)
	}
}

// Restore is available to anyone who had access before deletion, and to nobody
// else. Linking to a document is not access.
func TestRestoreRequiresPriorAccess(t *testing.T) {
	cases := []struct {
		name  string
		rel   relation
		allow bool
	}{
		{"creator", relCreator, true},
		{"management", relManagement, false},
		{"everyone", relEveryoneRead, true},
		{"read grant", relGrantRead, true},
		{"write grant", relGrantWrite, true},
		{"group grant", relGroupRead, true},
		{"no relationship", relUnrelated, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			actor, doc := build(c.rel, SpaceWiki, true)
			d := ExplainRestore(actor, doc)
			if d.Allowed != c.allow {
				t.Errorf("restore = %v (%s), want %v", d.Allowed, d.Reason, c.allow)
			}
		})
	}
}

// Someone who merely links to a document has no relationship to it. The link
// lives in their own document and conveys nothing about the target.
func TestLinkingConfersNoAccess(t *testing.T) {
	linker := Actor{ID: otherID}
	target := DocumentFacts{ID: docID, Space: SpaceWiki, CreatedBy: creatorID}

	for _, deleted := range []bool{false, true} {
		target.Deleted = deleted
		if CanRead(linker, target) {
			t.Errorf("deleted=%v: linking granted read", deleted)
		}
		if CanWrite(linker, target) {
			t.Errorf("deleted=%v: linking granted write", deleted)
		}
		if CanShare(linker, target) {
			t.Errorf("deleted=%v: linking granted share", deleted)
		}
		if CanDelete(linker, target) {
			t.Errorf("deleted=%v: linking granted delete", deleted)
		}
		if CanRestore(linker, target) {
			t.Errorf("deleted=%v: linking granted restore", deleted)
		}
	}
}

// Moving a raw document reorganises where evidence is filed without altering
// it, so immutability must not block it -- unlike editing its content.
func TestMoveIgnoresSpaceImmutability(t *testing.T) {
	for _, r := range []relation{relCreator, relGrantWrite, relGroupWrite} {
		actor, doc := build(r, SpaceRaw, false)
		if CanWrite(actor, doc) {
			t.Errorf("%s: raw content should not be writable", r)
		}
		if !CanMove(actor, doc) {
			t.Errorf("%s: raw should be movable (%s)", r, ExplainMove(actor, doc).Reason)
		}
	}

	// A read grant still confers nothing, and a tombstone stops moves.
	actor, doc := build(relGrantRead, SpaceRaw, false)
	if CanMove(actor, doc) {
		t.Error("a read grant allowed a move")
	}
	actor, doc = build(relCreator, SpaceRaw, true)
	if CanMove(actor, doc) {
		t.Error("a deleted document was movable")
	}
}

// Access carries CanMove separately from CanWrite: a raw document is never
// written, but whoever brought it in may refile it.
func TestAccessCarriesCanMove(t *testing.T) {
	raw := DocumentFacts{ID: docID, Space: SpaceRaw, Status: StatusActive, CreatedBy: creatorID}
	creator := Actor{ID: creatorID}
	access := AccessFor(creator, raw)
	if !access.CanMove || access.CanWrite {
		t.Errorf("creator of a raw document: %+v; want move without write", access)
	}
	reader := Actor{ID: otherID}
	raw.Grants = []Grant{{PrincipalType: PrincipalUser, PrincipalID: otherID, Permission: PermissionRead}}
	if AccessFor(reader, raw).CanMove {
		t.Error("a read-only grantee may move")
	}
	if got, want := AccessFor(reader, raw).CanMove, CanMove(reader, raw); got != want {
		t.Errorf("AccessFor and CanMove disagree: %v vs %v", got, want)
	}
}

// An editor takes back only the shares they made; the creator takes back any.
// Nobody who may not share takes back anything (adr/0020).
func TestRevokeIsTheSharersOrTheCreators(t *testing.T) {
	editor := otherID
	third := uuid.MustParse("00000000-0000-0000-0000-0000000000e2")
	cases := []struct {
		name      string
		rel       relation
		grantedBy *uuid.UUID
		allow     bool
	}{
		{"creator, own grant", relCreator, &creatorID, true},
		{"creator, an editor's grant", relCreator, &editor, true},
		{"creator, a gone sharer's grant", relCreator, nil, true},
		{"editor, own grant", relGrantWrite, &editor, true},
		{"group editor, own grant", relGroupWrite, &editor, true},
		{"editor, the creator's grant", relGrantWrite, &creatorID, false},
		{"editor, another editor's grant", relGrantWrite, &third, false},
		{"editor, a gone sharer's grant", relGrantWrite, nil, false},
		{"reader, a grant they once made", relGrantRead, &editor, false},
		{"unrelated", relUnrelated, &editor, false},
		{"management", relManagement, &editor, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			actor, doc := build(c.rel, SpaceWiki, false)
			if d := ExplainRevoke(actor, doc, c.grantedBy); d.Allowed != c.allow {
				t.Errorf("revoke = %v (%s), want %v", d.Allowed, d.Reason, c.allow)
			}
		})
	}

	// A quarantine holds for revoking as for sharing: its shares were moved
	// aside, and there is nothing of anyone's to take back.
	actor, doc := build(relCreator, SpaceWiki, false)
	doc.Quarantined = true
	if ExplainRevoke(actor, doc, &creatorID).Allowed {
		t.Error("a quarantined page's grant was revocable")
	}
}

// An agent creates only in output: its notes and drafts, never the wiki
// people curate, and never raw, which nobody writes by hand.
func TestAnAgentCreatesOnlyInOutput(t *testing.T) {
	agent := Actor{ID: otherID, Kind: KindAgent, Via: AuthOIDC}
	for _, space := range AllSpaces {
		if got, want := CanCreate(agent, space), space == SpaceOutput; got != want {
			t.Errorf("an agent creating in %s = %v, want %v", space, got, want)
		}
	}
	// Moving a page of its own is changing its address, which it may; the
	// move service decides where a page may go.
	_, doc := build(relAgentCreator, SpaceOutput, false)
	if !CanMove(Actor{ID: creatorID, Kind: KindAgent}, doc) {
		t.Error("an agent could not move its own page")
	}
	if CanMove(agent, DocumentFacts{ID: docID, Space: SpaceWiki, CreatedBy: creatorID,
		Grants: []Grant{{PrincipalUser, otherID, PermissionWrite}}}) {
		t.Error("an agent moved a page it was given")
	}
}

// Viewing as an agent is looking: the access a page reports is read at most,
// even on the agent's own pages, which it may change itself.
func TestViewingAsAnAgentIsReadOnly(t *testing.T) {
	viewing := Actor{ID: creatorID, Kind: KindAgent, Via: AuthViewAs, ViewedBy: otherID}
	_, doc := build(relAgentCreator, SpaceOutput, false)
	if got := AccessFor(viewing, doc); got != (Access{CanRead: true}) {
		t.Errorf("viewing as an agent, its own page = %+v, want read only", got)
	}
	_, unrelated := build(relAgentUnrelated, SpaceWiki, false)
	stranger := Actor{ID: otherID, Kind: KindAgent, Via: AuthViewAs, ViewedBy: creatorID}
	if got := AccessFor(stranger, unrelated); got != (Access{}) {
		t.Errorf("viewing as an agent, a page it cannot see = %+v, want nothing", got)
	}
}

// A person's unattended run (adr/0060) reads as the person and writes as an
// agent would: its own pages in output, nothing people wrote, and it shares,
// deletes and restores nothing.
func TestAnUnattendedRunWritesAsAnAgent(t *testing.T) {
	run := Actor{ID: creatorID, Via: AuthOIDC, Unattended: true}
	for _, space := range AllSpaces {
		if got, want := CanCreate(run, space), space == SpaceOutput; got != want {
			t.Errorf("an unattended run creating in %s = %v, want %v", space, got, want)
		}
	}
	ownWiki := DocumentFacts{ID: docID, Space: SpaceWiki, CreatedBy: creatorID}
	ownOutput := DocumentFacts{ID: docID, Space: SpaceOutput, CreatedBy: creatorID}
	givenOutput := DocumentFacts{ID: docID, Space: SpaceOutput, CreatedBy: otherID,
		Grants: []Grant{{PrincipalUser, creatorID, PermissionWrite}}}
	if got := AccessFor(run, ownWiki); !got.CanRead || got.CanWrite || got.CanShare || got.CanDelete {
		t.Errorf("its person's own wiki page = %+v, want read only", got)
	}
	if got := AccessFor(run, ownOutput); !got.CanRead || !got.CanWrite || got.CanShare || got.CanDelete {
		t.Errorf("its person's own output page = %+v, want read and write", got)
	}
	if got := AccessFor(run, givenOutput); !got.CanRead || got.CanWrite {
		t.Errorf("an output page shared to edit = %+v, want read only", got)
	}
	if CanMove(run, ownWiki) || !CanMove(run, ownOutput) {
		t.Error("an unattended run moved a wiki page, or could not move its own output page")
	}
	deleted := ownOutput
	deleted.Deleted = true
	if ExplainRestore(run, deleted).Allowed {
		t.Error("an unattended run restored a page")
	}
	// The same person, attended, keeps every right.
	person := Actor{ID: creatorID, Via: AuthOIDC}
	if got := AccessFor(person, ownWiki); !got.CanWrite || !got.CanShare || !got.CanDelete {
		t.Errorf("the person themselves, on their wiki page = %+v", got)
	}
}
