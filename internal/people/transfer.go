package people

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// When someone leaves, what they owned has to go to someone who stays:
// otherwise their documents are readable by nobody who can still change who
// may read them, and their automations wait forever. Management moves it,
// without reading any of it -- and only away from someone already
// deactivated, so taking a person's documents is never quiet: they are
// signed out first, and the recipient is told.

// NotifyTransferred tells someone they now own what a departed person did.
const NotifyTransferred = "documents.transferred"

// EventTransferred is appended per document whose owner changed. The owner's
// key is on the document in the search index, so the indexer rewrites it.
const EventTransferred = "document.transferred"

// Owns is what a person owns.
type Owns struct {
	DocumentsLive       int64
	DocumentsDeleted    int64
	AutomationsEnabled  int64
	AutomationsDisabled int64
}

// Person returns someone and what they own. Management only.
func (s *Service) Person(ctx context.Context, actor domain.Actor, id uuid.UUID) (User, Owns, error) {
	if err := requireManagement(actor, "look at a person"); err != nil {
		return User{}, Owns{}, err
	}
	row, err := s.person(ctx, id)
	if err != nil {
		return User{}, Owns{}, err
	}
	u := userFrom(row)
	groups, err := s.store.GroupsForUser(ctx, id)
	if err != nil {
		return User{}, Owns{}, fmt.Errorf("load memberships: %w", err)
	}
	for _, g := range groups {
		u.Groups = append(u.Groups, viewGroup(g, 0))
	}
	counts, err := s.store.OwnedCounts(ctx, id)
	if err != nil {
		return User{}, Owns{}, fmt.Errorf("count what they own: %w", err)
	}
	return u, Owns{
		DocumentsLive: counts.DocumentsLive, DocumentsDeleted: counts.DocumentsDeleted,
		AutomationsEnabled: counts.AutomationsEnabled, AutomationsDisabled: counts.AutomationsDisabled,
	}, nil
}

// TransferOptions says what to move. Both, unless one is switched off.
type TransferOptions struct {
	Documents   bool
	Automations bool
}

// Transfer is what one transfer moved.
type Transfer struct {
	ID          uuid.UUID
	From        Person
	To          Person
	Documents   int
	Automations int
	// Connections moved with the automations (docs/adr/0025).
	Connections int
	At          time.Time
}

// Transfer moves what a deactivated person owns to someone who stays.
//
// Documents move whole, trashed ones included so the new owner can restore
// them, and nothing about them changes but the owner: not their version, not
// when they were last updated, not who they are shared with. Automations
// arrive switched off -- a script acts as its owner, and should be read by
// the person it will act as before it does -- and without what they kept:
// their run history, what they remembered between runs, the steps and
// questions they left waiting, all of which recorded what they read as
// someone else. Their connections go with
// their automations, switched off too, and keep who they are shared with, so
// switching one on again restores it for everyone it served.
func (s *Service) Transfer(ctx context.Context, actor domain.Actor, fromID uuid.UUID, toRef string, opts TransferOptions) (Transfer, error) {
	if err := requireManagement(actor, "transfer what someone owns"); err != nil {
		return Transfer{}, err
	}
	if !opts.Documents && !opts.Automations {
		return Transfer{}, domain.Invalid("nothing to transfer: choose documents, automations or both")
	}
	from, err := s.person(ctx, fromID)
	if err != nil {
		return Transfer{}, err
	}
	if from.IsActive {
		return Transfer{}, domain.Invalid(
			"%s is still active; deactivate them first: ownership moves only away from someone who has left", from.Email)
	}
	to, err := s.resolvePerson(ctx, toRef)
	if err != nil {
		return Transfer{}, err
	}
	if to.ID == from.ID {
		return Transfer{}, domain.Invalid("%s cannot receive their own documents", to.Email)
	}
	if !to.IsActive {
		return Transfer{}, domain.Invalid("%s is deactivated; transfer to someone who can sign in", to.Email)
	}

	var out Transfer
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		out, err = moveOwned(ctx, q, actor, from, to, opts)
		return err
	})
	if err != nil {
		return Transfer{}, fmt.Errorf("transfer: %w", err)
	}
	return out, nil
}

// moveOwned moves what from owns to to inside q, the transaction making the
// change, records it, and tells to. The checks are the caller's.
func moveOwned(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, from, to sqlcgen.User, opts TransferOptions) (Transfer, error) {
	out := Transfer{
		ID:   domain.NewID(),
		From: Person{ID: from.ID, Name: from.Name, Email: from.Email},
		To:   Person{ID: to.ID, Name: to.Name, Email: to.Email},
		At:   time.Now().UTC(),
	}
	eventPayload, err := json.Marshal(map[string]any{"from": from.ID, "to": to.ID, "transfer_id": out.ID})
	if err != nil {
		return Transfer{}, err
	}

	if opts.Documents {
		ids, err := q.TransferDocuments(ctx, sqlcgen.TransferDocumentsParams{FromUser: from.ID, ToUser: to.ID})
		if err != nil {
			return Transfer{}, err
		}
		for _, id := range ids {
			if err := q.RecordOwnerChange(ctx, sqlcgen.RecordOwnerChangeParams{
				ID: domain.NewID(), DocumentID: id, FromUser: &from.ID, ToUser: &to.ID, TransferID: out.ID,
			}); err != nil {
				return Transfer{}, err
			}
			if _, err := q.AppendEvent(ctx, sqlcgen.AppendEventParams{
				ID: domain.NewID(), EventType: EventTransferred, SubjectType: "document",
				DocumentID: &id, ActorID: &actor.ID, Payload: eventPayload,
			}); err != nil {
				return Transfer{}, err
			}
		}
		out.Documents = len(ids)
	}
	if opts.Automations {
		ids, err := q.TransferAutomations(ctx, sqlcgen.TransferAutomationsParams{FromUser: from.ID, ToUser: to.ID})
		if err != nil {
			return Transfer{}, err
		}
		// What they kept stays behind: runs, remembered state, waiting steps
		// and sends were written while the script acted as the person who
		// left, and can quote documents only that person could read.
		if len(ids) > 0 {
			if _, err := q.ForgetAutomationsPast(ctx, ids); err != nil {
				return Transfer{}, err
			}
		}
		out.Automations = len(ids)
		if out.Connections, err = moveConnections(ctx, q, from.ID, to.ID); err != nil {
			return Transfer{}, err
		}
	}

	if out.Documents+out.Automations+out.Connections > 0 {
		payload, err := json.Marshal(map[string]any{
			"from":        map[string]any{"id": from.ID, "email": from.Email, "name": from.Name},
			"documents":   out.Documents,
			"automations": out.Automations,
			"connections": out.Connections,
			"by":          "management",
		})
		if err != nil {
			return Transfer{}, err
		}
		if _, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: to.ID, Type: NotifyTransferred,
			SubjectType: "transfer", SubjectID: &out.ID, Payload: payload,
		}); err != nil {
			return Transfer{}, err
		}
	}
	return out, audit.Record(ctx, q, actor, audit.Entry{
		Action: "user.transfer", User: &from.ID,
		Details: map[string]any{
			"transfer_id": out.ID, "to": to.ID, "to_email": to.Email,
			"documents": out.Documents, "automations": out.Automations, "connections": out.Connections,
		},
	})
}

// moveConnections gives from's connections to to, switched off, each under a
// name free among to's own: "ads" becomes "ads-2" beside an "ads" of theirs.
func moveConnections(ctx context.Context, q *sqlcgen.Queries, from, to uuid.UUID) (int, error) {
	rows, err := q.ConnectionsOwnedBy(ctx, &from)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	names, err := q.OwnConnectionNames(ctx, &to)
	if err != nil {
		return 0, err
	}
	taken := make(map[string]bool, len(names)+len(rows))
	for _, n := range names {
		taken[n] = true
	}
	for _, r := range rows {
		name := r.Name
		for i := 2; taken[name]; i++ {
			suffix := fmt.Sprintf("-%d", i)
			name = strings.TrimRight(r.Name[:min(len(r.Name), 63-len(suffix))], "-") + suffix
		}
		taken[name] = true
		if err := q.MoveConnection(ctx, sqlcgen.MoveConnectionParams{ID: r.ID, OwnerID: &to, Name: name}); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}
