package sharing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Event types written to the outbox. The indexer listens for these because a
// grant changes what a document matches; a revoke that does not reindex leaves
// it searchable, which is a disclosure rather than staleness.
const (
	EventGranted = "access.granted"
	EventRevoked = "access.revoked"
)

// Notification types raised for recipients and creators.
const (
	NotifyAccessGranted = "access.granted"
	NotifyAccessRevoked = "access.revoked"
	// NotifyAccessReshared tells a creator that somebody else shared their
	// page: an editor can, since adr/0020, and the creator keeps sight of
	// who can see what they wrote.
	NotifyAccessReshared = "access.reshared"
)

type Service struct {
	store *store.Store
	// suggestionDepth bounds the link-graph walk.
	//
	// One, meaning direct links only, after measuring it on a real corpus.
	// Three hops sounded reasonable in the abstract and degenerated completely
	// in practice: a densely linked wiki has a hub page, a hub makes every
	// document reachable within two hops, and every document then suggested
	// every other one. A list that is always "everything" carries no
	// information, and gets approved wholesale -- which is the over-sharing
	// this feature exists to prevent.
	//
	// Depth 1 is also the only setting whose suggestions can be justified in a
	// sentence: this document links to that one. A hub page still suggests
	// everything, and that is correct rather than broken.
	suggestionDepth int32
	suggestionLimit int32
}

type Option func(*Service)

func WithSuggestionDepth(d int32) Option { return func(s *Service) { s.suggestionDepth = d } }
func WithSuggestionLimit(n int32) Option { return func(s *Service) { s.suggestionLimit = n } }

func New(st *store.Store, opts ...Option) *Service {
	s := &Service{store: st, suggestionDepth: 1, suggestionLimit: 50}
	for _, o := range opts {
		o(s)
	}
	return s
}

/* ------------------------------------------------------------ suggestions -- */

// Suggestion is a document the recipient is likely to need alongside the one
// being shared.
type Suggestion struct {
	DocumentID uuid.UUID
	Address    domain.Address
	Title      string
	// Depth is how many links away from the root this document is.
	Depth int32
	// Via is the chain of documents that reached it, root first. Returned so
	// the agent can explain the suggestion rather than present a bare list.
	Via []uuid.UUID
}

// Preview is what to show before anything is granted.
type Preview struct {
	Document    Target
	Recipient   Principal
	Permission  domain.Permission
	Suggestions []Suggestion
	// AlreadyHasAccess reports that the root is already visible to the
	// recipient, by any grant that reaches them.
	AlreadyHasAccess bool
	// CurrentPermission is what the recipient may already do with the root:
	// "write" for its creator or an editor, "read" for a reader, empty for
	// someone who cannot see it. Counted the way they would open it: their
	// own grant, a group they are in, Everyone.
	//
	// A share still gives them a grant of their own unless their own already
	// covers what is asked (see Share), so their access does not hang on a
	// group they may leave or a grant to Everyone that may be taken back.
	CurrentPermission domain.Permission
	// Through is the group whose grant gives CurrentPermission, when it is
	// not their own: the answer to "they can already read it? how?".
	Through *Principal
	// Unseen are the connections whose data the page holds that the
	// recipient may not see (docs/adr/0038): shared or not, the page is
	// hidden from them until each one's owner shares it with them too. For a
	// group, those not shared with the group or Everyone: a member it was
	// shared with one by one still sees it.
	Unseen []DataSource
}

// DataSource is a connection whose data a page holds, as a person is told
// of it (docs/adr/0038).
type DataSource struct {
	// Ref names it as its owner's scripts would: owner/name, or
	// instance/name for the instance's.
	Ref string
	// Owner is whose it is, who alone shares it; empty for the instance's.
	Owner string
	// Removed says the connection is gone: its owner alone still sees its
	// data.
	Removed bool
}

func dataSourceOf(src domain.Source) DataSource {
	d := DataSource{Owner: src.OwnerEmail, Removed: src.Connection == uuid.Nil}
	switch {
	case d.Removed:
		d.Ref = "a removed connection"
	case src.Owner == nil:
		d.Ref = "instance/" + src.Name
	default:
		d.Ref = src.OwnerEmail + "/" + src.Name
	}
	return d
}

// DataSources are the connections whose data a page holds, for whoever may
// share it: why someone it is shared with may still not see it.
func (s *Service) DataSources(ctx context.Context, actor domain.Actor, docRef string) ([]DataSource, error) {
	_, facts, err := s.loadForShare(ctx, actor, docRef)
	if err != nil {
		return nil, err
	}
	out := make([]DataSource, 0, len(facts.Sources))
	for _, src := range facts.Sources {
		out = append(out, dataSourceOf(src))
	}
	return out, nil
}

// Target identifies a document in sharing responses.
type Target struct {
	ID      uuid.UUID
	Address domain.Address
	Title   string
}

// Preview resolves the recipient and walks the link graph, without granting
// anything. Sharing is always a two-step operation: propose, then confirm.
func (s *Service) Preview(ctx context.Context, actor domain.Actor, docRef, recipientRef string, permission domain.Permission) (Preview, error) {
	row, facts, err := s.loadForShare(ctx, actor, docRef)
	if err != nil {
		return Preview{}, err
	}
	recipient, err := s.ResolvePrincipal(ctx, recipientRef)
	if err != nil {
		return Preview{}, err
	}
	if permission == "" {
		permission = domain.PermissionRead
	}
	if !permission.Valid() {
		return Preview{}, domain.Invalid("unknown permission %q", permission)
	}
	if err := s.checkAgentRecipient(ctx, actor, recipient, permission); err != nil {
		return Preview{}, err
	}

	groups, err := s.reach(ctx, recipient)
	if err != nil {
		return Preview{}, err
	}
	suggestions, err := s.suggest(ctx, actor, row.ID, recipient, groups)
	if err != nil {
		return Preview{}, err
	}

	can := canAlready(facts, recipient, groups)
	out := Preview{
		Document:          targetOf(row),
		Recipient:         recipient,
		Permission:        permission,
		Suggestions:       suggestions,
		AlreadyHasAccess:  can.permission != "",
		CurrentPermission: can.permission,
	}
	// Whether they would see it at all, given whose data it holds.
	them := domain.Actor{ID: recipient.ID, GroupIDs: groups}
	switch {
	case recipient.Type != domain.PrincipalUser:
		them = domain.Actor{GroupIDs: append(slices.Clone(groups), recipient.ID)}
	case recipient.Agent:
		them.Kind = domain.KindAgent
	}
	for _, src := range facts.Sources {
		if !src.Sees(them) {
			out.Unseen = append(out.Unseen, dataSourceOf(src))
		}
	}
	if len(out.Unseen) > 0 {
		out.AlreadyHasAccess, out.CurrentPermission, can.through = false, "", uuid.Nil
	}
	if can.through != uuid.Nil {
		through, err := s.resolveGroup(ctx, can.through.String())
		if err != nil {
			return Preview{}, err
		}
		out.Through = &through
	}
	return out, nil
}

// reach is the groups whose grants a recipient already sees through: for a
// person, every group they are in, Everyone included; for a group, Everyone,
// since every member of any group is a person and so in it.
func (s *Service) reach(ctx context.Context, p Principal) ([]uuid.UUID, error) {
	if p.Type != domain.PrincipalUser {
		return []uuid.UUID{domain.EveryoneGroupID}, nil
	}
	groups, err := s.store.GroupIDsForUser(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("load memberships: %w", err)
	}
	return groups, nil
}

func (s *Service) suggest(ctx context.Context, actor domain.Actor, root uuid.UUID, recipient Principal, groups []uuid.UUID) ([]Suggestion, error) {
	// Group recipients are not expanded into their members: "what this group
	// can already see" is answered against the group's own grants and
	// declines, not per member, which is the visibility a group grant adds.
	// Everyone's grants count for every recipient, a group included: what
	// Everyone can open, every member already can.
	rows, err := s.store.SuggestShareTargets(ctx, sqlcgen.SuggestShareTargetsParams{
		RootID:            root,
		MaxDepth:          s.suggestionDepth,
		SharerID:          actor.ID,
		SharerGroupIds:    actor.GroupIDs,
		RecipientID:       recipient.ID,
		RecipientType:     toSqlcPrincipal(recipient.Type),
		RecipientGroupIds: groups,
		RowLimit:          s.suggestionLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("suggest share targets: %w", err)
	}

	out := make([]Suggestion, 0, len(rows))
	for _, r := range rows {
		out = append(out, Suggestion{
			DocumentID: r.ID,
			Address:    domain.Address{Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug},
			Title:      r.Title,
			Depth:      r.Depth,
			Via:        r.Via,
		})
	}
	return out, nil
}

/* ----------------------------------------------------------------- grants -- */

// ShareRequest grants access to one or more documents as a single action.
type ShareRequest struct {
	// DocumentRefs are the documents to share: the root plus any accepted
	// suggestions.
	DocumentRefs []string
	Recipient    string
	Permission   domain.Permission
	// DeclinedRefs are suggestions the user rejected. Recorded so they are not
	// proposed again -- a suggestion that keeps coming back trains people to
	// dismiss suggestions unread.
	DeclinedRefs []string
	Reason       string
	// Quiet raises no "shared with you" notification: the caller tells the
	// recipients itself, as a meeting's invitation does (docs/meetings.md).
	Quiet bool
}

// ShareResult reports what one share action did.
type ShareResult struct {
	BatchID   uuid.UUID
	Recipient Principal
	Granted   []Target
	Skipped   []SkippedShare
	Declined  int
}

// SkippedShare records a document that was requested but not granted, with the
// reason. Failures are reported rather than silently dropped: a share that
// half-succeeded without saying so is worse than one that failed.
type SkippedShare struct {
	Ref    string
	Reason string
}

// Share grants access to every requested document under one batch id, records
// the access events, raises one notification per recipient, and emits an
// outbox event per document so the index picks up the new visibility.
func (s *Service) Share(ctx context.Context, actor domain.Actor, req ShareRequest) (ShareResult, error) {
	recipient, err := s.ResolvePrincipal(ctx, req.Recipient)
	if err != nil {
		return ShareResult{}, err
	}
	permission := req.Permission
	if permission == "" {
		permission = domain.PermissionRead
	}
	if !permission.Valid() {
		return ShareResult{}, domain.Invalid("unknown permission %q", permission)
	}
	if err := s.checkAgentRecipient(ctx, actor, recipient, permission); err != nil {
		return ShareResult{}, err
	}
	reason := req.Reason
	if reason == "" {
		reason = "direct"
	}

	// Everything is resolved and permission-checked before anything is
	// written, so a request naming one document the sharer cannot share does
	// not leave the rest half-applied.
	var (
		targets []sqlcgen.Document
		skipped []SkippedShare
	)
	for _, ref := range req.DocumentRefs {
		row, facts, err := s.loadForShare(ctx, actor, ref)
		if err != nil {
			skipped = append(skipped, SkippedShare{Ref: ref, Reason: shortReason(err)})
			continue
		}
		// Skipped only when the recipient already holds at least what is
		// asked for. A reader shared with as an editor is upgraded (the grant
		// is an upsert); nobody is ever downgraded by a share -- that is what
		// taking access away is for.
		//
		// Held by their own grant, not through a group: someone who can
		// read a page because Everyone can, and is shared it, keeps it when
		// Everyone's grant is taken away. That is what was asked for.
		if covers(ownPermission(facts, recipient), permission) {
			skipped = append(skipped, SkippedShare{Ref: ref, Reason: ReasonAlreadyHasAccess})
			continue
		}
		targets = append(targets, row)
	}

	declined, err := s.resolveDeclined(ctx, actor, req.DeclinedRefs)
	if err != nil {
		return ShareResult{}, err
	}

	if len(targets) == 0 && len(declined) == 0 {
		return ShareResult{Recipient: recipient, Skipped: skipped}, nil
	}

	batchID := domain.NewID()
	recipients, err := s.recipientUsers(ctx, recipient)
	if err != nil {
		return ShareResult{}, err
	}

	var granted []sqlcgen.Document
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		granted = granted[:0]
		for _, row := range targets {
			// Checked again under the row's lock: a quarantine that began
			// after the check above has the lock until it commits, and a
			// share must not slip a grant in behind it.
			quarantined, err := q.LockDocumentForShare(ctx, row.ID)
			if err != nil {
				return err
			}
			if quarantined != nil {
				skipped = append(skipped, SkippedShare{Ref: row.ID.String(), Reason: "quarantined"})
				continue
			}
			granted = append(granted, row)
			if _, err := q.GrantAccess(ctx, sqlcgen.GrantAccessParams{
				ID: domain.NewID(), DocumentID: row.ID,
				PrincipalType: toSqlcPrincipal(recipient.Type), PrincipalID: recipient.ID,
				Permission: sqlcgen.Permission(permission),
				GrantedBy:  &actor.ID, GrantReason: reason, BatchID: &batchID,
			}); err != nil {
				return err
			}
			perm := sqlcgen.Permission(permission)
			if err := q.RecordAccessEvent(ctx, sqlcgen.RecordAccessEventParams{
				ID: domain.NewID(), DocumentID: row.ID,
				PrincipalType: toSqlcPrincipal(recipient.Type), PrincipalID: recipient.ID,
				Permission: &perm, Action: "granted", ActorID: &actor.ID,
				GrantReason: &reason, BatchID: &batchID,
			}); err != nil {
				return err
			}
			if err := appendAccessEvent(ctx, q, EventGranted, row.ID, actor.ID, recipient, batchID); err != nil {
				return err
			}
		}

		for _, d := range declined {
			if err := q.RecordShareDecision(ctx, sqlcgen.RecordShareDecisionParams{
				ID: domain.NewID(), DocumentID: d,
				PrincipalType: toSqlcPrincipal(recipient.Type), PrincipalID: recipient.ID,
				DecidedBy: &actor.ID, Status: sqlcgen.DecisionStatusRejected,
			}); err != nil {
				return err
			}
		}

		// One notification per recipient for the whole batch, not one per
		// document. Three notifications for one share is how an inbox becomes
		// something people stop reading.
		if len(granted) > 0 && !req.Quiet {
			payload, err := notificationPayload(actor, granted)
			if err != nil {
				return err
			}
			for _, userID := range recipients {
				if userID == actor.ID {
					continue // no need to tell somebody what they just did
				}
				if _, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
					ID: domain.NewID(), RecipientID: userID,
					Type: NotifyAccessGranted, SubjectType: "share",
					SubjectID: &batchID, Payload: payload,
					RequiresDecision: false, BatchID: &batchID,
				}); err != nil {
					return err
				}
			}
		}
		return notifyCreators(ctx, q, actor, recipient, permission, granted, batchID)
	})
	if err != nil {
		return ShareResult{}, fmt.Errorf("share: %w", err)
	}

	out := make([]Target, 0, len(granted))
	for _, row := range granted {
		out = append(out, targetOf(row))
	}
	return ShareResult{
		BatchID: batchID, Recipient: recipient,
		Granted: out, Skipped: skipped, Declined: len(declined),
	}, nil
}

// ShareByTag grants access to every document currently carrying all the given
// tags that the actor may share.
//
// A one-time expansion, deliberately: the set is resolved now and frozen.
// Documents tagged later are not included. Continuous behaviour by tag belongs
// in an automation, where the grant is attributable to a named script: a tag is
// applied by anyone who can edit, so a standing tag rule would widen a page's
// audience whenever the tag landed on it, with nobody choosing that page. A
// folder can stand (ShareFolder, adr/0014).
func (s *Service) ShareByTag(ctx context.Context, actor domain.Actor, tags []string, recipientRef string, permission domain.Permission) (ShareResult, error) {
	if len(tags) == 0 {
		return ShareResult{}, domain.Invalid("no tags given")
	}
	normalized := make([]string, 0, len(tags))
	for _, t := range tags {
		if slug := domain.Slugify(t); slug != "" {
			normalized = append(normalized, slug)
		}
	}
	if len(normalized) == 0 {
		return ShareResult{}, domain.Invalid("tags %v are all empty after normalisation", tags)
	}

	// Only documents the actor could share: their own, and the ones they can
	// edit. Expanding to every tagged document and letting Share skip the
	// rest reported other people's documents back as "skipped", ids and all:
	// a way to enumerate what carries a tag without being able to see any
	// of it.
	rows, err := s.store.ShareableDocumentsByTag(ctx, sqlcgen.ShareableDocumentsByTagParams{
		Tags: normalized, ActorID: actor.ID, GroupIds: actor.GroupIDs,
	})
	if err != nil {
		return ShareResult{}, fmt.Errorf("find documents by tag: %w", err)
	}

	refs := make([]string, 0, len(rows))
	for _, row := range rows {
		refs = append(refs, row.ID.String())
	}
	return s.Share(ctx, actor, ShareRequest{
		DocumentRefs: refs, Recipient: recipientRef,
		Permission: permission, Reason: "bulk_tag",
	})
}

// Revoke removes a grant and reindexes, so the document stops being searchable
// for that principal. The creator may take back any grant, an editor only the
// ones they made (domain.ExplainRevoke).
func (s *Service) Revoke(ctx context.Context, actor domain.Actor, docRef, principalRef string) error {
	row, facts, err := s.loadForShare(ctx, actor, docRef)
	if err != nil {
		return err
	}
	principal, err := s.ResolvePrincipal(ctx, principalRef)
	if err != nil {
		return err
	}

	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		key := sqlcgen.GrantMadeByParams{
			DocumentID: row.ID, PrincipalType: toSqlcPrincipal(principal.Type),
			PrincipalID: principal.ID,
		}
		grantedBy, err := q.GrantMadeBy(ctx, key)
		if store.IsNotFound(err) {
			return nil // nothing to revoke; not an error
		}
		if err != nil {
			return err
		}
		if d := domain.ExplainRevoke(actor, facts, grantedBy); !d.Allowed {
			return domain.Denied("take back a share somebody else made", d)
		}
		n, err := q.RevokeAccess(ctx, sqlcgen.RevokeAccessParams(key))
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if err := q.RecordAccessEvent(ctx, sqlcgen.RecordAccessEventParams{
			ID: domain.NewID(), DocumentID: row.ID,
			PrincipalType: toSqlcPrincipal(principal.Type), PrincipalID: principal.ID,
			Action: "revoked", ActorID: &actor.ID,
		}); err != nil {
			return err
		}
		return appendAccessEvent(ctx, q, EventRevoked, row.ID, actor.ID, principal, uuid.Nil)
	})
}

// RevokeFromAgent takes a page out of an agent's knowledge. Any of the
// agent's responsible people may, whoever shared it (adr/0021): they answer
// for what it can say, so each can take back what it should not. Taking away
// only narrows, and needs no other right to the page.
func (s *Service) RevokeFromAgent(ctx context.Context, actor domain.Actor, agentRef, docRef string) error {
	agent, err := s.ResolvePrincipal(ctx, "agent:"+strings.TrimPrefix(agentRef, "agent:"))
	if err != nil {
		return domain.DeniedRead("agent")
	}
	ok, err := s.store.IsAgentResponsible(ctx, sqlcgen.IsAgentResponsibleParams{AgentID: agent.ID, UserID: actor.ID})
	if err != nil {
		return fmt.Errorf("check who answers for %s: %w", agent.Name, err)
	}
	if !ok || actor.Kind != domain.KindPerson {
		return domain.DeniedRead("agent")
	}
	row, _, err := s.load(ctx, docRef)
	if errors.Is(err, domain.ErrNotFound) {
		// Nothing there is nothing the agent knows: answered as a page it was
		// not given, so taking a page away is not a way to ask whether an
		// address exists.
		return nil
	}
	if err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.RevokeAccess(ctx, sqlcgen.RevokeAccessParams{
			DocumentID: row.ID, PrincipalType: sqlcgen.PrincipalTypeUser, PrincipalID: agent.ID,
		})
		if err != nil || n == 0 {
			return err
		}
		if err := q.RecordAccessEvent(ctx, sqlcgen.RecordAccessEventParams{
			ID: domain.NewID(), DocumentID: row.ID,
			PrincipalType: sqlcgen.PrincipalTypeUser, PrincipalID: agent.ID,
			Action: "revoked", ActorID: &actor.ID,
		}); err != nil {
			return err
		}
		return appendAccessEvent(ctx, q, EventRevoked, row.ID, actor.ID, agent, uuid.Nil)
	})
}

// MayRevoke is what Revoke would decide about taking a principal's grant
// back, without taking it: the creator may take back any, an editor only
// their own. No grant at all is no refusal; there is simply nothing to do.
func (s *Service) MayRevoke(ctx context.Context, actor domain.Actor, docRef, principalRef string) (domain.Decision, error) {
	row, facts, err := s.loadForShare(ctx, actor, docRef)
	if err != nil {
		return domain.Decision{}, err
	}
	principal, err := s.ResolvePrincipal(ctx, principalRef)
	if err != nil {
		return domain.Decision{}, err
	}
	grantedBy, err := s.store.GrantMadeBy(ctx, sqlcgen.GrantMadeByParams{
		DocumentID: row.ID, PrincipalType: toSqlcPrincipal(principal.Type), PrincipalID: principal.ID,
	})
	if store.IsNotFound(err) {
		return domain.ExplainShare(actor, facts), nil
	}
	if err != nil {
		return domain.Decision{}, fmt.Errorf("find who made the grant: %w", err)
	}
	return domain.ExplainRevoke(actor, facts, grantedBy), nil
}

// Holds says what a principal may already do with a document by its own
// grant (or as its creator): "write", "read", or "" for no grant of its own.
// It is what Share decides a share would change by, so a dry run can say
// "already so" for exactly the shares Share would skip.
func (s *Service) Holds(ctx context.Context, actor domain.Actor, docRef, principalRef string) (domain.Permission, error) {
	_, facts, err := s.loadForShare(ctx, actor, docRef)
	if err != nil {
		return "", err
	}
	principal, err := s.ResolvePrincipal(ctx, principalRef)
	if err != nil {
		return "", err
	}
	return ownPermission(facts, principal), nil
}

// Covers reports whether holding have already gives want.
func Covers(have, want domain.Permission) bool { return covers(have, want) }

// ReasonAlreadyHasAccess is why a share is skipped when the recipient already
// holds at least what was asked for. Not a failure: what was wanted is so.
const ReasonAlreadyHasAccess = "recipient already has access"

/* ------------------------------------------------------------------ reads -- */

// Grant describes who can see a document and why.
type Grant struct {
	Principal  Principal
	Permission domain.Permission
	GrantedBy  *uuid.UUID
	Reason     string
	BatchID    *uuid.UUID
	CreatedAt  time.Time
	// CanRevoke says whether the caller may take this grant back: always for
	// the creator, and for an editor only when they made it.
	CanRevoke bool
}

// ListAccess answers "who can see this, and why". It is for whoever may
// share the document, which includes its editors.
func (s *Service) ListAccess(ctx context.Context, actor domain.Actor, docRef string) ([]Grant, error) {
	row, facts, err := s.loadForShare(ctx, actor, docRef)
	if err != nil {
		return nil, err
	}

	rows, err := s.store.ListDocumentAccess(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("list access: %w", err)
	}

	out := make([]Grant, 0, len(rows))
	for _, r := range rows {
		label, name, agent := "", "", false
		switch {
		case r.AgentSlug != nil:
			label, agent = "agent:"+*r.AgentSlug, true
			if r.PrincipalName != nil {
				name = *r.PrincipalName
			}
		case r.PrincipalEmail != nil:
			label = *r.PrincipalEmail
			if r.PrincipalName != nil {
				name = *r.PrincipalName
			}
		case r.GroupSlug != nil:
			label = "group:" + *r.GroupSlug
			if r.GroupName != nil {
				name = *r.GroupName
			}
		}
		out = append(out, Grant{
			Principal: Principal{
				Type: domain.PrincipalType(r.PrincipalType), ID: r.PrincipalID, Label: label, Name: name, Agent: agent,
			},
			Permission: domain.Permission(r.Permission),
			GrantedBy:  r.GrantedBy,
			Reason:     r.GrantReason,
			BatchID:    r.BatchID,
			CreatedAt:  r.CreatedAt,
			CanRevoke:  domain.ExplainRevoke(actor, facts, r.GrantedBy).Allowed,
		})
	}
	if err := s.nameResponsible(ctx, actor, out); err != nil {
		return nil, err
	}
	return out, nil
}

// knownLimit bounds the people a responsible person is looked for among, as
// people.Known bounds the share field's.
const knownLimit = 500

// nameResponsible says, of each agent in grants, who answers for it, so a
// share list reads "Support digest, agent for Sam" (adr/0021). Only the
// asker and the people they could already name are told: the list is not a
// way to learn who stands behind an agent.
func (s *Service) nameResponsible(ctx context.Context, actor domain.Actor, grants []Grant) error {
	var agents []uuid.UUID
	for _, g := range grants {
		if g.Principal.Agent {
			agents = append(agents, g.Principal.ID)
		}
	}
	if len(agents) == 0 {
		return nil
	}
	rows, err := s.store.AgentResponsible(ctx, agents)
	if err != nil {
		return fmt.Errorf("list who answers for an agent: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	known, err := s.store.KnownPeople(ctx, sqlcgen.KnownPeopleParams{UserID: actor.ID, RowLimit: knownLimit})
	if err != nil {
		return fmt.Errorf("list people: %w", err)
	}
	may := map[uuid.UUID]bool{actor.ID: true}
	for _, k := range known {
		may[k.ID] = true
	}
	by := map[uuid.UUID][]Named{}
	for _, r := range rows {
		if !may[r.ID] {
			continue
		}
		name := r.Name
		if name == "" {
			name = r.Email
		}
		by[r.AgentID] = append(by[r.AgentID], Named{ID: r.ID, Name: name})
	}
	for i := range grants {
		if grants[i].Principal.Agent {
			grants[i].Principal.Responsible = by[grants[i].Principal.ID]
		}
	}
	return nil
}

// SharedDocument is a document somebody can open that the asker owns or
// shared with them, and every grant of the asker's that lets them: a document shared with a person directly and with a
// group they are in names both, so taking one away is not mistaken for
// taking access away.
type SharedDocument struct {
	Document Target
	// Permission is the most any of the grants gives.
	Permission domain.Permission
	Via        []SharedVia
}

// SharedVia is one reason behind a SharedDocument: a grant, or a standing
// folder share covering it.
type SharedVia struct {
	// Grantee is who it was given to: the principal asked about, or
	// "group:<slug>" for a group they are in, Everyone included.
	Grantee    string
	Permission domain.Permission
	Reason     string
	GrantedAt  time.Time
	// Folder is the folder share covering the document, as space:path. It is
	// set on the grant that share made, or, where the document was shared
	// before the folder was and the share found nothing to add, on an entry
	// of its own: the folder share is still a reason they can open it, and
	// the one that goes on holding if the older grant is taken away.
	Folder string
}

// sharedWithLimit bounds one answer. More grants than this from one person to
// another is a folder share's worth of documents, and the answer says it was
// cut short rather than pretending to be whole.
const sharedWithLimit = 2000

// SharedWith answers "what have I given this person?": the documents the
// principal can open, optionally within one folder, through grants -- to them,
// or to a group they are in -- on the actor's own documents, or made by the
// actor as an editor (adr/0020). Those are the ones the actor could already
// list the access of, and the ones they can do something about.
// SharedWithResult is what one person or group was given.
type SharedWithResult struct {
	Principal Principal
	Documents []SharedDocument
	// Folders are the standing folder shares that reach them, which go on
	// sharing what is put in those folders.
	Folders []FolderShare
	// Truncated says Documents was cut short.
	Truncated bool
}

func (s *Service) SharedWith(ctx context.Context, actor domain.Actor, principalRef, folderRef string) (SharedWithResult, error) {
	principal, err := s.ResolvePrincipal(ctx, principalRef)
	if err != nil {
		return SharedWithResult{}, err
	}
	// A folder written the way every folder tool takes one, "wiki:se"; one
	// without a space is in wiki. It was read as a bare path, so "wiki:se"
	// matched nothing and said so by being empty.
	var within *Folder
	if strings.TrimSpace(folderRef) != "" {
		f, err := ParseFolder(folderRef)
		if err != nil {
			return SharedWithResult{}, err
		}
		within = &f
	}
	groups := []uuid.UUID{}
	if principal.Type == domain.PrincipalUser {
		if groups, err = s.store.GroupIDsForUser(ctx, principal.ID); err != nil {
			return SharedWithResult{}, fmt.Errorf("load memberships: %w", err)
		}
	}
	params := sqlcgen.OwnedDocumentsSharedWithParams{
		OwnerID:       actor.ID,
		PrincipalType: toSqlcPrincipal(principal.Type), PrincipalID: principal.ID,
		GroupIds: groups, RowLimit: sharedWithLimit,
	}
	if within != nil {
		params.Space, params.Folder = string(within.Space), within.Path
	}
	rows, err := s.store.OwnedDocumentsSharedWith(ctx, params)
	if err != nil {
		return SharedWithResult{}, fmt.Errorf("shared with: %w", err)
	}
	folders, err := s.folderSharesTo(ctx, actor, principal, groups)
	if err != nil {
		return SharedWithResult{}, err
	}

	// A grant made as an editor stays on the page after the editor loses it;
	// the answer names only pages the asker can still read.
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	readable, err := s.store.Readable(ctx, actor, ids)
	if err != nil {
		return SharedWithResult{}, err
	}

	var out []SharedDocument
	index := map[uuid.UUID]int{}
	for _, r := range rows {
		if !readable[r.ID] {
			continue
		}
		i, seen := index[r.ID]
		if !seen {
			i = len(out)
			index[r.ID] = i
			out = append(out, SharedDocument{Document: Target{
				ID:      r.ID,
				Address: domain.Address{Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug},
				Title:   r.Title,
			}})
		}
		grantee := principal.Ref()
		if r.PrincipalType == sqlcgen.PrincipalTypeGroup && (r.PrincipalID != principal.ID || principal.Type != domain.PrincipalGroup) {
			grantee = "group:"
			if r.GroupSlug != nil {
				grantee += *r.GroupSlug
			}
		}
		permission := domain.Permission(r.Permission)
		out[i].Via = append(out[i].Via, SharedVia{
			Grantee: grantee, Permission: permission, Reason: r.GrantReason, GrantedAt: r.CreatedAt,
		})
		if permission == domain.PermissionWrite || out[i].Permission == "" {
			out[i].Permission = permission
		}
	}
	for i := range out {
		out[i].Via = withFolderShares(out[i], folders)
	}
	if within != nil {
		// The folder shares reaching them that bear on this folder: inside
		// it, or above it and so covering it.
		kept := folders[:0]
		for _, f := range folders {
			if within.Contains(domain.Address{Space: f.Folder.Space, Path: f.Folder.Path}) ||
				f.Folder.Contains(domain.Address{Space: within.Space, Path: within.Path}) {
				kept = append(kept, f)
			}
		}
		folders = kept
	}
	return SharedWithResult{
		Principal: principal, Documents: out, Folders: folders, Truncated: len(rows) == sharedWithLimit,
	}, nil
}

// withFolderShares adds to a document's reasons the folder shares covering
// it: on the grant a folder share made, it names the folder; a folder share
// that found the document already shared, and so made no grant, gets an
// entry of its own.
func withFolderShares(doc SharedDocument, folders []FolderShare) []SharedVia {
	via := doc.Via
	for _, f := range folders {
		if !f.Folder.Contains(doc.Document.Address) {
			continue
		}
		grantee := f.Principal.Ref()
		named := false
		for i := range via {
			if via[i].Grantee == grantee && via[i].Reason == ReasonFolder && via[i].Folder == "" {
				via[i].Folder, named = f.Folder.String(), true
				break
			}
		}
		if !named {
			via = append(via, SharedVia{
				Grantee: grantee, Permission: f.Permission, Reason: ReasonFolder,
				GrantedAt: f.CreatedAt, Folder: f.Folder.String(),
			})
		}
	}
	return via
}

// RecentGrant is one document an actor gained access to.
type RecentGrant struct {
	Document   Target
	Permission domain.Permission
	GrantedBy  *uuid.UUID
	Reason     string
	BatchID    *uuid.UUID
	GrantedAt  time.Time
}

// RecentGrants answers "what was I given access to recently?".
//
// Read from the append-only event log rather than the ACL, which holds only
// current state: a re-grant overwrites its timestamp and a revoke leaves no
// row. The query filters out access since revoked, because announcing access
// that no longer exists is worse than saying nothing.
func (s *Service) RecentGrants(ctx context.Context, actor domain.Actor, since time.Time, limit int32) ([]RecentGrant, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.store.RecentGrantsForUser(ctx, sqlcgen.RecentGrantsForUserParams{
		UserID: actor.ID, Since: since, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("recent grants: %w", err)
	}
	// A grant is not the whole of reading: a page holding a connection's
	// data the actor may not see is not theirs to read, nor to have named.
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.DocumentID)
	}
	readable, err := s.store.Readable(ctx, actor, ids)
	if err != nil {
		return nil, err
	}

	out := make([]RecentGrant, 0, len(rows))
	for _, r := range rows {
		if !readable[r.DocumentID] {
			continue
		}
		g := RecentGrant{
			Document: Target{
				ID:      r.DocumentID,
				Address: domain.Address{Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug},
				Title:   r.Title,
			},
			GrantedBy: r.GrantedByActor,
			BatchID:   r.BatchID,
			GrantedAt: r.CreatedAt,
		}
		if r.Permission != nil {
			g.Permission = domain.Permission(*r.Permission)
		}
		if r.GrantReason != nil {
			g.Reason = *r.GrantReason
		}
		out = append(out, g)
	}
	return out, nil
}

/* ---------------------------------------------------------------- helpers -- */

// loadForShare resolves a document and checks the actor may share it.
//
// A document the actor cannot read reports not-found, so probing for documents
// by attempting to share them reveals nothing.
func (s *Service) loadForShare(ctx context.Context, actor domain.Actor, ref string) (sqlcgen.Document, domain.DocumentFacts, error) {
	row, grants, err := s.load(ctx, ref)
	if err != nil {
		return sqlcgen.Document{}, domain.DocumentFacts{}, err
	}
	sources, err := s.store.Sources(ctx, []uuid.UUID{row.ID})
	if err != nil {
		return sqlcgen.Document{}, domain.DocumentFacts{}, err
	}
	facts := domain.DocumentFacts{
		ID: row.ID, Space: domain.Space(row.Space),
		Status: domain.DocumentStatus(row.Status), CreatedBy: row.CreatedBy,
		Deleted: row.DeletedAt != nil, Quarantined: row.QuarantinedAt != nil, Grants: grants,
		Sources: sources[row.ID],
	}
	if !domain.CanRead(actor, facts) {
		return sqlcgen.Document{}, domain.DocumentFacts{}, domain.DeniedRead("document")
	}
	if d := domain.ExplainShare(actor, facts); !d.Allowed {
		return sqlcgen.Document{}, domain.DocumentFacts{}, domain.Denied("share this document", d)
	}
	return row, facts, nil
}

func (s *Service) load(ctx context.Context, ref string) (sqlcgen.Document, []domain.Grant, error) {
	var (
		row sqlcgen.Document
		err error
	)
	if id, parseErr := uuid.Parse(ref); parseErr == nil {
		row, err = s.store.GetDocument(ctx, id)
	} else {
		addr, addrErr := domain.ParseAddress(ref)
		if addrErr != nil {
			return sqlcgen.Document{}, nil, domain.Invalid("%q is not a document id or address", ref)
		}
		row, err = s.store.GetDocumentByAddress(ctx, sqlcgen.GetDocumentByAddressParams{
			Space: sqlcgen.Space(addr.Space), Path: addr.Path, Slug: addr.Slug,
		})
	}
	if err != nil {
		if store.IsNotFound(err) {
			return sqlcgen.Document{}, nil, domain.ErrNotFound
		}
		return sqlcgen.Document{}, nil, fmt.Errorf("load document: %w", err)
	}

	rows, err := s.store.GrantsForDocument(ctx, row.ID)
	if err != nil {
		return sqlcgen.Document{}, nil, fmt.Errorf("load grants: %w", err)
	}
	grants := make([]domain.Grant, 0, len(rows))
	for _, r := range rows {
		grants = append(grants, domain.Grant{
			PrincipalType: domain.PrincipalType(r.PrincipalType),
			PrincipalID:   r.PrincipalID,
			Permission:    domain.Permission(r.Permission),
		})
	}
	return row, grants, nil
}

// resolveDeclined keeps the declines the actor could have acted on: documents
// they may share. A decline is a decision about a document one may share. Honouring
// any other would let a caller learn whether an address exists -- a decline
// that resolved changes the response -- and write decisions onto documents
// that are not theirs. The rest are dropped without a word, for the same
// reason.
func (s *Service) resolveDeclined(ctx context.Context, actor domain.Actor, refs []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		row, _, err := s.loadForShare(ctx, actor, ref)
		if err != nil {
			continue
		}
		out = append(out, row.ID)
	}
	return out, nil
}

// ownPermission is what p may do with the document by itself: write for its
// creator, its own grant's permission otherwise, empty for none. Grants to
// groups it is in are not counted; canAlready counts them.
func ownPermission(facts domain.DocumentFacts, p Principal) domain.Permission {
	if p.Type == domain.PrincipalUser && facts.CreatedBy == p.ID {
		return domain.PermissionWrite
	}
	for _, g := range facts.Grants {
		if g.PrincipalType == p.Type && g.PrincipalID == p.ID {
			return g.Permission
		}
	}
	return ""
}

// covers reports whether holding `have` already gives `want`: write covers
// both, read covers read, nothing covers nothing.
func covers(have, want domain.Permission) bool {
	return have == domain.PermissionWrite || (have != "" && have == want)
}

// access is what a recipient may already do with a document, and the group
// whose grant gives it when that is not their own.
type access struct {
	permission domain.Permission
	through    uuid.UUID
}

// canAlready is what p may already do with the document by any grant that
// reaches it: its own, or one to a group in groups (see reach). The most any
// of them gives wins, as it does when they open it; their own is named over a
// group's that gives no more.
func canAlready(facts domain.DocumentFacts, p Principal, groups []uuid.UUID) access {
	got := access{permission: ownPermission(facts, p)}
	for _, g := range facts.Grants {
		if got.permission == domain.PermissionWrite {
			break
		}
		if g.PrincipalType != domain.PrincipalGroup || !slices.Contains(groups, g.PrincipalID) {
			continue
		}
		if got.permission == "" || g.Permission == domain.PermissionWrite {
			got = access{permission: g.Permission, through: g.PrincipalID}
		}
	}
	return got
}

func targetOf(row sqlcgen.Document) Target {
	return Target{
		ID: row.ID,
		Address: domain.Address{
			Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug,
		},
		Title: row.Title,
	}
}

// appendAccessEvent names who gained or lost access, which is what an
// automation triggered by it is told as its recipient.
func appendAccessEvent(ctx context.Context, q *sqlcgen.Queries, eventType string, docID, actorID uuid.UUID, principal Principal, batchID uuid.UUID) error {
	fields := map[string]any{
		"principal_type": string(principal.Type),
		"principal_id":   principal.ID,
	}
	if batchID != uuid.Nil {
		fields["batch_id"] = batchID
	}
	// A grant made by an automation carries the cascade depth, so a script
	// firing on access.granted cannot share its way into a loop.
	fields = outbox.StampChainDepth(ctx, fields)

	payload, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: eventType, SubjectType: "access",
		DocumentID: &docID, ActorID: &actorID, Payload: payload,
	})
	return err
}

// notifyCreators tells the creator of each page somebody else just shared,
// one notification per creator for the batch. It is raised for a share with
// Everyone, which tells nobody else, and for a quiet share: a quiet share
// spares the recipients, and the creator is not one of them.
func notifyCreators(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, recipient Principal,
	permission domain.Permission, granted []sqlcgen.Document, batchID uuid.UUID) error {
	byCreator := map[uuid.UUID][]sqlcgen.Document{}
	var creators []uuid.UUID
	for _, row := range granted {
		if row.CreatedBy == actor.ID || slices.Contains(actor.StewardOf, row.CreatedBy) {
			continue
		}
		if _, seen := byCreator[row.CreatedBy]; !seen {
			creators = append(creators, row.CreatedBy)
		}
		byCreator[row.CreatedBy] = append(byCreator[row.CreatedBy], row)
	}
	if len(creators) == 0 {
		return nil
	}
	// An agent has no inbox: the people who stand in for it as creator are
	// told instead (adr/0021).
	agents, err := q.AgentSlugsByIDs(ctx, creators)
	if err != nil {
		return err
	}
	stewards := map[uuid.UUID][]uuid.UUID{}
	if len(agents) > 0 {
		ids := make([]uuid.UUID, 0, len(agents))
		for _, a := range agents {
			ids = append(ids, a.UserID)
			stewards[a.UserID] = []uuid.UUID{}
		}
		rows, err := q.AgentResponsible(ctx, ids)
		if err != nil {
			return err
		}
		for _, r := range rows {
			stewards[r.AgentID] = append(stewards[r.AgentID], r.ID)
		}
	}
	for _, creator := range creators {
		payload, err := resharePayload(actor, recipient, permission, byCreator[creator])
		if err != nil {
			return err
		}
		tell := []uuid.UUID{creator}
		if people, isAgent := stewards[creator]; isAgent {
			tell = people
		}
		for _, who := range tell {
			if who == actor.ID {
				continue
			}
			if _, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
				ID: domain.NewID(), RecipientID: who,
				Type: NotifyAccessReshared, SubjectType: "share",
				SubjectID: &batchID, Payload: payload, BatchID: &batchID,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// resharePayload is notificationPayload, with whom the pages went to and how.
func resharePayload(actor domain.Actor, recipient Principal, permission domain.Permission, rows []sqlcgen.Document) (json.RawMessage, error) {
	payload := sharePayload(actor, rows)
	payload["shared_by_name"] = actor.Name
	payload["shared_with"] = recipient.Ref()
	payload["shared_with_name"] = recipient.Name
	payload["permission"] = permission
	return json.Marshal(payload)
}

func notificationPayload(actor domain.Actor, rows []sqlcgen.Document) (json.RawMessage, error) {
	return json.Marshal(sharePayload(actor, rows))
}

func sharePayload(actor domain.Actor, rows []sqlcgen.Document) map[string]any {
	docs := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		addr := domain.Address{
			Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug,
		}
		docs = append(docs, map[string]any{
			"id": row.ID, "title": row.Title, "address": addr.String(),
		})
	}
	return map[string]any{
		"count": len(rows), "shared_by": actor.Email, "documents": docs,
	}
}

func shortReason(err error) string {
	switch {
	case isErr(err, domain.ErrNotFound):
		return "not found"
	case isErr(err, domain.ErrForbidden):
		return "not permitted to share"
	case isErr(err, domain.ErrInvalid):
		return "invalid reference"
	default:
		return err.Error()
	}
}
