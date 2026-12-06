// Package breakglass is what management may do about a document without
// reading it (docs/adr/0013).
//
// Someone reports a document that should not be where it is: shared with the
// whole organization, holding a secret, written by someone who has left.
// Management can find it by what it is allowed to know -- the owner, the
// space, the dates, the status, who it is shared with -- and act: take a
// share away, or quarantine it, which moves every share aside and refuses any
// new one until it is released. Its owner still sees it throughout.
//
// What management may never know is what the document says. Nothing here
// returns a title, a path, a slug, tags or content, and an address is derived
// from the title, so it is content too. The document's id is how a person
// reports one; the web UI shows it for that purpose.
package breakglass

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Notification types raised for a document's owner.
const (
	NotifyAccessRevoked = "document.access_revoked"
	NotifyQuarantined   = "document.quarantined"
	NotifyReleased      = "document.released"
)

type Service struct {
	store *store.Store
}

func New(st *store.Store) *Service { return &Service{store: st} }

// Doc is a document as management may see it.
type Doc struct {
	ID            uuid.UUID
	Space         domain.Space
	Status        domain.DocumentStatus
	Owner         Owner
	CreatedAt     time.Time
	UpdatedAt     time.Time
	DeletedAt     *time.Time
	QuarantinedAt *time.Time
	Grants        []Grant
}

// Owner is who a document belongs to.
type Owner struct {
	ID     uuid.UUID
	Email  string
	Name   string
	Active bool
}

// Grant is one share, named: an email for a person, a slug for a group.
type Grant struct {
	ID            uuid.UUID
	PrincipalType domain.PrincipalType
	PrincipalID   uuid.UUID
	Label         string
	Permission    domain.Permission
	Reason        string
	GrantedAt     time.Time
}

// Quarantine is one time a document was taken out of circulation.
type Quarantine struct {
	ID              uuid.UUID
	Reason          string
	At              time.Time
	ReleasedAt      *time.Time
	RestoredSharing *bool
	// Grants is how many shares it moved aside.
	Grants int
}

// OwnerChange is one time a document was handed to someone else.
type OwnerChange struct {
	From       *uuid.UUID
	To         *uuid.UUID
	TransferID uuid.UUID
	At         time.Time
}

// Detail is one document with its history of quarantines and owners.
type Detail struct {
	Doc
	Quarantines  []Quarantine
	OwnerChanges []OwnerChange
}

// Filter narrows a search. Every field is optional.
type Filter struct {
	Owner       string // an email or an id
	Space       domain.Space
	Status      domain.DocumentStatus
	Deleted     *bool
	Quarantined *bool
	// SharedWith is "everyone", "group:<slug>", an email, "any" or "none".
	SharedWith    string
	CreatedAfter  *time.Time
	CreatedBefore *time.Time
	UpdatedAfter  *time.Time
	UpdatedBefore *time.Time
	// After pages: the last id of the previous page.
	After uuid.UUID
	Limit int32
}

func requireManagement(actor domain.Actor, action string) error {
	if !actor.IsManagement() {
		return domain.Denied(action, domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	return nil
}

// Find pages through documents by metadata, oldest id first. The second
// result is the cursor for the next page, or uuid.Nil at the end.
func (s *Service) Find(ctx context.Context, actor domain.Actor, f Filter) ([]Doc, uuid.UUID, error) {
	if err := requireManagement(actor, "look for documents"); err != nil {
		return nil, uuid.Nil, err
	}
	switch {
	case f.Limit <= 0:
		f.Limit = 50
	case f.Limit > 200:
		f.Limit = 200
	}
	params := sqlcgen.FindDocumentsByMetadataParams{
		Deleted: f.Deleted, Quarantined: f.Quarantined,
		CreatedAfter: f.CreatedAfter, CreatedBefore: f.CreatedBefore,
		UpdatedAfter: f.UpdatedAfter, UpdatedBefore: f.UpdatedBefore,
		After: f.After, RowLimit: f.Limit + 1,
	}
	if f.Owner != "" {
		owner, err := s.person(ctx, f.Owner)
		if err != nil {
			return nil, uuid.Nil, err
		}
		params.Owner = &owner
	}
	if f.Space != "" {
		if !f.Space.Valid() {
			return nil, uuid.Nil, domain.Invalid("unknown space %q", f.Space)
		}
		space := sqlcgen.Space(f.Space)
		params.Space = &space
	}
	if f.Status != "" {
		if !f.Status.Valid() {
			return nil, uuid.Nil, domain.Invalid("unknown status %q (draft, active or archived)", f.Status)
		}
		status := sqlcgen.DocumentStatus(f.Status)
		params.Status = &status
	}
	switch f.SharedWith {
	case "":
	case "any":
		params.SharedAny = true
	case "none":
		params.SharedNone = true
	default:
		kind, id, err := s.principal(ctx, f.SharedWith)
		if err != nil {
			return nil, uuid.Nil, err
		}
		params.SharedType, params.SharedID = &kind, &id
	}

	rows, err := s.store.FindDocumentsByMetadata(ctx, params)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("find documents: %w", err)
	}
	next := uuid.Nil
	if len(rows) > int(f.Limit) {
		rows = rows[:f.Limit]
		next = rows[len(rows)-1].ID
	}
	metas := make([]sqlcgen.DocumentMetadataRow, 0, len(rows))
	for _, r := range rows {
		metas = append(metas, sqlcgen.DocumentMetadataRow(r))
	}
	docs, err := s.describe(ctx, metas)
	return docs, next, err
}

// Get is one document, with what has been done to it.
func (s *Service) Get(ctx context.Context, actor domain.Actor, id uuid.UUID) (Detail, error) {
	if err := requireManagement(actor, "look at a document"); err != nil {
		return Detail{}, err
	}
	row, err := s.store.DocumentMetadata(ctx, id)
	if store.IsNotFound(err) {
		return Detail{}, domain.DeniedRead("document")
	}
	if err != nil {
		return Detail{}, fmt.Errorf("load document: %w", err)
	}
	docs, err := s.describe(ctx, []sqlcgen.DocumentMetadataRow{row})
	if err != nil {
		return Detail{}, err
	}
	out := Detail{Doc: docs[0]}

	quarantines, err := s.store.QuarantinesForDocument(ctx, id)
	if err != nil {
		return Detail{}, fmt.Errorf("load quarantines: %w", err)
	}
	for _, q := range quarantines {
		out.Quarantines = append(out.Quarantines, quarantineFrom(q))
	}
	changes, err := s.store.OwnerChangesForDocument(ctx, id)
	if err != nil {
		return Detail{}, fmt.Errorf("load owner changes: %w", err)
	}
	for _, c := range changes {
		out.OwnerChanges = append(out.OwnerChanges, OwnerChange{
			From: c.FromUser, To: c.ToUser, TransferID: c.TransferID, At: c.CreatedAt,
		})
	}
	return out, nil
}

// Unshare takes shares away: the one with principal ("everyone",
// "group:<slug>", an email), or every one when principal is empty. Advisory,
// unlike a quarantine: the owner, or an editor, may share it again.
func (s *Service) Unshare(ctx context.Context, actor domain.Actor, id uuid.UUID, principal string) (int, error) {
	if err := requireManagement(actor, "take a share away"); err != nil {
		return 0, err
	}
	params := sqlcgen.DeleteDocumentAccessParams{DocumentID: id}
	label := "everyone it was shared with"
	if principal != "" {
		kind, pid, err := s.principal(ctx, principal)
		if err != nil {
			return 0, err
		}
		params.PrincipalType, params.PrincipalID = &kind, &pid
		label = principal
	}
	doc, err := s.store.DocumentMetadata(ctx, id)
	if store.IsNotFound(err) {
		return 0, domain.DeniedRead("document")
	}
	if err != nil {
		return 0, fmt.Errorf("load document: %w", err)
	}

	var removed []sqlcgen.DocumentAccess
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		if removed, err = q.DeleteDocumentAccess(ctx, params); err != nil || len(removed) == 0 {
			return err
		}
		if err := revoked(ctx, q, actor, id, removed, "management"); err != nil {
			return err
		}
		if err := tell(ctx, q, doc.CreatedBy, NotifyAccessRevoked, id, map[string]any{
			"removed": len(removed), "from": label,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "document.unshare", Document: &id,
			Details: map[string]any{"removed": len(removed), "principal": principal},
		})
	})
	if err != nil {
		return 0, fmt.Errorf("unshare: %w", err)
	}
	return len(removed), nil
}

// savedGrant is a grant as a quarantine keeps it, to give back on release.
type savedGrant struct {
	PrincipalType string     `json:"principal_type"`
	PrincipalID   uuid.UUID  `json:"principal_id"`
	Permission    string     `json:"permission"`
	GrantedBy     *uuid.UUID `json:"granted_by,omitempty"`
	Reason        string     `json:"reason"`
	BatchID       *uuid.UUID `json:"batch_id,omitempty"`
	GrantedAt     time.Time  `json:"granted_at"`
}

// Quarantine takes a document out of circulation: every share is moved aside,
// kept to be given back, and none can be made until it is released. Its owner
// is told why, and still reads and edits it.
func (s *Service) Quarantine(ctx context.Context, actor domain.Actor, id uuid.UUID, reason string) (Detail, error) {
	if err := requireManagement(actor, "quarantine a document"); err != nil {
		return Detail{}, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Detail{}, domain.Invalid("say why: the owner is told, and it is kept")
	}
	if len(reason) > 2000 {
		return Detail{}, domain.Invalid("that reason is too long")
	}

	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		// First, so this holds the row's lock: a share that commits first
		// has its grant moved aside below; one that comes after waits for
		// this to commit, then sees the quarantine and grants nothing.
		if _, err := q.QuarantineDocument(ctx, id); err != nil {
			if store.IsNotFound(err) {
				if _, err := q.DocumentMetadata(ctx, id); store.IsNotFound(err) {
					return domain.DeniedRead("document")
				}
				return domain.Conflict("that document is already quarantined")
			}
			return err
		}
		removed, err := q.DeleteDocumentAccess(ctx, sqlcgen.DeleteDocumentAccessParams{DocumentID: id})
		if err != nil {
			return err
		}
		saved := make([]savedGrant, 0, len(removed))
		for _, g := range removed {
			saved = append(saved, savedGrant{
				PrincipalType: string(g.PrincipalType), PrincipalID: g.PrincipalID,
				Permission: string(g.Permission), GrantedBy: g.GrantedBy, Reason: g.GrantReason,
				BatchID: g.BatchID, GrantedAt: g.CreatedAt,
			})
		}
		raw, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		if _, err := q.CreateQuarantine(ctx, sqlcgen.CreateQuarantineParams{
			ID: domain.NewID(), DocumentID: id, Reason: reason, SavedGrants: raw,
		}); err != nil {
			return err
		}
		if len(removed) > 0 {
			if err := revoked(ctx, q, actor, id, removed, "quarantine"); err != nil {
				return err
			}
		}
		doc, err := q.DocumentMetadata(ctx, id)
		if err != nil {
			return err
		}
		if err := tell(ctx, q, doc.CreatedBy, NotifyQuarantined, id, map[string]any{
			"reason": reason, "removed": len(removed),
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "document.quarantine", Document: &id,
			Details: map[string]any{"reason": reason, "removed": len(removed)},
		})
	})
	if err != nil {
		return Detail{}, err
	}
	return s.Get(ctx, actor, id)
}

// Skipped is a share a release could not give back.
type Skipped struct {
	Label  string
	Reason string
}

// Release ends a quarantine. With restoreSharing, the shares it moved aside
// come back as they were -- except to someone deactivated or a group since
// deleted, which are reported instead.
func (s *Service) Release(ctx context.Context, actor domain.Actor, id uuid.UUID, restoreSharing bool) (Detail, int, []Skipped, error) {
	if err := requireManagement(actor, "release a document"); err != nil {
		return Detail{}, 0, nil, err
	}
	var (
		restored int
		skipped  []Skipped
	)
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.ReleaseDocument(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := q.DocumentMetadata(ctx, id); store.IsNotFound(err) {
				return domain.DeniedRead("document")
			}
			return domain.Conflict("that document is not quarantined")
		}
		quarantine, err := q.ActiveQuarantine(ctx, id)
		if err != nil {
			return err
		}
		if restoreSharing {
			var saved []savedGrant
			if err := json.Unmarshal(quarantine.SavedGrants, &saved); err != nil {
				return fmt.Errorf("read the saved shares: %w", err)
			}
			for _, g := range saved {
				label, ok, err := s.stillThere(ctx, q, g)
				if err != nil {
					return err
				}
				if !ok {
					skipped = append(skipped, Skipped{Label: label, Reason: "no longer exists or is deactivated"})
					continue
				}
				n, err := q.RestoreGrant(ctx, sqlcgen.RestoreGrantParams{
					ID: domain.NewID(), DocumentID: id,
					PrincipalType: sqlcgen.PrincipalType(g.PrincipalType), PrincipalID: g.PrincipalID,
					Permission: sqlcgen.Permission(g.Permission), GrantedBy: g.GrantedBy,
					GrantReason: g.Reason, BatchID: g.BatchID, CreatedAt: g.GrantedAt,
				})
				if err != nil {
					return err
				}
				if n == 0 {
					continue
				}
				restored++
				perm := sqlcgen.Permission(g.Permission)
				releaseReason := "release"
				if err := q.RecordAccessEvent(ctx, sqlcgen.RecordAccessEventParams{
					ID: domain.NewID(), DocumentID: id,
					PrincipalType: sqlcgen.PrincipalType(g.PrincipalType), PrincipalID: g.PrincipalID,
					Permission: &perm, Action: "granted", ActorID: &actor.ID, GrantReason: &releaseReason,
				}); err != nil {
					return err
				}
			}
			if restored > 0 {
				var who *savedGrant
				if restored == 1 && len(saved) == 1 {
					who = &saved[0]
				}
				if err := appendEvent(ctx, q, "access.granted", id, actor.ID, who); err != nil {
					return err
				}
			}
		}
		if err := q.CloseQuarantine(ctx, sqlcgen.CloseQuarantineParams{
			ID: quarantine.ID, RestoredSharing: &restoreSharing,
		}); err != nil {
			return err
		}
		doc, err := q.DocumentMetadata(ctx, id)
		if err != nil {
			return err
		}
		if err := tell(ctx, q, doc.CreatedBy, NotifyReleased, id, map[string]any{
			"restored": restored, "restore_sharing": restoreSharing,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "document.release", Document: &id,
			Details: map[string]any{"restore_sharing": restoreSharing, "restored": restored, "skipped": len(skipped)},
		})
	})
	if err != nil {
		return Detail{}, 0, nil, err
	}
	d, err := s.Get(ctx, actor, id)
	return d, restored, skipped, err
}

// ActiveReason is why a document is quarantined, for its owner's banner. Not
// management's: the caller has already shown the actor can read it.
func (s *Service) ActiveReason(ctx context.Context, id uuid.UUID) (string, error) {
	q, err := s.store.ActiveQuarantine(ctx, id)
	if store.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return q.Reason, nil
}

/* ---------------------------------------------------------------- helpers -- */

// describe puts owners and shares to document rows.
func (s *Service) describe(ctx context.Context, rows []sqlcgen.DocumentMetadataRow) ([]Doc, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	owners := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
		owners = append(owners, r.CreatedBy)
	}
	people, err := s.store.PeopleByIDs(ctx, owners)
	if err != nil {
		return nil, fmt.Errorf("load owners: %w", err)
	}
	byID := map[uuid.UUID]Owner{}
	for _, p := range people {
		byID[p.ID] = Owner{ID: p.ID, Email: p.Email, Name: p.Name, Active: p.IsActive}
	}
	grants, err := s.store.GrantsWithLabels(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load shares: %w", err)
	}
	byDoc := map[uuid.UUID][]Grant{}
	for _, g := range grants {
		label := ""
		switch {
		case g.PrincipalEmail != nil:
			label = *g.PrincipalEmail
		case g.PrincipalSlug != nil:
			label = "group:" + *g.PrincipalSlug
		}
		byDoc[g.DocumentID] = append(byDoc[g.DocumentID], Grant{
			ID: g.ID, PrincipalType: domain.PrincipalType(g.PrincipalType), PrincipalID: g.PrincipalID,
			Label: label, Permission: domain.Permission(g.Permission), Reason: g.GrantReason,
			GrantedAt: g.CreatedAt,
		})
	}
	out := make([]Doc, 0, len(rows))
	for _, r := range rows {
		owner, ok := byID[r.CreatedBy]
		if !ok {
			owner = Owner{ID: r.CreatedBy}
		}
		out = append(out, Doc{
			ID: r.ID, Space: domain.Space(r.Space), Status: domain.DocumentStatus(r.Status),
			Owner: owner, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			DeletedAt: r.DeletedAt, QuarantinedAt: r.QuarantinedAt, Grants: byDoc[r.ID],
		})
	}
	return out, nil
}

// person resolves an email or an id to a person's id.
func (s *Service) person(ctx context.Context, ref string) (uuid.UUID, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}
	u, err := s.store.GetUserByEmail(ctx, ref)
	if store.IsNotFound(err) {
		return uuid.Nil, domain.Invalid("no person has the email %s", ref)
	}
	if err != nil {
		return uuid.Nil, err
	}
	return u.ID, nil
}

// principal resolves "everyone", "group:<slug>" or an email.
func (s *Service) principal(ctx context.Context, ref string) (sqlcgen.PrincipalType, uuid.UUID, error) {
	ref = strings.TrimSpace(ref)
	if strings.EqualFold(ref, "everyone") {
		return sqlcgen.PrincipalTypeGroup, domain.EveryoneGroupID, nil
	}
	if slug, ok := strings.CutPrefix(ref, "group:"); ok {
		g, err := s.store.GetGroupBySlug(ctx, slug)
		if store.IsNotFound(err) {
			return "", uuid.Nil, domain.Invalid("no group %q", slug)
		}
		if err != nil {
			return "", uuid.Nil, err
		}
		return sqlcgen.PrincipalTypeGroup, g.ID, nil
	}
	id, err := s.person(ctx, ref)
	return sqlcgen.PrincipalTypeUser, id, err
}

// stillThere reports whether a saved share's principal can still be given
// it: a person who can sign in, or a group that exists.
func (s *Service) stillThere(ctx context.Context, q *sqlcgen.Queries, g savedGrant) (string, bool, error) {
	if g.PrincipalType == string(domain.PrincipalGroup) {
		group, err := q.GetGroup(ctx, g.PrincipalID)
		if store.IsNotFound(err) {
			return "a deleted group", false, nil
		}
		if err != nil {
			return "", false, err
		}
		return "group:" + group.Slug, true, nil
	}
	u, err := q.GetUser(ctx, g.PrincipalID)
	if store.IsNotFound(err) {
		return "a deleted person", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return u.Email, u.IsActive && u.Kind == string(domain.KindPerson), nil
}

// revoked records shares taken away, and sends the document back through the
// index once.
func revoked(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, id uuid.UUID, grants []sqlcgen.DocumentAccess, why string) error {
	for _, g := range grants {
		if err := q.RecordAccessEvent(ctx, sqlcgen.RecordAccessEventParams{
			ID: domain.NewID(), DocumentID: id,
			PrincipalType: g.PrincipalType, PrincipalID: g.PrincipalID,
			Permission: &g.Permission, Action: "revoked", ActorID: &actor.ID, GrantReason: &why,
		}); err != nil {
			return err
		}
	}
	var who *savedGrant
	if len(grants) == 1 {
		who = &savedGrant{PrincipalType: string(grants[0].PrincipalType), PrincipalID: grants[0].PrincipalID}
	}
	return appendEvent(ctx, q, "access.revoked", id, actor.ID, who)
}

// appendEvent writes an access event. When it is about one principal, the
// payload names them, and an automation it triggers is told them as its
// recipient; several at once have no single recipient.
func appendEvent(ctx context.Context, q *sqlcgen.Queries, kind string, id, actorID uuid.UUID, who *savedGrant) error {
	payload := json.RawMessage(`{}`)
	if who != nil {
		raw, err := json.Marshal(map[string]any{
			"principal_type": who.PrincipalType, "principal_id": who.PrincipalID,
		})
		if err != nil {
			return err
		}
		payload = raw
	}
	_, err := q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: kind, SubjectType: "access",
		DocumentID: &id, ActorID: &actorID, Payload: payload,
	})
	return err
}

// tell notifies a document's owner of what management did to it. The owner
// can read the document, so the notification may name it; the address is
// filled in by the inbox from the document id.
func tell(ctx context.Context, q *sqlcgen.Queries, owner uuid.UUID, kind string, id uuid.UUID, fields map[string]any) error {
	doc, err := q.GetDocument(ctx, id)
	if err != nil {
		return err
	}
	address := domain.Address{Space: domain.Space(doc.Space), Path: doc.Path, Slug: doc.Slug}
	fields["document"] = map[string]any{"id": id, "title": doc.Title, "address": address.String()}
	fields["by"] = "management"
	payload, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: owner, Type: kind,
		SubjectType: "document", SubjectID: &id, Payload: payload,
	})
	return err
}

func quarantineFrom(q sqlcgen.DocumentQuarantine) Quarantine {
	var saved []json.RawMessage
	_ = json.Unmarshal(q.SavedGrants, &saved)
	return Quarantine{
		ID: q.ID, Reason: q.Reason, At: q.QuarantinedAt, ReleasedAt: q.ReleasedAt,
		RestoredSharing: q.RestoredSharing, Grants: len(saved),
	}
}
