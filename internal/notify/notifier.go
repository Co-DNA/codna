// Package notify turns events into things people are asked to do.
//
// It exists because the link graph records consequences nobody would otherwise
// see: moving a document leaves other people's links pointing at an address
// that no longer exists, and deleting one leaves them pointing at nothing. The
// graph knows; without this, the authors never find out.
package notify

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Notification types.
const (
	TypeTargetMoved   = "link.target_moved"
	TypeTargetDeleted = "link.target_deleted"
)

type Notifier struct {
	store *store.Store
}

func New(st *store.Store) *Notifier { return &Notifier{store: st} }

func (n *Notifier) Name() string { return "notifier" }

func (n *Notifier) Handles(eventType string) bool {
	switch eventType {
	case "document.moved", "document.deleted", "document.restored":
		return true
	}
	return false
}

func (n *Notifier) Handle(ctx context.Context, ev outbox.Event) error {
	if ev.DocumentID == nil {
		return nil
	}
	target := *ev.DocumentID

	switch ev.Type {
	case "document.moved":
		return n.notifyLinkingAuthors(ctx, ev, target, TypeTargetMoved)

	case "document.deleted":
		return n.notifyLinkingAuthors(ctx, ev, target, TypeTargetDeleted)

	case "document.restored":
		// Restoring answers the question, so the decisions it raised resolve
		// themselves. Leaving them would have people acting on a problem that
		// no longer exists.
		if _, err := n.store.ResolveNotificationsForSubject(ctx,
			sqlcgen.ResolveNotificationsForSubjectParams{
				SubjectType: "document", SubjectID: &target,
				Types: []string{TypeTargetDeleted, TypeTargetMoved},
			}); err != nil {
			return fmt.Errorf("resolve notifications: %w", err)
		}
	}
	return nil
}

func (n *Notifier) notifyLinkingAuthors(ctx context.Context, ev outbox.Event, target uuid.UUID, kind string) error {
	doc, err := n.store.GetDocument(ctx, target)
	if err != nil {
		if store.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("load document: %w", err)
	}

	actor := uuid.Nil
	if ev.ActorID != nil {
		actor = *ev.ActorID
	}

	authors, err := n.store.InboundLinkAuthorsWhoCanSeeTarget(ctx,
		sqlcgen.InboundLinkAuthorsWhoCanSeeTargetParams{TargetID: &target, ActorID: actor})
	if err != nil {
		return fmt.Errorf("find linking authors: %w", err)
	}
	if len(authors) == 0 {
		return nil
	}

	address := domain.Address{
		Space: domain.Space(doc.Space), Path: doc.Path, Slug: doc.Slug,
	}.String()

	payload := map[string]any{
		"document": map[string]any{"id": doc.ID, "title": doc.Title, "address": address},
	}
	// The move payload carries both addresses so the prompt can read "points at
	// X, which moved to Y" rather than a bare "a link is stale".
	if kind == TypeTargetMoved {
		var moved struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		if err := json.Unmarshal(ev.Payload, &moved); err == nil && moved.From != "" {
			payload["from"] = moved.From
			payload["to"] = moved.To
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	for _, author := range authors {
		if _, err := n.store.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: author,
			Type: kind, SubjectType: "document", SubjectID: &target,
			Payload: encoded,
			// This one asks for something rather than merely informing, so it
			// stays in front of the person until they answer it.
			RequiresDecision: true,
		}); err != nil {
			return fmt.Errorf("create notification: %w", err)
		}
	}
	return nil
}
