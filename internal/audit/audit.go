// Package audit records what management did: who was added, which group
// changed, which token was issued. Append-only, and never content -- an
// action, through what, and to whom.
//
// Management cannot read the knowledge base, but it can change who may: add a
// person, reset a password, move a group's membership. Those are the paths by
// which content could still be reached, so each one leaves a row here, written
// in the same transaction as the change it describes.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/reqid"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Entry is one thing management did.
type Entry struct {
	// Action is a dotted verb: "user.create", "group.member_add".
	Action string
	// The targets, when there are any. Never more than ids: a document is
	// named by id alone, because its title and address are content.
	User     *uuid.UUID
	Group    *uuid.UUID
	Document *uuid.UUID
	// Details is anything else worth keeping, such as the email a person was
	// created with or a token's name. Never content.
	Details map[string]any
}

// Record writes an entry through q, which should be the transaction making the
// change, so a change and its record commit together or not at all.
func Record(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, e Entry) error {
	via := "cli"
	var tokenID *uuid.UUID
	if actor.Via == domain.AuthToken {
		via = "token"
		if actor.TokenID != uuid.Nil {
			id := actor.TokenID
			tokenID = &id
		}
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	// A person changing where data may go, as with a connection of their own
	// (docs/adr/0025), is recorded here too, by who they are.
	if !actor.IsManagement() {
		via = "person"
		details["by"] = actor.ID
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("audit details: %w", err)
	}
	var requestID *string
	if id := reqid.From(ctx); id != "" {
		requestID = &id
	}
	if err := q.RecordManagementAudit(ctx, sqlcgen.RecordManagementAuditParams{
		ID: domain.NewID(), Action: e.Action, Via: via, TokenID: tokenID,
		TargetUserID: e.User, TargetGroupID: e.Group, TargetDocumentID: e.Document,
		Details: raw, RequestID: requestID,
	}); err != nil {
		return fmt.Errorf("record %s: %w", e.Action, err)
	}
	return nil
}

// Row is a recorded entry.
type Row struct {
	ID        uuid.UUID
	Action    string
	Via       string
	TokenID   *uuid.UUID
	User      *uuid.UUID
	Group     *uuid.UUID
	Document  *uuid.UUID
	Details   map[string]any
	RequestID string
	At        time.Time
}

// Filter narrows a listing.
type Filter struct {
	User     *uuid.UUID
	Document *uuid.UUID
	Action   string
	// Before pages backwards: the At of the last row already seen.
	Before *time.Time
	Limit  int32
}

// Log reads the record back.
type Log struct {
	store *store.Store
}

func New(st *store.Store) *Log { return &Log{store: st} }

// List returns entries newest first. Management only: it is management's own
// record, and a person's view of what was done to them is a separate question.
func (l *Log) List(ctx context.Context, actor domain.Actor, f Filter) ([]Row, error) {
	if !actor.IsManagement() {
		return nil, domain.Denied("read the management audit",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	var action *string
	if f.Action != "" {
		action = &f.Action
	}
	rows, err := l.store.ListManagementAudit(ctx, sqlcgen.ListManagementAuditParams{
		TargetUserID: f.User, TargetDocumentID: f.Document, Action: action,
		Before: f.Before, RowLimit: f.Limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list management audit: %w", err)
	}
	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		row := Row{
			ID: r.ID, Action: r.Action, Via: r.Via, TokenID: r.TokenID,
			User: r.TargetUserID, Group: r.TargetGroupID, Document: r.TargetDocumentID,
			At: r.CreatedAt,
		}
		_ = json.Unmarshal(r.Details, &row.Details)
		if r.RequestID != nil {
			row.RequestID = *r.RequestID
		}
		out = append(out, row)
	}
	return out, nil
}
