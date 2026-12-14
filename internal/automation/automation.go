// Package automation runs user-authored scripts against knowledge-base events
// and schedules.
//
// The shape is propose-then-validate: a script runs in a sandbox with no
// ambient capability, returns a list of actions it would like performed, and
// the host then checks every one against its *owner's* permissions before
// applying the survivors in a single transaction.
//
// That ordering is the whole safety argument. A script cannot exceed its
// author no matter what it contains, because it never performs anything -- it
// asks, and the asking is evaluated by code the script cannot reach.
package automation

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	// Embed the IANA timezone database here rather than only in the binary's
	// main package. A scheduled automation carries a timezone ('0 9 * * 1' in
	// Asia/Tbilisi), and without this it resolves only on hosts that happen
	// to ship zoneinfo -- which a scratch or distroless image does not, and a
	// test binary does not either. The failure is a schedule that silently
	// never fires, so the dependency belongs with the code that needs it.
	_ "time/tzdata"

	"github.com/adhocore/gronx"
	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/sandbox"
)

// Kind is how an automation is triggered.
type Kind string

const (
	KindEvent    Kind = "event"
	KindSchedule Kind = "schedule"
	// KindIncoming listens to an incoming connection, and runs when another
	// app sends to its address (docs/adr/0027).
	KindIncoming Kind = "incoming"
)

// Status is how a run ended.
type Status string

const (
	StatusOK Status = "ok"
	// StatusFailed covers a script that threw or a host error.
	StatusFailed Status = "failed"
	// StatusTimeout means the wall clock ran out; nothing was applied.
	StatusTimeout Status = "timeout"
	// StatusRejected means a budget was exceeded, so the whole run was
	// discarded rather than partly applied.
	StatusRejected Status = "rejected"
)

// TriggerEvents are the event types an automation may subscribe to.
//
// A closed list rather than "whatever is in the outbox": an automation
// referencing an event CoDNA does not emit would never fire and never say why,
// and the failure would look identical to a script bug.
var TriggerEvents = []string{
	"document.created", "document.updated", "document.moved",
	"document.deleted", "document.restored",
	"access.granted", "access.revoked",
	"link.became_stale", "link.became_broken",
	// docs/adr/0048: someone commented on a page.
	"comment.created",
	// docs/adr/0056: a wiki page's check changed: checked, marked outdated,
	// a mark taken off, or the check ran out.
	"document.checked",
	// docs/adr/0057: an AI tool said whether a page it used helped.
	"document.feedback",
	// docs/adr/0058: an AI tool could not find something, and said where
	// it belongs. Heard by automations whose owner can read that folder.
	"gap.reported",
	// docs/adr/0045: a question was put, or is coming due. Heard by the
	// automations whose owner may see it, to send its notice.
	"question.put", "question.reminder",
	// docs/adr/0055: what a page keeps changed, such as a dashboard's
	// request after a click.
	"state.changed",
	// docs/adr/0070: one of its owner's chat sub-sessions ended, or a
	// session an AI tool started; the run hears its report.
	"session.ended",
}

// Scope is the cheap pre-filter applied in SQL before a sandbox is started.
//
// It is an optimisation, not a permission boundary: a script still sees only
// what its owner can see. Its job is to keep an automation scoped to one tag
// from starting a runtime for every document in the company.
//
// Every field given must match. PathPrefix is a folder and every folder
// beneath it ("se" matches se and se/proposals, never se-old); Tags must all
// be on the document; Document is one page (docs/adr/0055), kept by its id so
// that a page moved stays in scope. Given as an address, the Service finds it
// as the owner and keeps its id.
type Scope struct {
	Space      string   `json:"space,omitempty"`
	PathPrefix string   `json:"pathPrefix,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Document   string   `json:"document,omitempty"`
}

// Automation is a registered script and how it fires.
type Automation struct {
	ID          uuid.UUID
	Name        string
	Description string
	Kind        Kind
	Enabled     bool
	Triggers    []string
	Scope       Scope
	Schedule    string
	Timezone    string
	NextRunAt   *time.Time
	LastRunAt   *time.Time
	Script      string
	OwnerID     uuid.UUID
	OwnerEmail  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// DisabledReason is why CoDNA switched it off, and DisabledAt when: set
	// only while it stays off after failing, cleared when it is switched on.
	DisabledReason string
	DisabledAt     *time.Time
	// Model is the model its actions.ask goes to, as provider/model; empty
	// is the instance's default (docs/adr/0026).
	Model string
	// State is what it keeps between runs (docs/adr/0029): a JSON object,
	// given to each run and changed by its actions.
	State json.RawMessage
	// Waiting is how many later steps wait (docs/adr/0031); Get fills it.
	Waiting int
	// ConnectionID is the incoming connection an incoming automation listens
	// to, and From how its owner names it; nil once the connection was
	// removed, and From empty once its owner may no longer use it.
	ConnectionID *uuid.UUID
	From         string
	// LatestReport is the last page its model wrote, where that page is
	// now; nil for one that asks no model, or has had no answer yet. Get and
	// List fill it.
	LatestReport *Report
}

// Report is a page an automation's model wrote (docs/adr/0026).
type Report struct {
	DocumentID uuid.UUID
	Address    string
	Title      string
	At         *time.Time
}

// Run is a recorded execution.
type Run struct {
	ID           uuid.UUID
	AutomationID uuid.UUID
	Status       Status
	DurationMS   int32
	LimitHit     string
	Actions      []AppliedAction
	Reads        int32
	Logs         string
	Error        string
	// Inputs is what the run's reads of sources answered (docs/adr/0025),
	// each cut short, as a JSON list; null when it read none, or once it is
	// more than 30 days old.
	Inputs json.RawMessage
	// State is the state the run was given (docs/adr/0029), kept 30 days.
	State     json.RawMessage
	CreatedAt time.Time
}

// AppliedAction is one proposed action and what became of it.
//
// Rejections are recorded with their reason, so a script that has been quietly
// failing against its owner's permissions for three weeks is discoverable
// rather than merely ineffective.
type AppliedAction struct {
	sandbox.Action
	Applied bool   `json:"applied"`
	Reason  string `json:"reason,omitempty"`
	// WouldApply is a dry run's answer: the action passed every check and
	// would have been applied. Never set on a recorded run.
	WouldApply bool `json:"would_apply,omitempty"`
	// Unchanged says the action's effect already holds -- a share with
	// someone who has that access, a tag already there -- so it changes
	// nothing. Reason says how. Not a refusal.
	Unchanged bool `json:"unchanged,omitempty"`
	// Delivery is how a post went, once applied: queued until the outbox
	// carries it out, then delivered or failed (docs/adr/0023).
	Delivery *Delivery `json:"delivery,omitempty"`
	// Answer is a preview's: what the model wrote for an ask, which nothing
	// writes, or why it wrote nothing (docs/adr/0026). Never set on a
	// recorded run.
	Answer *model.Answer `json:"answer,omitempty"`
}

// Delivery is what became of a post.
type Delivery struct {
	Status     string     `json:"status"`
	Attempts   int32      `json:"attempts,omitempty"`
	Error      string     `json:"error,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// Link is where a post that landed led, when its destination said: the
	// session a Claude routine started.
	Link string `json:"link,omitempty"`
	// Page is where an ask's answer was written, once it was ("delivered"),
	// and CostMicros what the ask cost, in millionths of a dollar, at the
	// model's list price (docs/adr/0026).
	Page       string `json:"page,omitempty"`
	CostMicros int64  `json:"cost_micros,omitempty"`
	// A call's (docs/adr/0028): what the API answered, its start, cleared
	// after 30 days, and how long it took.
	AnswerStatus int32  `json:"answer_status,omitempty"`
	Answer       string `json:"answer,omitempty"`
	TookMS       int32  `json:"took_ms,omitempty"`
	// NextRun is the run a call's answer started (docs/adr/0030), and
	// NextNote why none did.
	NextRun  *uuid.UUID `json:"next_run,omitempty"`
	NextNote string     `json:"next_note,omitempty"`
	// Links are the media links a call carried (docs/adr/0055), each made
	// as the call was, with its uses. Bytes is how much an import brought,
	// into Page.
	Links []LinkMade `json:"links,omitempty"`
	Bytes int64      `json:"bytes,omitempty"`
}

// LinkMade is one media link a call carried: to which page's recording, until
// when, and how it was used.
type LinkMade struct {
	Page    string     `json:"page"`
	Made    time.Time  `json:"made"`
	Expires time.Time  `json:"expires"`
	Uses    int32      `json:"uses"`
	Latest  []LinkUsed `json:"latest,omitempty"`
}

// LinkUsed is one use of a media link: when, the range asked for, how it was
// answered and from what address.
type LinkUsed struct {
	At      time.Time `json:"at"`
	Range   string    `json:"range,omitempty"`
	Status  int       `json:"status"`
	Address string    `json:"address,omitempty"`
}

// refused says the action was turned down: not applied, and not because its
// effect already held.
func (a AppliedAction) refused() bool { return !a.Applied && !a.Unchanged }

// Failed says the run did not do what its script was written to do: it went
// wrong, or it proposed something and CoDNA refused all of it. A script whose
// owner may not make the shares it asks for ends "ok" every time, and changes
// nothing, for as long as nobody looks.
func (r Run) Failed() bool {
	if r.Status != StatusOK {
		return true
	}
	if len(r.Actions) == 0 {
		return false
	}
	for _, a := range r.Actions {
		if !a.refused() {
			return false
		}
	}
	return true
}

// Input describes an automation as a user supplies it.
type Input struct {
	Name        string
	Description string
	Kind        Kind
	Enabled     bool
	Triggers    []string
	Scope       Scope
	Schedule    string
	Timezone    string
	Script      string
	// Model is what its asks go to; empty is the instance's default.
	Model string
	// From names the incoming connection an incoming automation listens to,
	// as its owner names it; the Service finds it, and keeps ConnectionID.
	From         string
	ConnectionID *uuid.UUID
}

// Validate checks an automation before it is stored.
//
// Registration is the only place these can be caught and explained. A bad cron
// expression discovered at run time is a script that silently never fires.
func (in *Input) Validate() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Schedule = strings.TrimSpace(in.Schedule)
	in.Timezone = strings.TrimSpace(in.Timezone)
	in.Model = strings.ToLower(strings.TrimSpace(in.Model))
	in.From = strings.TrimSpace(in.From)
	if in.Model != "" && !model.Valid(in.Model) {
		return domain.Invalid("%q is not a model: write it provider/model, such as %s", in.Model, model.DefaultModel)
	}

	if in.Name == "" {
		return domain.Invalid("an automation needs a name")
	}
	if len(in.Name) > 200 {
		return domain.Invalid("that name is too long")
	}
	if strings.TrimSpace(in.Script) == "" {
		return domain.Invalid("an automation needs a script")
	}
	if len(in.Script) > sandbox.MaxScriptBytes {
		return domain.Invalid(
			"that script is %d KB; the limit is %d KB. A script nobody can read is one nobody can check.",
			len(in.Script)>>10, sandbox.MaxScriptBytes>>10)
	}

	switch in.Kind {
	case KindEvent:
		if len(in.Triggers) == 0 {
			return domain.Invalid("an event automation needs at least one trigger")
		}
		for _, t := range in.Triggers {
			if !validTrigger(t) {
				return domain.Invalid("unknown trigger %q (known: %s)", t, strings.Join(TriggerEvents, ", "))
			}
		}
		if in.Schedule != "" {
			return domain.Invalid("an event automation cannot also have a schedule")
		}
	case KindSchedule:
		if in.Schedule == "" {
			return domain.Invalid("a scheduled automation needs a cron expression, for example '0 9 * * 1'")
		}
		if !gronx.IsValid(in.Schedule) {
			return domain.Invalid("%q is not a valid cron expression", in.Schedule)
		}
		if in.Timezone == "" {
			in.Timezone = "UTC"
		}
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			return domain.Invalid("unknown timezone %q", in.Timezone)
		}
		in.Triggers = nil
	case KindIncoming:
		if in.Schedule != "" || len(in.Triggers) > 0 {
			return domain.Invalid("an incoming automation runs when its connection is sent a request: give it from, and no triggers or schedule")
		}
		in.Triggers, in.Scope = nil, Scope{}
	default:
		return domain.Invalid("kind must be %q, %q or %q", KindEvent, KindSchedule, KindIncoming)
	}
	if in.Kind != KindIncoming && in.From != "" {
		return domain.Invalid("from names the incoming connection an incoming automation listens to; this one runs on events or a schedule")
	}

	if in.Scope.Space != "" && !domain.Space(in.Scope.Space).Valid() {
		return domain.Invalid("unknown space %q in scope", in.Scope.Space)
	}
	// Written the way a folder is written everywhere else, so "/se/" and
	// "SE" scope the folder its documents are in.
	in.Scope.PathPrefix = domain.NormalizePath(in.Scope.PathPrefix)
	in.Scope.Document = strings.TrimSpace(in.Scope.Document)
	if in.Scope.Document != "" && in.Kind != KindEvent {
		return domain.Invalid("a scope of one page is for an event automation: it runs when something happens to that page")
	}
	return nil
}

func validTrigger(t string) bool {
	for _, known := range TriggerEvents {
		if known == t {
			return true
		}
	}
	return false
}

// NextRun computes when a scheduled automation should fire after `after`.
func NextRun(schedule, timezone string, after time.Time) (time.Time, error) {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.Time{}, domain.Invalid("unknown timezone %q", timezone)
	}
	next, err := gronx.NextTickAfter(schedule, after.In(loc), false)
	if err != nil {
		return time.Time{}, domain.Invalid("cannot schedule %q: %v", schedule, err)
	}
	return next.UTC(), nil
}

// Window is the period a scheduled tick at `at` stands for: from when the
// tick before it was due until when it was due. A run on time is at its due
// time; one run by hand stands for the latest tick due by then. A script that
// reports on what happened in [previous, due) covers each period once, in the
// automation's own time zone, whatever the schedule skips.
func Window(schedule, timezone string, at time.Time) (due, previous time.Time, ok bool) {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	due, err = gronx.PrevTickBefore(schedule, at.In(loc), true)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	previous, err = gronx.PrevTickBefore(schedule, due, false)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	return due.UTC(), previous.UTC(), true
}

func encodeScope(s Scope) ([]byte, error) {
	encoded, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("encode scope: %w", err)
	}
	return encoded, nil
}
