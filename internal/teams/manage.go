package teams

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// What management sees and does from the command line (codna teams). None of
// it reads Microsoft Graph: it works on what the importer kept.

// Organiser is someone whose meetings are fetched, and how it is going.
type Organiser struct {
	Email      string         `json:"email"`
	Listed     bool           `json:"listed"`
	Via        string         `json:"via,omitempty"`    // the listed domain they came from
	Tenant     string         `json:"tenant,omitempty"` // the Microsoft tenant they were found in
	LastPolled *time.Time     `json:"last_polled_at,omitempty"`
	LastError  string         `json:"last_error,omitempty"`
	Counts     map[string]int `json:"counts"`
}

// Organisers is everyone listed now or before, by email, with how many of
// their recordings are in each status. A listed @domain counts each person
// with an account there as listed.
func Organisers(ctx context.Context, st *store.Store, listed []string) ([]Organiser, error) {
	people, via, err := Resolve(ctx, st, listed)
	if err != nil {
		return nil, err
	}
	rows, err := st.ListTeamsOrganisers(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := st.CountTeamsRecordings(ctx)
	if err != nil {
		return nil, err
	}
	byUser := map[string]map[string]int{}
	for _, c := range counts {
		if byUser[c.MsUserID] == nil {
			byUser[c.MsUserID] = map[string]int{}
		}
		byUser[c.MsUserID][c.Status] = int(c.N)
	}
	// Filed, but not yet shared with the people invited (docs/adr/0066).
	shares, err := st.CountTeamsShares(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range shares {
		if byUser[c.MsUserID] == nil {
			byUser[c.MsUserID] = map[string]int{}
		}
		what := "not yet shared"
		if c.ShareStatus == "failed" {
			what = "not shared"
		}
		byUser[c.MsUserID][what] = int(c.N)
	}
	want := map[string]bool{}
	for _, e := range people {
		want[e] = true
	}
	var out []Organiser
	for _, r := range rows {
		o := Organiser{Email: r.Email, Listed: want[r.Email], Via: via[r.Email], LastPolled: r.LastPolledAt, Counts: byUser[r.MsUserID]}
		if r.TenantID != nil {
			o.Tenant = *r.TenantID
		}
		if o.Counts == nil {
			o.Counts = map[string]int{}
		}
		if r.LastError != nil {
			o.LastError = *r.LastError
		}
		delete(want, r.Email)
		out = append(out, o)
	}
	// Listed, but not yet found at Microsoft: the next run looks.
	for _, e := range people {
		if want[e] {
			out = append(out, Organiser{Email: e, Listed: true, Via: via[e], Counts: map[string]int{}})
		}
	}
	return out, nil
}

// List is the recordings kept, newest first: those not filed, or all.
func List(ctx context.Context, st *store.Store, all bool, limit int) ([]Fetched, error) {
	rows, err := st.ListTeamsRecordings(ctx, sqlcgen.ListTeamsRecordingsParams{AllRows: all, MaxRows: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Fetched, 0, len(rows))
	for _, r := range rows {
		out = append(out, fetched(sqlcgen.TeamsRecording{GraphID: r.GraphID, MsUserID: r.MsUserID,
			MeetingID: r.MeetingID, ContentUrl: r.ContentUrl, Subject: r.Subject, RecordedAt: r.RecordedAt,
			EndedAt: r.EndedAt, Status: r.Status, UserID: r.UserID, RecordingID: r.RecordingID,
			Attempts: r.Attempts, LastError: r.LastError, NextTryAt: r.NextTryAt,
			ShareStatus: r.ShareStatus, ShareAttempts: r.ShareAttempts, ShareError: r.ShareError, SharedWith: r.SharedWith}, r.OrganiserEmail))
	}
	return out, nil
}

// ShortID is what a list shows for a recording and what a person types back:
// the first 10 hex characters of the Graph ID's SHA-256. The Graph ID itself
// won't do, since recordings of one meeting share its first hundred or so
// characters.
func ShortID(graphID string) string {
	sum := sha256.Sum256([]byte(graphID))
	return hex.EncodeToString(sum[:])[:10]
}

// Find is the one recording with this short ID, or whose Graph ID starts with
// prefix.
func Find(ctx context.Context, st *store.Store, prefix string) (Fetched, error) {
	if len(prefix) < 6 {
		return Fetched{}, domain.Invalid("give the recording's ID as codna teams list shows it")
	}
	ids, err := st.FindTeamsRecordings(ctx, prefix)
	if err != nil {
		return Fetched{}, err
	}
	switch len(ids) {
	case 0:
		return Fetched{}, fmt.Errorf("no Teams recording's ID starts %s: %w", prefix, domain.ErrNotFound)
	case 1:
	default:
		return Fetched{}, domain.Invalid("more than one recording's ID starts %s: give more of it", prefix)
	}
	r, err := st.GetTeamsRecording(ctx, ids[0])
	if err != nil {
		return Fetched{}, err
	}
	return fetched(sqlcgen.TeamsRecording{GraphID: r.GraphID, MsUserID: r.MsUserID, MeetingID: r.MeetingID,
		ContentUrl: r.ContentUrl, Subject: r.Subject, RecordedAt: r.RecordedAt, EndedAt: r.EndedAt,
		Status: r.Status, UserID: r.UserID, RecordingID: r.RecordingID, Attempts: r.Attempts,
		LastError: r.LastError, NextTryAt: r.NextTryAt,
		ShareStatus: r.ShareStatus, ShareAttempts: r.ShareAttempts, ShareError: r.ShareError, SharedWith: r.SharedWith}, r.OrganiserEmail), nil
}

// Assign gives a recording that is not filed to a person, who gets it at the
// next run as if they had organised the meeting.
func Assign(ctx context.Context, st *store.Store, actor domain.Actor, prefix string, to uuid.UUID) (Fetched, error) {
	f, err := Find(ctx, st, prefix)
	if err != nil {
		return f, err
	}
	if err := notSettled(f); err != nil {
		return f, err
	}
	u, err := st.GetUser(ctx, to)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!u.IsActive || u.Kind != "person")) {
		return f, domain.Invalid("a recording can only be given to an active person")
	}
	if err != nil {
		return f, err
	}
	if err := st.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.AssignTeamsRecording(ctx, sqlcgen.AssignTeamsRecordingParams{GraphID: f.GraphID, UserID: &to}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "teams.recording_assign", User: &to,
			Details: map[string]any{"graph_id": f.GraphID, "organiser": f.Organiser}})
	}); err != nil {
		return f, err
	}
	return Find(ctx, st, f.GraphID)
}

// Share asks for a filed recording to be shared, to read, with the people
// invited to its meeting who have an account here (docs/adr/0066): done at
// the next run, in its owner's name, and the owner is told. It is how a
// recording filed before the instance shared them is shared, and how one
// whose sharing was given up on is tried again.
func Share(ctx context.Context, st *store.Store, actor domain.Actor, prefix string) (Fetched, error) {
	f, err := Find(ctx, st, prefix)
	if err != nil {
		return f, err
	}
	if f.Status != StatusFiled {
		return f, domain.Invalid("this recording is %s: only a filed recording can be shared", f.Status)
	}
	if err := st.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.ShareTeamsRecording(ctx, f.GraphID)
		if err != nil {
			return err
		}
		if n == 0 {
			return domain.Invalid("this recording is no longer filed")
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "teams.recording_share", User: f.UserID,
			Details: map[string]any{"graph_id": f.GraphID, "organiser": f.Organiser}})
	}); err != nil {
		return f, err
	}
	return Find(ctx, st, f.GraphID)
}

// Retry tries a failed or unmatched recording again at the next run.
func Retry(ctx context.Context, st *store.Store, actor domain.Actor, prefix string) (Fetched, error) {
	f, err := Find(ctx, st, prefix)
	if err != nil {
		return f, err
	}
	if f.Status != StatusFailed && f.Status != StatusUnmatched {
		return f, domain.Invalid("only a failed or unmatched recording is tried again; this one is %s", f.Status)
	}
	if err := st.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.RetryTeamsRecording(ctx, f.GraphID); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "teams.recording_retry",
			Details: map[string]any{"graph_id": f.GraphID, "organiser": f.Organiser}})
	}); err != nil {
		return f, err
	}
	return Find(ctx, st, f.GraphID)
}

// Discard throws a recording that is not filed away: it is never filed. The
// recording stays in Teams.
func Discard(ctx context.Context, st *store.Store, actor domain.Actor, prefix string) (Fetched, error) {
	f, err := Find(ctx, st, prefix)
	if err != nil {
		return f, err
	}
	if err := notSettled(f); err != nil {
		return f, err
	}
	if err := st.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.DiscardTeamsRecording(ctx, f.GraphID); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "teams.recording_discard",
			Details: map[string]any{"graph_id": f.GraphID, "organiser": f.Organiser}})
	}); err != nil {
		return f, err
	}
	return Find(ctx, st, f.GraphID)
}

func notSettled(f Fetched) error {
	if f.Status == StatusFiled || f.Status == StatusDiscarded {
		return domain.Invalid("this recording is %s already", f.Status)
	}
	return nil
}
