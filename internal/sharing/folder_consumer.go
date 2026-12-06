package sharing

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
)

// ActorResolver turns a document's owner into the actor a folder share acts
// as: a share is checked against its owner's permissions like any other.
type ActorResolver interface {
	ActorByID(ctx context.Context, id uuid.UUID) (domain.Actor, error)
}

// FolderConsumer applies standing folder shares off the outbox, as a document
// arrives in a shared folder: made there, moved there, or brought back there.
// Off the outbox rather than in the write, so a share failing never fails the
// save, and a retry finishes what a crash interrupted.
type FolderConsumer struct {
	store   *store.Store
	sharing *Service
	auth    ActorResolver
}

func NewFolderConsumer(st *store.Store, sharing *Service, auth ActorResolver) *FolderConsumer {
	return &FolderConsumer{store: st, sharing: sharing, auth: auth}
}

func (c *FolderConsumer) Name() string { return "folder_shares" }

func (c *FolderConsumer) Handles(eventType string) bool {
	switch eventType {
	case "document.created", "document.moved", "document.restored":
		return true
	}
	return false
}

func (c *FolderConsumer) Handle(ctx context.Context, ev outbox.Event) error {
	if ev.DocumentID == nil {
		return nil
	}
	row, err := c.store.GetDocument(ctx, *ev.DocumentID)
	if store.IsNotFound(err) || (err == nil && row.DeletedAt != nil) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load document: %w", err)
	}

	// A departed owner's folder shares rest, as their automations do: nothing
	// is shared in the name of someone who is not there.
	user, err := c.store.GetUser(ctx, row.CreatedBy)
	if err != nil {
		return fmt.Errorf("load owner: %w", err)
	}
	if !user.IsActive || user.Kind != string(domain.KindPerson) {
		return nil
	}
	owner, err := c.auth.ActorByID(ctx, row.CreatedBy)
	if err != nil {
		return fmt.Errorf("resolve owner: %w", err)
	}

	// Part of the cascade that moved the document here, so an automation
	// reacting to the grant cannot loop through a folder share more freely
	// than through any other write.
	ctx = outbox.WithChainDepth(ctx, outbox.DepthOf(ev))
	addr := domain.Address{Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug}
	return c.sharing.ApplyFolderShares(ctx, owner, row.ID, addr)
}
