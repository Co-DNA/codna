// Package linkgraph maintains the edges between documents: extracting links
// from bodies, resolving them to targets, and moving them between the four
// states described in docs/linking.md.
package linkgraph

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

type Resolver struct {
	store *store.Store
}

func New(st *store.Store) *Resolver { return &Resolver{store: st} }

func (r *Resolver) Name() string { return "linkgraph" }

func (r *Resolver) Handles(eventType string) bool {
	switch eventType {
	case "document.created", "document.updated", "document.moved",
		"document.deleted", "document.restored":
		return true
	}
	return false
}

func (r *Resolver) Handle(ctx context.Context, ev outbox.Event) error {
	if ev.DocumentID == nil {
		return nil
	}
	row, err := r.store.GetDocument(ctx, *ev.DocumentID)
	if err != nil {
		if store.IsNotFound(err) {
			return nil // hard-deleted; its edges went with it
		}
		return fmt.Errorf("load document: %w", err)
	}

	switch ev.Type {
	case "document.created":
		if err := r.extract(ctx, ev, row); err != nil {
			return err
		}
		return r.attachPending(ctx, row)

	case "document.updated":
		return r.extract(ctx, ev, row)

	case "document.moved":
		// Re-extracting is not optional here. The document's own hrefs are
		// relative to its folder: the move rewrote them to reach the same
		// documents from the new one, and in raw, which is never rewritten,
		// the same text now means something else.
		if err := r.extract(ctx, ev, row); err != nil {
			return err
		}
		// Inbound links keep target_id and so still work; it is the written
		// text that is now out of date, which is a fact to surface rather
		// than a breakage to repair.
		if err := r.markInbound(ctx, ev, row, EventLinkBecameStale); err != nil {
			return fmt.Errorf("mark inbound stale: %w", err)
		}
		// Its new address may be one somebody has been linking to already.
		return r.attachPending(ctx, row)

	case "document.deleted":
		if err := r.markInbound(ctx, ev, row, EventLinkBecameBroken); err != nil {
			return fmt.Errorf("mark inbound broken: %w", err)
		}
		return nil

	case "document.restored":
		if _, err := r.store.RestoreInboundLinks(ctx, &row.ID); err != nil {
			return fmt.Errorf("restore inbound links: %w", err)
		}
		if err := r.extract(ctx, ev, row); err != nil {
			return err
		}
		return r.attachPending(ctx, row)
	}
	return nil
}

// extract rebuilds the outbound edges of a document from its body and its
// frontmatter, whose links are the page's too (docs/adr/0049).
//
// A full replace rather than an incremental diff: the page is the truth about
// what links to what, so anything no longer written is no longer an edge.
func (r *Resolver) extract(ctx context.Context, ev outbox.Event, row sqlcgen.Document) error {
	source := domain.Address{Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug}
	var front map[string]any
	// Frontmatter that does not decode has no links to give; the body still does.
	_ = json.Unmarshal(row.FrontmatterExtra, &front)
	links := markdown.InternalLinks(markdown.ExtractPageLinks(source, row.Content, front))

	// What each href reached before this pass. A link whose target has since
	// been deleted is told apart from one written to an empty address by it.
	existing, err := r.store.LinksFromDocument(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("load links: %w", err)
	}
	prior := make(map[string]sqlcgen.DocumentLink, len(existing))
	for _, e := range existing {
		prior[e.HrefAsWritten] = e
	}

	keep := make([]string, 0, len(links))
	broke := map[uuid.UUID]*breakage{}
	var order []uuid.UUID
	for _, l := range links {
		var was *sqlcgen.DocumentLink
		if e, ok := prior[l.Href]; ok {
			was = &e
		}
		target, state, gone, err := r.resolve(ctx, ev, l.Target, was)
		if err != nil {
			return err
		}
		address := l.Target.String()
		text := l.Text
		link := sqlcgen.UpsertLinkParams{
			ID:              domain.NewID(),
			SourceID:        row.ID,
			TargetID:        target,
			HrefAsWritten:   l.Href,
			ResolvedAddress: &address,
			LinkText:        &text,
			OccurrenceCount: int32(l.Occurrences),
			State:           state,
		}
		keep = append(keep, l.Href)

		// A link that breaks here is the news markInbound would have told,
		// had it reached the link first, so it is written the same way:
		// together with its event. One already broken toward this document
		// was told when it broke.
		if gone != nil && (was == nil || was.State != sqlcgen.LinkStateBroken ||
			was.TargetID == nil || *was.TargetID != gone.ID) {
			b, ok := broke[gone.ID]
			if !ok {
				b = &breakage{target: *gone}
				broke[gone.ID] = b
				order = append(order, gone.ID)
			}
			b.links = append(b.links, link)
			continue
		}

		if _, err := r.store.UpsertLink(ctx, link); err != nil {
			return fmt.Errorf("upsert link %s: %w", l.Href, err)
		}
	}

	for _, id := range order {
		b := broke[id]
		if err := r.store.Tx(ctx, func(q *sqlcgen.Queries) error {
			hrefs := make([]string, 0, len(b.links))
			for _, link := range b.links {
				if _, err := q.UpsertLink(ctx, link); err != nil {
					return fmt.Errorf("upsert link %s: %w", link.HrefAsWritten, err)
				}
				hrefs = append(hrefs, link.HrefAsWritten)
			}
			// The deletion broke them, so the deleter is the actor, as in the
			// event markInbound raises. A tombstone's last writer is whoever
			// deleted it.
			return appendLinkEvent(ctx, q, ev, EventLinkBecameBroken,
				row.ID, b.target, hrefs, b.target.UpdatedBy)
		}); err != nil {
			return fmt.Errorf("break links to %s: %w", id, err)
		}
	}

	if _, err := r.store.DeleteRemovedLinks(ctx, sqlcgen.DeleteRemovedLinksParams{
		SourceID: row.ID, KeepHrefs: keep,
	}); err != nil {
		return fmt.Errorf("prune links: %w", err)
	}
	return nil
}

// breakage is one source's links that broke toward one deleted document.
type breakage struct {
	target sqlcgen.Document
	links  []sqlcgen.UpsertLinkParams
}

// resolve decides what a written address points at. gone is set when the
// answer is broken: the deleted document the link points at.
//
// Broken is a transition -- an edge whose target was deleted -- not an
// outcome of writing a link. A link written to an address nothing occupies is
// `pending`, even if a deleted document once lived there, and stays hopeful:
// it will attach itself if a document appears there, including one that is
// restored.
//
// But resolve reads the present, and the present can be later than the link.
// The outbox may not reach a new link until its target has been deleted, and
// an edit to a page reads every link on it again, long after one of them broke.
// Either way the link was there while its target lived, so it is broken toward
// that target, not pending; see deletedTarget.
func (r *Resolver) resolve(ctx context.Context, ev outbox.Event, addr domain.Address, was *sqlcgen.DocumentLink) (target *uuid.UUID, state sqlcgen.LinkState, gone *sqlcgen.Document, err error) {
	live, err := r.store.GetDocumentByAddress(ctx, sqlcgen.GetDocumentByAddressParams{
		Space: sqlcgen.Space(addr.Space), Path: addr.Path, Slug: addr.Slug,
	})
	if err == nil {
		return &live.ID, sqlcgen.LinkStateResolved, nil, nil
	}
	if !store.IsNotFound(err) {
		return nil, "", nil, fmt.Errorf("resolve %s: %w", addr, err)
	}

	// Nothing lives there now -- but something may have, and moved away. That
	// is a stale href pointing at a document that still exists, which is worth
	// telling its author about.
	moved, err := r.store.GetDocumentByHistoricAddress(ctx,
		sqlcgen.GetDocumentByHistoricAddressParams{
			Space: sqlcgen.Space(addr.Space), Path: addr.Path, Slug: addr.Slug,
		})
	if err == nil {
		return &moved.ID, sqlcgen.LinkStateStaleText, nil, nil
	}
	if !store.IsNotFound(err) {
		return nil, "", nil, fmt.Errorf("resolve historic %s: %w", addr, err)
	}

	gone, err = r.deletedTarget(ctx, ev, addr, was)
	if err != nil {
		return nil, "", nil, err
	}
	if gone != nil {
		return &gone.ID, sqlcgen.LinkStateBroken, gone, nil
	}
	return nil, sqlcgen.LinkStatePending, nil, nil
}

// deletedTarget finds the deleted document a link was written to while it
// lived, if there is one.
func (r *Resolver) deletedTarget(ctx context.Context, ev outbox.Event, addr domain.Address, was *sqlcgen.DocumentLink) (*sqlcgen.Document, error) {
	// The edge already reached a document through this address, so that
	// document's deletion is what broke it. Reading the link again, as every
	// edit to its page does, does not change that.
	if was != nil && was.TargetID != nil &&
		was.ResolvedAddress != nil && *was.ResolvedAddress == addr.String() {
		doc, err := r.store.GetDocument(ctx, *was.TargetID)
		if err == nil && doc.DeletedAt != nil {
			return &doc, nil
		}
		if err != nil && !store.IsNotFound(err) {
			return nil, fmt.Errorf("load link target: %w", err)
		}
	}

	// Or nothing had read the link yet when its target was deleted. The first
	// document deleted from the address after the event that wrote the link
	// is the one the link was there to see: it lived there when the link was
	// written, or arrived later and would have attached it.
	doc, err := r.store.GetDeletedDocumentAfter(ctx, sqlcgen.GetDeletedDocumentAfterParams{
		Space: sqlcgen.Space(addr.Space), Path: addr.Path, Slug: addr.Slug,
		WrittenAt: &ev.CreatedAt,
	})
	if err == nil {
		return &doc, nil
	}
	if store.IsNotFound(err) {
		return nil, nil
	}
	return nil, fmt.Errorf("resolve deleted %s: %w", addr, err)
}

// attachPending resolves links that were written against this document's
// address before it existed, so backlinks light up without anyone acting.
func (r *Resolver) attachPending(ctx context.Context, row sqlcgen.Document) error {
	addr := domain.Address{
		Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug,
	}.String()

	if _, err := r.store.ResolvePendingLinks(ctx, sqlcgen.ResolvePendingLinksParams{
		TargetID: &row.ID, Address: &addr,
	}); err != nil {
		return fmt.Errorf("attach pending links: %w", err)
	}
	return nil
}

// The events emitted when a document's inbound links change state. Their
// subject is the *linking* document, because its author is the one who can do
// something about it -- update the href, drop the link, or ask for the target
// back.
const (
	EventLinkBecameStale  = "link.became_stale"
	EventLinkBecameBroken = "link.became_broken"
)

// markInbound moves a target's inbound edges to a new state and records an
// event for each document that links to it, in one transaction.
//
// Together, because that is the outbox's whole guarantee: a state change
// without its event is an automation that never hears about it, and an event
// without its state change describes something that did not happen.
func (r *Resolver) markInbound(ctx context.Context, ev outbox.Event, target sqlcgen.Document, eventType string) error {
	return r.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var changed []changedEdge
		switch eventType {
		case EventLinkBecameStale:
			rows, err := q.MarkInboundLinksStale(ctx, &target.ID)
			if err != nil {
				return err
			}
			for _, e := range rows {
				changed = append(changed, changedEdge{e.SourceID, e.HrefAsWritten})
			}
		case EventLinkBecameBroken:
			rows, err := q.MarkInboundLinksBroken(ctx, &target.ID)
			if err != nil {
				return err
			}
			for _, e := range rows {
				changed = append(changed, changedEdge{e.SourceID, e.HrefAsWritten})
			}
		default:
			return fmt.Errorf("unknown link event %q", eventType)
		}

		// One event per linking document, not per edge: a page that links to
		// the target twice is one page for its author to fix.
		hrefs := map[uuid.UUID][]string{}
		var order []uuid.UUID
		for _, e := range changed {
			if _, seen := hrefs[e.source]; !seen {
				order = append(order, e.source)
			}
			hrefs[e.source] = append(hrefs[e.source], e.href)
		}

		for _, source := range order {
			if err := appendLinkEvent(ctx, q, ev, eventType,
				source, target, hrefs[source], ev.ActorID); err != nil {
				return err
			}
		}
		return nil
	})
}

// appendLinkEvent records that source's links to target, the hrefs, moved to
// a new state, as part of the cascade cause began.
func appendLinkEvent(ctx context.Context, q *sqlcgen.Queries, cause outbox.Event, eventType string,
	source uuid.UUID, target sqlcgen.Document, hrefs []string, actor *uuid.UUID) error {
	address := domain.Address{
		Space: domain.Space(target.Space), Path: target.Path, Slug: target.Slug,
	}.String()

	fields := map[string]any{
		"target_id":      target.ID,
		"target_address": address,
		"target_title":   target.Title,
		"hrefs":          hrefs,
	}
	// Part of the same cascade as the event that caused it, so an automation
	// reacting to a broken link cannot loop through here any more freely than
	// through a document write.
	if depth := outbox.DepthOf(cause); depth > 0 {
		fields[outbox.ChainDepthKey] = depth
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: eventType, SubjectType: "document",
		SubjectID: &source, DocumentID: &source, ActorID: actor, Payload: payload,
	})
	return err
}

type changedEdge struct {
	source uuid.UUID
	href   string
}
