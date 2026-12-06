package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Running an automation by hand, outside its trigger. Automations fire only on
// events from the moment they are enabled, so a script written to share a
// folder shared nothing that was already in it, and the only way to try one
// was to make a page for it to fire on. A manual run covers both: on one
// document or on everything already in its scope, and as a dry run that
// reports what it would do and changes nothing.

// ManualRun says what to run an automation on.
type ManualRun struct {
	// Document runs it once, on that document, as if its trigger had fired
	// for it.
	Document string
	// Documents runs it once on each of these: the pages a dry run said it
	// would change, run for real.
	Documents []string
	// AllInScope runs it once for every existing document its scope matches
	// that its owner can see, a page at a time.
	AllInScope bool
	// Event is the trigger the script is told fired. It must be one the
	// automation listens for; the first of them by default.
	Event string
	// DryRun runs the script and checks what it proposes, applying nothing
	// and recording nothing.
	DryRun bool
	// At runs a scheduled automation's tick as of that time, which must
	// have passed: what it did, or would have done, then. Zero is now.
	At time.Time
	// Preview goes further than a dry run (docs/adr/0026): it reads the
	// automation's sources and makes its asks for real, and answers with what
	// the model wrote. It applies, writes and records nothing but the asks,
	// which draw on the budget. Once: on one document, or as one tick.
	Preview bool
	// Request runs an incoming automation on this body, as JSON, as if its
	// app had sent it (docs/adr/0027). Without it, an incoming automation is
	// run on the latest request its connection took, else on the
	// connection's example.
	Request json.RawMessage
	// Answer runs it as the next step of a call (docs/adr/0030): a call's
	// answer as JSON, { status, data | text | error }, with Then, what the
	// call would have asked to be handed back.
	Answer json.RawMessage
	Then   json.RawMessage
	// Later runs it as a later step come due now (docs/adr/0031), handed
	// Then.
	Later bool
	// Question runs it on that question (docs/adr/0045), by id, as a
	// question.put or question.reminder run would hear of it: one its owner
	// may see, waiting or not.
	Question string
	Limit    int
	Offset   int
}

// ManualOutcome is one run of a manual run.
type ManualOutcome struct {
	Document *document.Document
	Status   Status
	Actions  []AppliedAction
	Logs     string
	Error    string
	// Reads is what the script's inputs would read: in a dry run nothing is
	// read, and each says which source it would be (docs/adr/0025). In a
	// preview, what each read answered.
	Reads json.RawMessage
}

// ManualResult is what a manual run did, or in a dry run would do.
type ManualResult struct {
	Event    string
	Outcomes []ManualOutcome
	// More says the scope holds more documents than this page ran on;
	// NextOffset is where the next page starts.
	More       bool
	NextOffset int
}

// ManualPageLimit is the most documents one manual run goes through.
const ManualPageLimit = 200

// RunNow runs an automation by hand. The caller has already checked that the
// actor owns it; it runs as its owner, like any run, and a disabled
// automation runs too -- a dry run before enabling one is the point.
func (r *Runner) RunNow(ctx context.Context, a Automation, in ManualRun) (ManualResult, error) {
	owner, err := r.auth.ActorByID(ctx, a.OwnerID)
	if err != nil {
		return ManualResult{}, fmt.Errorf("resolve automation owner: %w", err)
	}

	event, err := manualEvent(a, in)
	if err != nil {
		return ManualResult{}, err
	}
	result := ManualResult{Event: event}

	given := 0
	for _, g := range []bool{in.Document != "", len(in.Documents) > 0, in.AllInScope} {
		if g {
			given++
		}
	}

	var targets []*document.Document
	switch {
	case !in.At.IsZero() && a.Kind != KindSchedule:
		return ManualResult{}, domain.Invalid("at is a time to run a scheduled automation's tick as of; this one runs on events")
	case in.At.After(r.now()):
		return ManualResult{}, domain.Invalid("a tick can be run as of a time that has passed, not one still to come")
	case in.Preview && in.DryRun:
		return ManualResult{}, domain.Invalid("a preview is a dry run that asks for real: give one or the other")
	case in.Preview && (len(in.Documents) > 0 || in.AllInScope):
		return ManualResult{}, domain.Invalid("a preview runs once, on one document or as one tick: its asks are made, and cost, for real")
	case len(in.Answer) > 0 && (given > 0 || !in.At.IsZero() || len(in.Request) > 0):
		return ManualResult{}, domain.Invalid("a step on an answer is given the answer alone: no document, time or request")
	case len(in.Answer) > 0:
		targets = []*document.Document{nil} // one run, on the answer
	case in.Later && (given > 0 || !in.At.IsZero() || len(in.Request) > 0):
		return ManualResult{}, domain.Invalid("a later step is run with its then alone: no document, time or request")
	case in.Later:
		if len(in.Then) > 0 && !json.Valid(in.Then) {
			return ManualResult{}, domain.Invalid("then is JSON, as the step would be handed it back")
		}
		targets = []*document.Document{nil}
	case in.Question != "" && (given > 0 || !in.At.IsZero() || len(in.Request) > 0 || len(in.Answer) > 0 || in.Later):
		return ManualResult{}, domain.Invalid("a run on a question is given the question alone: no document, time, request or answer")
	case in.Question != "" && event != question.EventPut && event != question.EventReminder:
		return ManualResult{}, domain.Invalid("a question is what question.put and question.reminder runs hear of; this run is told %s", event)
	case in.Question != "":
		targets = []*document.Document{nil}
	case (event == question.EventPut || event == question.EventReminder) && given == 0:
		return ManualResult{}, domain.Invalid("say which question to run it on: one put to you, or one you asked")
	case len(in.Request) > 0 && a.Kind != KindIncoming:
		return ManualResult{}, domain.Invalid("a request is what an incoming automation runs on; this one runs on events or a schedule")
	case a.Kind == KindIncoming && given > 0:
		return ManualResult{}, domain.Invalid("an incoming automation runs on a request, not a document: give a request, or none for the latest one sent")
	case given > 1:
		return ManualResult{}, domain.Invalid("give only one of a document, documents and all_in_scope")
	case a.Kind == KindSchedule && given > 0:
		return ManualResult{}, domain.Invalid("a scheduled automation runs without a document; run it with none")
	case in.Document != "":
		doc, err := r.docs.Get(ctx, owner, in.Document)
		if err != nil {
			return ManualResult{}, err
		}
		targets = []*document.Document{&doc}
	case len(in.Documents) > 0:
		if len(in.Documents) > ManualPageLimit {
			return ManualResult{}, domain.Invalid("at most %d documents at a time", ManualPageLimit)
		}
		// Every one is found before any is run on. They were picked from a dry
		// run, and stopping halfway at one that has gone since would leave
		// someone to work out which of the rest were done.
		seen := map[uuid.UUID]bool{}
		for _, ref := range in.Documents {
			doc, err := r.docs.Get(ctx, owner, ref)
			if errors.Is(err, domain.ErrNotFound) {
				return ManualResult{}, domain.Invalid(
					"%s is not there any more, or not visible to you: try it again to see what it would do now", ref)
			}
			if err != nil {
				return ManualResult{}, err
			}
			if !seen[doc.ID] {
				seen[doc.ID] = true
				targets = append(targets, &doc)
			}
		}
	case in.AllInScope:
		limit := in.Limit
		if limit <= 0 || limit > ManualPageLimit {
			limit = ManualPageLimit
		}
		filter := document.ListFilter{
			PathPrefix: a.Scope.PathPrefix, Tags: a.Scope.Tags,
			Limit: int32(limit), Offset: int32(max(in.Offset, 0)),
		}
		if a.Scope.Space != "" {
			space := domain.Space(a.Scope.Space)
			filter.Space = &space
		}
		docs, more, err := r.docs.ListPage(ctx, owner, filter)
		if err != nil {
			return ManualResult{}, err
		}
		for i := range docs {
			targets = append(targets, &docs[i])
		}
		result.More = more
		if more {
			result.NextOffset = int(filter.Offset) + len(docs)
		}
	case a.Kind == KindEvent:
		return ManualResult{}, domain.Invalid(
			"say what to run it on: a document, or all_in_scope for everything its scope matches")
	default:
		targets = []*document.Document{nil} // a scheduled automation's tick
	}

	var answer *connection.Answered
	if len(in.Answer) > 0 {
		answer = &connection.Answered{}
		if err := json.Unmarshal(in.Answer, answer); err != nil {
			return ManualResult{}, domain.Invalid("an answer is JSON such as { \"status\": 201, \"data\": { \"id\": 812 } }")
		}
		if len(in.Then) > 0 && !json.Valid(in.Then) {
			return ManualResult{}, domain.Invalid("then is JSON, as the call would have handed it back")
		}
	}

	var request *sqlcgen.IncomingRequest
	var from string
	if a.Kind == KindIncoming && answer == nil && !in.Later {
		if request, from, err = r.requestFor(ctx, a, owner, in.Request); err != nil {
			return ManualResult{}, err
		}
	}

	var asked *question.Question
	var waitingOn []question.Person
	if in.Question != "" {
		id, err := uuid.Parse(strings.TrimSpace(in.Question))
		if err != nil {
			return ManualResult{}, domain.Invalid("a question is named by its id")
		}
		qs := question.New(r.store)
		q, err := qs.Get(ctx, owner, id)
		if err != nil {
			return ManualResult{}, err
		}
		if waitingOn, err = qs.WaitingOn(ctx, q.ID); err != nil {
			return ManualResult{}, err
		}
		asked = &q
	}

	for _, doc := range targets {
		at := r.now()
		if !in.At.IsZero() {
			at = in.At
		}
		trigger := Trigger{Type: event, At: at, Document: doc, Actor: &owner, Request: request, From: from}
		if asked != nil {
			trigger.Actor, trigger.Question, trigger.WaitingOn = nil, asked, waitingOn
			trigger.QuestionURL = r.publicURL + "/questions/" + asked.ID.String()
		}
		if request != nil {
			trigger.Actor = nil
		}
		if answer != nil {
			trigger.Actor, trigger.Answer, trigger.Then, trigger.Step = nil, answer, in.Then, 1
		}
		if in.Later {
			trigger.Actor, trigger.Then, trigger.Step, trigger.Due = nil, in.Then, 1, at
		}
		var outcome ManualOutcome
		switch {
		case in.Preview:
			outcome, err = r.preview(ctx, a, trigger)
		case in.DryRun:
			outcome, err = r.dryRun(ctx, a, trigger)
		default:
			var run Run
			run, err = r.Run(ctx, a, trigger)
			outcome = ManualOutcome{Status: run.Status, Actions: run.Actions, Logs: run.Logs, Error: run.Error}
		}
		if err != nil {
			return result, err
		}
		outcome.Document = doc
		result.Outcomes = append(result.Outcomes, outcome)
	}
	return result, nil
}

// dryRun is Run up to the point where anything would change: the script runs
// and every action it proposes is checked, and that is all.
func (r *Runner) dryRun(ctx context.Context, a Automation, trigger Trigger) (ManualOutcome, error) {
	ex, err := r.execute(ctx, a, trigger, true)
	if err != nil {
		return ManualOutcome{}, err
	}
	out := ManualOutcome{Status: StatusOK, Logs: strings.Join(ex.result.Logs, "\n"), Actions: []AppliedAction{}}
	out.Reads = withRequest(recordedInputs(ex.inputs), trigger)
	if ex.err != nil {
		out.Status, out.Error = statusFor(ex.err), ex.err.Error()
		return out, nil
	}
	t := tally{links: ex.links, importedToday: -1}
	for _, action := range ex.result.Actions {
		v, reason := r.vet(ctx, ex.owner, a, trigger, action, &t)
		entry := AppliedAction{Action: recorded(action), Reason: reason}
		entry.Payload = r.sends(ctx, ex.owner, action, v, reason)
		if reason == "" {
			if already, err := r.alreadySo(ctx, ex.owner, action, v); err != nil {
				return ManualOutcome{}, err
			} else if already != "" {
				entry.Reason, entry.Unchanged = already, true
			} else {
				entry.WouldApply = true
			}
		}
		out.Actions = append(out.Actions, entry)
	}
	return out, nil
}

// preview is a dry run that reads and asks for real (docs/adr/0026): the
// sources are read, the script runs on what they answered, every action is
// checked, and the asks that pass are made at once, side by side. What the
// model wrote comes back on each ask; nothing is written, applied or
// recorded as a run.
func (r *Runner) preview(ctx context.Context, a Automation, trigger Trigger) (ManualOutcome, error) {
	ex, err := r.execute(ctx, a, trigger, false)
	if err != nil {
		return ManualOutcome{}, err
	}
	out := ManualOutcome{Status: StatusOK, Logs: strings.Join(ex.result.Logs, "\n"), Actions: []AppliedAction{}}
	out.Reads = withRequest(recordedInputs(ex.inputs), trigger)
	if ex.err != nil {
		out.Status, out.Error = statusFor(ex.err), ex.err.Error()
		return out, nil
	}
	t := tally{links: ex.links, importedToday: -1}
	var asks []model.Ask
	var asked []int
	for _, action := range ex.result.Actions {
		v, reason := r.vet(ctx, ex.owner, a, trigger, action, &t)
		entry := AppliedAction{Action: recorded(action), Reason: reason}
		entry.Payload = r.sends(ctx, ex.owner, action, v, reason)
		switch {
		case reason != "":
		case v.ask != nil:
			entry.WouldApply = true
			asks = append(asks, *v.ask)
			asked = append(asked, len(out.Actions))
		default:
			if already, err := r.alreadySo(ctx, ex.owner, action, v); err != nil {
				return ManualOutcome{}, err
			} else if already != "" {
				entry.Reason, entry.Unchanged = already, true
			} else {
				entry.WouldApply = true
			}
		}
		out.Actions = append(out.Actions, entry)
	}
	if len(asks) > 0 {
		for i, ans := range r.models.Preview(ctx, r.docs, ex.owner, asks) {
			out.Actions[asked[i]].Answer = &ans
		}
	}
	return out, nil
}

// alreadySo says why an action would change nothing, or "" if it would: what
// a real run finds out by trying, a dry run asks.
func (r *Runner) alreadySo(ctx context.Context, owner domain.Actor, action sandbox.Action, v vetted) (string, error) {
	doc := v.doc
	if doc == nil {
		return "", nil
	}
	switch action.Type {
	case "write":
		if v.drawing != nil {
			if v.drawing.unchanged {
				return doc.Address.String() + " says this already", nil
			}
			return "", nil
		}
		if writesData(action) {
			if after, reason := withData(doc.Content, action); reason == "" && after == doc.Content &&
				(action.Title == "" || doc.Title == action.Title) {
				return doc.Address.String() + " holds this data already", nil
			}
			return "", nil
		}
		if doc.Content == action.Content && (action.Title == "" || doc.Title == action.Title) {
			return doc.Address.String() + " says this already", nil
		}
	case "share", "unshare":
		have, err := r.sharing.Holds(ctx, owner, doc.ID.String(), action.Principal)
		if err != nil {
			return "", nil // vet already said who it names is there; a lookup failing is not "already so"
		}
		want := domain.Permission(action.Permission)
		if want == "" {
			want = domain.PermissionRead
		}
		if action.Type == "share" && sharing.Covers(have, want) {
			return sharing.ReasonAlreadyHasAccess, nil
		}
		if action.Type == "unshare" && have == "" {
			return action.Principal + " has no share of its own to take away", nil
		}
	case "add_tag", "remove_tag":
		has := slices.Contains(doc.Tags, domain.Slugify(action.Tag))
		if action.Type == "add_tag" && has {
			return "already tagged " + action.Tag, nil
		}
		if action.Type == "remove_tag" && !has {
			return "not tagged " + action.Tag, nil
		}
	}
	return "", nil
}

// requestFor is the request an incoming automation is run on by hand: the
// one given, else the latest its connection took, else the connection's
// example of what its app sends.
func (r *Runner) requestFor(ctx context.Context, a Automation, owner domain.Actor, given json.RawMessage) (*sqlcgen.IncomingRequest, string, error) {
	if a.ConnectionID == nil {
		return nil, "", domain.Invalid("the connection it listened to was removed: give it another with from")
	}
	if r.conns == nil {
		return nil, "", domain.Invalid("this server has no connections")
	}
	conn, reason := r.conns.MayListen(ctx, owner, *a.ConnectionID)
	if reason != "" {
		return nil, "", domain.Invalid("%s", reason)
	}
	made := func(body []byte) *sqlcgen.IncomingRequest {
		return &sqlcgen.IncomingRequest{
			ID: domain.NewID(), ConnectionID: conn.ID, ReceivedAt: r.now(), Status: 202, Method: "POST",
			ContentType: "application/json", Query: json.RawMessage(`{}`), Headers: json.RawMessage(`{}`), Body: body,
		}
	}
	if len(given) > 0 {
		if !json.Valid(given) {
			return nil, "", domain.Invalid("a request to run it on is its body, as JSON")
		}
		if len(given) > connection.MaxRequestBytes {
			return nil, "", domain.Invalid("a request takes at most %d MB", connection.MaxRequestBytes>>20)
		}
		return made(given), conn.Ref, nil
	}
	latest, err := r.conns.LatestRequest(ctx, conn.ID)
	if err != nil {
		return nil, "", err
	}
	if latest != nil {
		return latest, conn.Ref, nil
	}
	if conn.Example != "" {
		return made([]byte(conn.Example)), conn.Ref, nil
	}
	return nil, "", domain.Invalid("nothing has been sent to %s yet: have its app send a test, or give a request to run it on", conn.Ref)
}

func manualEvent(a Automation, in ManualRun) (string, error) {
	if len(in.Answer) > 0 {
		return connection.EventAnswered, nil
	}
	if in.Later {
		return EventLater, nil
	}
	if a.Kind == KindIncoming {
		if in.Event != "" && in.Event != connection.EventRequest {
			return "", domain.Invalid("an incoming automation is told %s", connection.EventRequest)
		}
		return connection.EventRequest, nil
	}
	if a.Kind == KindSchedule {
		if in.Event != "" && in.Event != "schedule.tick" {
			return "", domain.Invalid("a scheduled automation is told schedule.tick")
		}
		return "schedule.tick", nil
	}
	if in.Event == "" {
		return a.Triggers[0], nil
	}
	if !slices.Contains(a.Triggers, in.Event) {
		return "", domain.Invalid("%q is not one of this automation's triggers (%s)",
			in.Event, strings.Join(a.Triggers, ", "))
	}
	return in.Event, nil
}
