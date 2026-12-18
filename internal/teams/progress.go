package teams

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Watcher says how fetching Teams recordings is going, as one person may see
// it on Home (docs/adr/0041, "People see how it is going"). Between the end
// of a meeting and its page there is a wait nobody here controls: Microsoft
// lists a recording some minutes after the meeting ends, and CoDNA asks
// every few minutes. Without this, the wait looks the same as a fetch that
// has stopped.
type Watcher struct {
	store *store.Store
	every time.Duration
}

// NewWatcher reads how fetching goes, for an instance that fetches every
// interval.
func NewWatcher(st *store.Store, every time.Duration) *Watcher {
	return &Watcher{store: st, every: every}
}

// Progress is what one person is told.
type Progress struct {
	// Every is how often CoDNA asks Microsoft, in seconds.
	Every int `json:"every_seconds"`
	// LastAsked is when CoDNA last asked Microsoft about anyone's meetings;
	// nil before the first time.
	LastAsked *time.Time `json:"last_asked_at"`
	// Unanswered is when Microsoft last failed to answer about the meetings
	// this person organised, if it did the last time it was asked: a
	// timeout or a server error, not a refusal. Nil otherwise.
	Unanswered *time.Time `json:"unanswered_at"`
	// OnTheWay are this person's recent recordings that are not filed yet.
	OnTheWay []OnTheWay `json:"on_the_way"`
}

// OnTheWay is one recording of a meeting the person organised, listed by
// Microsoft and not yet a page.
type OnTheWay struct {
	Title      string     `json:"title"`
	RecordedAt *time.Time `json:"recorded_at"`
	// State is fetching (being fetched now), waiting (Microsoft has not given
	// it yet, and CoDNA tries again at NextTryAt) or failed (given up on:
	// management can try it again).
	State     string     `json:"state"`
	NextTryAt *time.Time `json:"next_try_at,omitempty"`
}

// The states an OnTheWay is in.
const (
	OnTheWayFetching = "fetching"
	OnTheWayWaiting  = "waiting"
	OnTheWayFailed   = "failed"
)

// For is how it goes for one person. Agents and management are told nothing
// of their own: they organise no meetings.
func (w *Watcher) For(ctx context.Context, actor domain.Actor) (Progress, error) {
	p := Progress{Every: int(w.every / time.Second), OnTheWay: []OnTheWay{}}
	person := !actor.IsAgent() && !actor.IsManagement() && actor.Email != ""
	rows, err := w.store.ListTeamsOrganisers(ctx)
	if err != nil {
		return p, fmt.Errorf("list organisers: %w", err)
	}
	for _, r := range rows {
		if r.LastPolledAt != nil && (p.LastAsked == nil || r.LastPolledAt.After(*p.LastAsked)) {
			at := *r.LastPolledAt
			p.LastAsked = &at
		}
		if person && strings.EqualFold(r.Email, actor.Email) &&
			r.LastError != nil && unanswered(*r.LastError) && r.LastPolledAt != nil {
			at := *r.LastPolledAt
			p.Unanswered = &at
		}
	}
	if !person {
		return p, nil
	}
	id := actor.ID
	waiting, err := w.store.TeamsRecordingsOnTheWay(ctx, sqlcgen.TeamsRecordingsOnTheWayParams{UserID: &id, Email: actor.Email})
	if err != nil {
		return p, fmt.Errorf("list recordings on their way: %w", err)
	}
	for _, r := range waiting {
		o := OnTheWay{RecordedAt: r.RecordedAt, State: OnTheWayFetching}
		subject := ""
		if r.Subject != nil {
			subject = *r.Subject
		}
		o.Title = Title(subject, r.RecordedAt)
		switch {
		case r.Status == StatusFailed:
			o.State = OnTheWayFailed
		case r.Attempts > 0:
			// Tried and not given yet: Microsoft answered with an error, or
			// the download broke off.
			o.State = OnTheWayWaiting
			at := r.NextTryAt
			o.NextTryAt = &at
		}
		p.OnTheWay = append(p.OnTheWay, o)
	}
	return p, nil
}

// unansweredError matches what an organiser's list keeps when Microsoft did
// not answer: GraphError's words for a server error, or a timeout on the way.
var unansweredError = regexp.MustCompile(`^Microsoft answered 5\d\d\b|deadline exceeded|Timeout exceeded|i/o timeout`)

// unanswered says whether a list's kept trouble is Microsoft not answering,
// rather than refusing: what a person can be told to wait out.
func unanswered(lastError string) bool { return unansweredError.MatchString(lastError) }
