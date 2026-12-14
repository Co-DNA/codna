package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Consumer runs event-driven automations off the outbox.
//
// It is one more subscriber on the spine rather than a change to the write
// path, which is what makes a new trigger family a filter instead of a
// subsystem. See docs/adr/0009.
type Consumer struct {
	store  *store.Store
	docs   *document.Service
	runner *Runner
	auth   ActorResolver
	log    *slog.Logger
}

func NewConsumer(st *store.Store, docs *document.Service, runner *Runner, auth ActorResolver, log *slog.Logger) *Consumer {
	if log == nil {
		log = slog.Default()
	}
	return &Consumer{store: st, docs: docs, runner: runner, auth: auth, log: log}
}

func (c *Consumer) Name() string { return "automations" }

func (c *Consumer) Handles(eventType string) bool {
	return validTrigger(eventType) || eventType == connection.EventRequest || eventType == connection.EventAnswered ||
		eventType == question.EventAnswered
}

func (c *Consumer) Handle(ctx context.Context, ev outbox.Event) error {
	// A cascade that has already run this deep is a loop, not a workflow. See
	// outbox.MaxChainDepth for why depth rather than "skip the automation that
	// caused this".
	if depth := outbox.DepthOf(ev); depth >= outbox.MaxChainDepth {
		c.log.Warn("automation cascade stopped at its depth limit",
			"event", ev.ID, "type", ev.Type, "depth", depth, "limit", outbox.MaxChainDepth)
		return nil
	}
	if ev.Type == connection.EventRequest {
		return c.received(ctx, ev)
	}
	if ev.Type == connection.EventAnswered {
		return c.answered(ctx, ev)
	}
	if ev.Type == question.EventAnswered {
		return c.questionAnswered(ctx, ev)
	}
	if ev.Type == question.EventPut || ev.Type == question.EventReminder {
		return c.questionRaised(ctx, ev)
	}
	if ev.Type == gap.EventReported {
		return c.gapReported(ctx, ev)
	}
	if ev.Type == eventSessionEnded {
		return c.sessionEnded(ctx, ev)
	}

	// The subject is loaded once, as an admin, purely to evaluate the SQL
	// scope filter. Nothing from it reaches a script that way: the copy a
	// script sees is re-read as the automation's owner below.
	var subject *sqlcgen.Document
	if ev.DocumentID != nil {
		row, err := c.store.GetDocument(ctx, *ev.DocumentID)
		if store.IsNotFound(err) {
			// Deleted between the event and now. Automations that care about
			// deletion get document.deleted; there is nothing to run here.
			return nil
		}
		if err != nil {
			return fmt.Errorf("load event subject: %w", err)
		}
		subject = &row
	}

	matches, err := c.matching(ctx, ev, subject)
	if err != nil {
		return err
	}

	for _, row := range matches {
		a := view(row)
		if err := c.run(ctx, a, ev, subject); err != nil {
			// One automation's failure must not stop the others, or a single
			// broken script would stall the whole outbox behind it.
			c.log.Error("automation run failed",
				"automation", a.ID, "name", a.Name, "event", ev.ID, "error", err)
		}
	}
	return nil
}

func (c *Consumer) matching(ctx context.Context, ev outbox.Event, subject *sqlcgen.Document) ([]sqlcgen.Automation, error) {
	params := sqlcgen.MatchingAutomationsParams{EventType: ev.Type, DocTags: []string{}}
	if subject != nil {
		space := string(subject.Space)
		params.Space = &space
		params.DocPath = &subject.Path
		params.DocTags = subject.Tags
		id := subject.ID.String()
		params.DocID = &id
	}

	rows, err := c.store.MatchingAutomations(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("match automations: %w", err)
	}
	return rows, nil
}

func (c *Consumer) run(ctx context.Context, a Automation, ev outbox.Event, subject *sqlcgen.Document) error {
	owner, err := c.auth.ActorByID(ctx, a.OwnerID)
	if err != nil {
		return fmt.Errorf("resolve owner: %w", err)
	}

	trigger := Trigger{
		EventID: &ev.ID, Type: ev.Type, At: ev.CreatedAt,
		Depth: outbox.DepthOf(ev),
	}

	if subject != nil {
		// Re-read as the owner. The SQL pre-filter matched on facts the owner
		// may not be entitled to, and handing a script a document its owner
		// cannot open would leak through the one door that has no ACL on it.
		doc, err := c.docs.Get(ctx, owner, subject.ID.String())
		if err != nil {
			return nil
		}
		trigger.Document = &doc
	}

	if ev.ActorID != nil {
		if actor, err := c.auth.ActorByID(ctx, *ev.ActorID); err == nil {
			trigger.Actor = &actor
		}
	}
	if ev.Type == "comment.created" {
		// The comment, as it was written: whoever may read the page may
		// read its comments, and the page was re-read as the owner above.
		if trigger.Document == nil {
			return nil
		}
		var payload struct {
			Comment json.RawMessage `json:"comment"`
		}
		if json.Unmarshal(ev.Payload, &payload) == nil {
			trigger.Comment = payload.Comment
		}
	}
	if ev.Type == check.EventChecked {
		// Where the page's check stands, as anyone who can read the page
		// may see it; the page was re-read as the owner above.
		if trigger.Document == nil {
			return nil
		}
		var payload struct {
			Check json.RawMessage `json:"check"`
		}
		if json.Unmarshal(ev.Payload, &payload) == nil {
			trigger.Check = payload.Check
		}
	}
	if ev.Type == reads.EventFeedback {
		// The verdict, its note and the tool, with no person: who a tool
		// spoke for is not named (docs/adr/0057).
		if trigger.Document == nil {
			return nil
		}
		var payload struct {
			Feedback json.RawMessage `json:"feedback"`
		}
		if json.Unmarshal(ev.Payload, &payload) == nil {
			trigger.Feedback = payload.Feedback
		}
	}
	if ev.Type == dashboard.EventStateChanged {
		// Which keys changed, as they now are, and the drawing that asked:
		// the page itself was re-read as the owner above (docs/adr/0055).
		if trigger.Document == nil {
			return nil
		}
		var payload struct {
			State json.RawMessage `json:"state"`
		}
		if json.Unmarshal(ev.Payload, &payload) == nil {
			trigger.Kept = payload.State
		}
	}
	if recipient := recipientFrom(ev); recipient != nil {
		if actor, err := c.auth.ActorByID(ctx, *recipient); err == nil {
			trigger.Recipient = &actor
		}
	}

	_, err = c.runner.Run(ctx, a, trigger)
	return err
}

// received runs the automations listening to the connection a request was
// sent to (docs/adr/0027), each as its owner, once each may still use it.
func (c *Consumer) received(ctx context.Context, ev outbox.Event) error {
	if ev.SubjectID == nil {
		return nil
	}
	req, err := c.store.GetIncomingRequest(ctx, *ev.SubjectID)
	if store.IsNotFound(err) {
		return nil // kept no longer
	}
	if err != nil {
		return fmt.Errorf("load the request: %w", err)
	}
	listening, err := c.store.ListeningAutomations(ctx, &req.ConnectionID)
	if err != nil {
		return fmt.Errorf("find who listens: %w", err)
	}
	for _, row := range listening {
		a := view(row)
		owner, err := c.auth.ActorByID(ctx, a.OwnerID)
		if err != nil {
			c.log.Error("automation owner not found", "automation", a.ID, "error", err)
			continue
		}
		trigger := Trigger{EventID: &ev.ID, Type: ev.Type, At: req.ReceivedAt, Depth: outbox.DepthOf(ev), Request: &req}
		var reason string
		if c.runner.conns == nil {
			reason = "this server has no connections"
		} else {
			var conn connection.Connection
			conn, reason = c.runner.conns.MayListen(ctx, owner, req.ConnectionID)
			trigger.From = conn.Ref
		}
		if reason != "" {
			// Recorded as a run that failed, so its owner sees why, and one
			// that keeps failing is switched off like any other.
			if _, err := c.runner.refuse(ctx, a, trigger, reason); err != nil {
				c.log.Error("automation run not recorded", "automation", a.ID, "error", err)
			}
			continue
		}
		if _, err := c.runner.Run(ctx, a, trigger); err != nil {
			c.log.Error("automation run failed",
				"automation", a.ID, "name", a.Name, "event", ev.ID, "error", err)
		}
	}
	return nil
}

// answered runs the next step of the automation whose call this answers
// (docs/adr/0030): the same automation, given the answer and what the call
// asked to be handed back. A switched-off automation's step is dropped, and
// the call's record says so.
func (c *Consumer) answered(ctx context.Context, ev outbox.Event) error {
	if ev.SubjectID == nil {
		return nil
	}
	call, err := c.store.GetDelivery(ctx, *ev.SubjectID)
	if store.IsNotFound(err) {
		return nil // its automation was deleted, and the call with it
	}
	if err != nil {
		return fmt.Errorf("load the call: %w", err)
	}
	if call.NextRunID != nil || call.ThenNote != nil {
		return nil // handled already: an event is delivered at least once
	}
	note := func(why string) error {
		return c.store.SetCallNext(ctx, sqlcgen.SetCallNextParams{ID: call.ID, ThenNote: &why})
	}
	row, err := c.store.GetAutomation(ctx, call.AutomationID)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the automation: %w", err)
	}
	a := view(row)
	if !a.Enabled {
		return note("its answer was not handed back: the automation was switched off")
	}
	if _, err := c.auth.ActorByID(ctx, a.OwnerID); err != nil { // an owner who has left is no actor
		return note("its answer was not handed back: the automation's owner has left")
	}
	var p struct {
		Answer connection.Answered `json:"answer"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return note("its answer could not be read")
	}
	if call.ConnectionID != nil {
		p.Answer.ConnectionID = *call.ConnectionID
	}
	step := 1
	if call.ThenStep != nil {
		step = int(*call.ThenStep)
	}
	run, err := c.runner.Run(outbox.WithChainDepth(ctx, outbox.DepthOf(ev)), a, Trigger{
		EventID: &ev.ID, Type: connection.EventAnswered, At: ev.CreatedAt, Depth: outbox.DepthOf(ev),
		Answer: &p.Answer, Then: json.RawMessage(call.ThenValue), Step: step,
	})
	if err != nil {
		return err
	}
	return c.store.SetCallNext(ctx, sqlcgen.SetCallNextParams{ID: call.ID, NextRunID: &run.ID})
}

// recipientFrom pulls the user who gained or lost access out of an access
// event's payload, which is the fact an access-triggered script reacts to.
//
// A grant to a group has no single recipient, so the field is simply absent
// rather than guessed at -- a script that wants the members can read them.
func recipientFrom(ev outbox.Event) *uuid.UUID {
	var payload struct {
		PrincipalID   string `json:"principal_id"`
		PrincipalType string `json:"principal_type"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil {
		return nil
	}
	if payload.PrincipalType != "" && payload.PrincipalType != string(domain.PrincipalUser) {
		return nil
	}
	id, err := uuid.Parse(payload.PrincipalID)
	if err != nil {
		return nil
	}
	return &id
}
