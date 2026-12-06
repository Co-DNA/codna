package outbox

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Event is what a consumer receives.
//
// Deliberately not the sqlc row type: consumers are the widest part of this
// package's surface, and they should not have to change because a query was
// rewritten. The CTE added to ClaimEvents to fix batch ordering changed the
// generated type, which is exactly the churn this avoids.
type Event struct {
	ID          uuid.UUID
	Type        string
	SubjectType string
	SubjectID   *uuid.UUID
	DocumentID  *uuid.UUID
	ActorID     *uuid.UUID
	RevisionID  *uuid.UUID
	Payload     json.RawMessage
	Attempts    int32
	CreatedAt   time.Time

	// handled names the consumers that already succeeded on an earlier
	// attempt; a retry skips them.
	handled []string
}

func eventFrom(row sqlcgen.ClaimEventsRow) Event {
	return Event{
		ID:          row.ID,
		Type:        row.EventType,
		SubjectType: row.SubjectType,
		SubjectID:   row.SubjectID,
		DocumentID:  row.DocumentID,
		ActorID:     row.ActorID,
		RevisionID:  row.RevisionID,
		Payload:     row.Payload,
		Attempts:    row.Attempts,
		CreatedAt:   row.CreatedAt,
		handled:     row.HandledBy,
	}
}
