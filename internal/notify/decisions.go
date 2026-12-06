package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Service answers "what needs my attention" and carries out the answer.
type Service struct {
	store     *store.Store
	documents *document.Service
}

func NewService(st *store.Store, docs *document.Service) *Service {
	return &Service{store: st, documents: docs}
}

// Target identifies a document in a decision.
type Target struct {
	ID      uuid.UUID
	Address domain.Address
	Title   string
}

// Decision is a link in the actor's own document that needs an answer.
type Decision struct {
	LinkID uuid.UUID
	Source Target
	Target Target
	State  domain.LinkState
	// Href is the link as currently written, and SuggestedHref what it would
	// become if updated. Both are shown so the change is reviewable rather
	// than a blind "fix it".
	Href          string
	SuggestedHref string
	TargetDeleted bool
}

// Pending lists link decisions waiting on this actor.
//
// Only links in documents they wrote, and only where they can see the target:
// a link to something private tells them nothing, because it never resolved as
// far as they are concerned.
func (s *Service) Pending(ctx context.Context, actor domain.Actor) ([]Decision, error) {
	rows, err := s.store.LinksNeedingDecision(ctx, sqlcgen.LinksNeedingDecisionParams{
		AuthorID: actor.ID, GroupIds: actor.GroupIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("load pending decisions: %w", err)
	}

	out := make([]Decision, 0, len(rows))
	for _, r := range rows {
		source, err := s.store.GetDocument(ctx, r.SourceID)
		if err != nil {
			continue
		}
		sourceAddr := domain.Address{
			Space: domain.Space(source.Space), Path: source.Path, Slug: source.Slug,
		}
		targetAddr := domain.Address{
			Space: domain.Space(r.TargetSpace), Path: r.TargetPath, Slug: r.TargetSlug,
		}

		d := Decision{
			LinkID: r.ID,
			Source: Target{ID: source.ID, Address: sourceAddr, Title: source.Title},
			Target: Target{Address: targetAddr, Title: r.TargetTitle},
			State:  domain.LinkState(r.State), Href: r.HrefAsWritten,
			TargetDeleted: r.TargetDeleted,
		}
		if r.TargetID != nil {
			d.Target.ID = *r.TargetID
		}
		// A deleted target has no address worth pointing at, so no suggestion
		// is offered: the choices there are drop it or restore it.
		if !r.TargetDeleted {
			d.SuggestedHref = domain.RelativeHref(sourceAddr, targetAddr)
		}
		out = append(out, d)
	}
	return out, nil
}

// UpdateLink rewrites a stale link to the target's current address.
//
// A normal edit, producing a normal revision authored by whoever decided --
// not a silent repair. Rewriting other people's documents automatically on
// every rename is exactly what this design refuses to do.
func (s *Service) UpdateLink(ctx context.Context, actor domain.Actor, linkID uuid.UUID) (Decision, error) {
	link, source, target, err := s.loadLink(ctx, linkID)
	if err != nil {
		return Decision{}, err
	}
	if target == nil {
		return Decision{}, domain.Invalid("this link has no target to point at")
	}
	// The new href is the target's current address, which is derived from its
	// title. Someone who cannot read the target must not learn it this way: as
	// far as they are concerned the link never resolved, which is also why it
	// is never offered to them as a decision.
	if _, err := s.documents.Get(ctx, actor, target.ID.String()); err != nil {
		return Decision{}, err
	}

	sourceAddr := domain.Address{
		Space: domain.Space(source.Space), Path: source.Path, Slug: source.Slug,
	}
	targetAddr := domain.Address{
		Space: domain.Space(target.Space), Path: target.Path, Slug: target.Slug,
	}
	newHref := domain.RelativeHref(sourceAddr, targetAddr)

	in, err := rewriteLink(source, func(text string) string {
		return markdown.ReplaceLinkHref(text, link.HrefAsWritten, newHref)
	})
	if err != nil {
		return Decision{}, err
	}
	in.ChangeSummary = fmt.Sprintf("update link to %s", targetAddr)
	if _, err := s.documents.Update(ctx, actor, source.ID.String(), in); err != nil {
		return Decision{}, err
	}

	if err := s.resolveFor(ctx, actor, link.TargetID); err != nil {
		return Decision{}, err
	}
	return Decision{LinkID: linkID, Href: link.HrefAsWritten, SuggestedHref: newHref}, nil
}

// DropLink removes the link markup, keeping the words that were linked.
func (s *Service) DropLink(ctx context.Context, actor domain.Actor, linkID uuid.UUID) error {
	link, source, _, err := s.loadLink(ctx, linkID)
	if err != nil {
		return err
	}

	in, err := rewriteLink(source, func(text string) string {
		return markdown.UnlinkHref(text, link.HrefAsWritten)
	})
	if err != nil {
		return err
	}
	in.ChangeSummary = "drop a link to a document that moved or was deleted"
	if _, err := s.documents.Update(ctx, actor, source.ID.String(), in); err != nil {
		return err
	}
	return s.resolveFor(ctx, actor, link.TargetID)
}

// KeepLink answers a moved link by leaving it as written. It still reaches the
// right document through its target; only its text is out of date. The answer
// is remembered until the link's state changes again -- its target moves
// once more or is deleted, or the link is rewritten -- and until then the
// question is not asked again. Nothing in the document changes.
//
// The link is looked up among the actor's own pending decisions, so keeping
// one is subject to exactly the rules that decide whether it is asked about:
// a link in somebody else's document, or to a document the actor cannot see,
// is not found.
func (s *Service) KeepLink(ctx context.Context, actor domain.Actor, linkID uuid.UUID) error {
	pending, err := s.Pending(ctx, actor)
	if err != nil {
		return err
	}
	var decision *Decision
	for i := range pending {
		if pending[i].LinkID == linkID {
			decision = &pending[i]
			break
		}
	}
	if decision == nil {
		return domain.ErrNotFound
	}
	if decision.TargetDeleted {
		return domain.Invalid("a link to a deleted document can't be kept as it is: drop it, or restore the document")
	}

	kept, err := s.store.KeepLink(ctx, linkID)
	if err != nil {
		return fmt.Errorf("keep link: %w", err)
	}
	if kept == 0 {
		// Its state changed between the two reads: it is a different question now.
		return domain.Conflict("that link changed while this was being decided; look at it again")
	}
	target := decision.Target.ID
	return s.resolveFor(ctx, actor, &target)
}

// Notification is an inbox entry.
type Notification struct {
	ID               uuid.UUID
	Type             string
	Status           string
	RequiresDecision bool
	Payload          map[string]any
	CreatedAt        time.Time
}

func (s *Service) Notifications(ctx context.Context, actor domain.Actor, limit int32) ([]Notification, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.store.ListNotifications(ctx, sqlcgen.ListNotificationsParams{
		RecipientID: actor.ID, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("load notifications: %w", err)
	}

	out := make([]Notification, 0, len(rows))
	for _, r := range rows {
		payload := map[string]any{}
		_ = json.Unmarshal(r.Payload, &payload)
		out = append(out, Notification{
			ID: r.ID, Type: r.Type, Status: r.Status,
			RequiresDecision: r.RequiresDecision, Payload: payload, CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

func (s *Service) MarkRead(ctx context.Context, actor domain.Actor, id uuid.UUID) error {
	return s.store.MarkNotificationRead(ctx, sqlcgen.MarkNotificationReadParams{
		ID: id, RecipientID: actor.ID,
	})
}

// Dismiss closes a notification without acting on it. Deliberately available
// for decisions too: leaving a link stale is a legitimate answer, and one the
// design explicitly allows.
func (s *Service) Dismiss(ctx context.Context, actor domain.Actor, id uuid.UUID) error {
	return s.store.ResolveNotification(ctx, sqlcgen.ResolveNotificationParams{
		ID: id, RecipientID: actor.ID,
	})
}

// UnreadCount is how much news this person has not seen. Decisions are counted
// separately, by Pending, so a moved link is never counted twice.
func (s *Service) UnreadCount(ctx context.Context, actor domain.Actor) (int64, error) {
	return s.store.UnreadNotificationCount(ctx, actor.ID)
}

// MarkAllRead marks every unread piece of news as read, and reports how many.
// A notification that asks for a decision is left alone: reading about a
// question is not answering it.
func (s *Service) MarkAllRead(ctx context.Context, actor domain.Actor) (int64, error) {
	return s.store.MarkAllNotificationsRead(ctx, actor.ID)
}

/* --------------------------------------------------------------- helpers -- */

// rewriteLink is the edit that changes a link wherever the page writes it:
// in its body, in its frontmatter (docs/adr/0049), or both.
func rewriteLink(source sqlcgen.Document, change func(string) string) (document.UpdateInput, error) {
	var in document.UpdateInput
	if body := change(source.Content); body != source.Content {
		in.Content = &body
	}
	var front map[string]any
	_ = json.Unmarshal(source.FrontmatterExtra, &front)
	if next, changed, _ := markdown.MapFrontmatterStrings(front, func(s string) (string, error) {
		return change(s), nil
	}); changed {
		in.FrontmatterExtra = &next
	}
	if in.Content == nil && in.FrontmatterExtra == nil {
		return in, domain.Invalid("could not find that link in the document")
	}
	return in, nil
}

func (s *Service) loadLink(ctx context.Context, linkID uuid.UUID) (sqlcgen.DocumentLink, sqlcgen.Document, *sqlcgen.Document, error) {
	link, err := s.store.GetLink(ctx, linkID)
	if err != nil {
		if store.IsNotFound(err) {
			return sqlcgen.DocumentLink{}, sqlcgen.Document{}, nil, domain.ErrNotFound
		}
		return sqlcgen.DocumentLink{}, sqlcgen.Document{}, nil, fmt.Errorf("load link: %w", err)
	}

	source, err := s.store.GetDocument(ctx, link.SourceID)
	if err != nil {
		return sqlcgen.DocumentLink{}, sqlcgen.Document{}, nil, domain.ErrNotFound
	}

	var target *sqlcgen.Document
	if link.TargetID != nil {
		if t, err := s.store.GetDocument(ctx, *link.TargetID); err == nil {
			target = &t
		}
	}
	return link, source, target, nil
}

// resolveFor closes the actor's notification about a target once they have
// acted on it, so an answered question stops being asked.
func (s *Service) resolveFor(ctx context.Context, actor domain.Actor, targetID *uuid.UUID) error {
	if targetID == nil {
		return nil
	}
	rows, err := s.store.PendingDecisions(ctx, actor.ID)
	if err != nil {
		return nil // the edit succeeded; a lingering notification is not worth failing over
	}
	for _, n := range rows {
		if n.SubjectID != nil && *n.SubjectID == *targetID {
			_ = s.store.ResolveNotification(ctx, sqlcgen.ResolveNotificationParams{
				ID: n.ID, RecipientID: actor.ID,
			})
		}
	}
	return nil
}
