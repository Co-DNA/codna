package automation_test

import (
	"encoding/json"
	"github.com/Co-DNA/codna/internal/chat"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/reads"
)

// checkedEvent is the newest document.checked event in the outbox, as the
// consumer is handed it.
func checkedEvent(t *testing.T) outbox.Event {
	t.Helper()
	var ev outbox.Event
	row := st.Pool().QueryRow(ctx(),
		`SELECT id, event_type, subject_type, document_id, actor_id, payload, created_at
		   FROM events WHERE event_type = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, check.EventChecked)
	if err := row.Scan(&ev.ID, &ev.Type, &ev.SubjectType, &ev.DocumentID, &ev.ActorID, &ev.Payload, &ev.CreatedAt); err != nil {
		t.Fatalf("read the event: %v", err)
	}
	return ev
}

// A wiki page's check reaches scripts (docs/adr/0056): a document.checked run
// hears where it stands and what moved it, codna.get and codna.find give
// each page's check and find filters by it, and a script marks a page
// outdated as its owner, named with the automation.
func TestScriptsHearAndMarkChecks(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	page := newDoc(t, dana, "Deploy Runbook")
	other := newDoc(t, dana, "Release Notes")

	checks := check.New(st, docs)
	withChecks := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		automation.WithChecks(checks))
	c := automation.NewConsumer(st, docs, withChecks, authSvc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	a := register(t, dana, automation.Input{
		Triggers: []string{check.EventChecked},
		Script: `export default function ({ event, doc, codna, actions }) {
			const by = event.check.mark.by ? event.check.mark.by.email : 'nobody'
			actions.log(event.check.mark.kind + ': ' + event.check.was + ' -> ' + event.check.state + ' by ' + by +
				'; doc.check ' + doc.check.state)
			const found = codna.find({ check: 'checked' }).map((d) => d.title + '=' + d.check.state)
			actions.log('found ' + found.join(','))
			if (event.check.state === 'checked') {
				actions.markOutdated('Release Notes still names the old host.', { document: 'wiki:release-notes' })
			}
		}`,
	})

	if _, _, err := checks.Mark(ctx(), dana, page.ID.String(), check.Input{State: check.Checked, Until: "30d"}); err != nil {
		t.Fatalf("check: %v", err)
	}
	if err := c.Handle(ctx(), checkedEvent(t)); err != nil {
		t.Fatalf("handle: %v", err)
	}

	runs := runsFor(t, dana, a)
	if len(runs) != 1 {
		t.Fatalf("%d runs, want 1", len(runs))
	}
	logs := runs[0].Logs
	for _, want := range []string{
		"checked: unchecked -> checked by dana@codna.test; doc.check checked",
		"found Deploy Runbook=checked",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("the run did not log %q:\n%s", want, logs)
		}
	}

	// The script's mark: outdated, by Dana, through the automation.
	got, err := checks.Of(ctx(), other)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != check.Outdated || got.Flag == nil {
		t.Fatalf("the script did not mark the page outdated: %+v (run %s: %s)", got, runs[0].Status, runs[0].Error)
	}
	if got.Flag.By.Email != dana.Email || got.Flag.Via != "automation:test automation" || got.Flag.By.Automation != "test automation" {
		t.Fatalf("the mark is not named with the automation: %+v", got.Flag)
	}

	raw, _ := json.Marshal(check.ScriptView(got))
	if !strings.Contains(string(raw), `"state":"outdated"`) || !strings.Contains(string(raw), `"reason":"Release Notes still names the old host."`) {
		t.Fatalf("script view: %s", raw)
	}
}

// An AI tool's verdict on a page reaches the automations listening for it
// (docs/adr/0057): the verdict, its note and the tool, with no person.
func TestScriptsHearWhatAIToolsSaid(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	page := newDoc(t, dana, "Refunds")
	a := register(t, dana, automation.Input{
		Triggers: []string{reads.EventFeedback},
		Script: `export default function ({ event, actor, doc, actions }) {
			actions.log(event.feedback.verdict + ' by ' + event.feedback.tool + ': ' + event.feedback.note +
				' on ' + doc.title + (actor ? ' for ' + actor.email : ''))
		}`,
	})
	ctx := domain.WithVia(ctx(), domain.ViaTool("Claude"))
	if err := reads.New(st, nil).Feedback(ctx, dana, reads.FeedbackInput{
		DocumentID: page.ID, Space: page.Address.Space, Version: page.Version,
		Verdict: reads.FellShort, Note: "No word on refunds after 90 days.",
	}); err != nil {
		t.Fatalf("feedback: %v", err)
	}
	var ev outbox.Event
	if err := st.Pool().QueryRow(ctx,
		`SELECT id, event_type, subject_type, document_id, actor_id, payload, created_at
		   FROM events WHERE event_type = $1 ORDER BY created_at DESC LIMIT 1`, reads.EventFeedback,
	).Scan(&ev.ID, &ev.Type, &ev.SubjectType, &ev.DocumentID, &ev.ActorID, &ev.Payload, &ev.CreatedAt); err != nil {
		t.Fatalf("read the event: %v", err)
	}
	if err := consumer().Handle(ctx, ev); err != nil {
		t.Fatalf("handle: %v", err)
	}
	runs := runsFor(t, dana, a)
	if len(runs) != 1 || !strings.Contains(runs[0].Logs, "fell_short by Claude: No word on refunds after 90 days. on Refunds") ||
		strings.Contains(runs[0].Logs, " for ") {
		t.Fatalf("runs = %+v", runs)
	}
}

// What AI tools could not find reaches the automations whose owner reads
// the folder (docs/adr/0058): event.gap, with no person, and codna.gaps.
func TestScriptsHearOfGaps(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	erin := newActor(t, "erin")
	plans, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Path: "billing", Title: "Plans", Content: "# Plans\n"})
	if err != nil {
		t.Fatal(err)
	}
	_ = plans
	script := `export default function ({ event, codna, actions }) {
		actions.log(event.gap.topic + ' in ' + event.gap.folder + ', ' + event.gap.people + ' people')
		actions.log('listed ' + codna.gaps({ pathPrefix: 'billing' }).length)
	}`
	mine := register(t, dana, automation.Input{Triggers: []string{gap.EventReported}, Script: script, Scope: automation.Scope{PathPrefix: "billing"}})
	elsewhere := register(t, dana, automation.Input{Name: "elsewhere", Triggers: []string{gap.EventReported}, Script: script, Scope: automation.Scope{PathPrefix: "hr"}})
	notHers := register(t, erin, automation.Input{Name: "erin's", Triggers: []string{gap.EventReported}, Script: script})

	gctx := domain.WithVia(ctx(), domain.ViaTool("Claude"))
	if _, err := gap.New(st, docs).Report(gctx, dana, gap.ReportInput{Folder: "wiki:billing", Topic: "Refunds for annual plans"}); err != nil {
		t.Fatalf("report: %v", err)
	}
	var ev outbox.Event
	if err := st.Pool().QueryRow(ctx(),
		`SELECT id, event_type, subject_type, subject_id, payload, created_at FROM events WHERE event_type = $1 ORDER BY created_at DESC LIMIT 1`, gap.EventReported,
	).Scan(&ev.ID, &ev.Type, &ev.SubjectType, &ev.SubjectID, &ev.Payload, &ev.CreatedAt); err != nil {
		t.Fatalf("read the event: %v", err)
	}
	if err := consumer().Handle(ctx(), ev); err != nil {
		t.Fatalf("handle: %v", err)
	}
	runs := runsFor(t, dana, mine)
	if len(runs) != 1 || !strings.Contains(runs[0].Logs, "Refunds for annual plans in wiki:billing, 1 people") || !strings.Contains(runs[0].Logs, "listed 1") {
		t.Fatalf("runs = %+v", runs)
	}
	if n := len(runsFor(t, dana, elsewhere)); n != 0 {
		t.Fatalf("an automation scoped to another folder ran %d times", n)
	}
	if n := len(runsFor(t, erin, notHers)); n != 0 {
		t.Fatalf("an owner who cannot read the folder heard of its gap %d times", n)
	}
}

// A chat session that ended reaches its owner's automations with its
// report (docs/adr/0070), and nobody else's.
func TestScriptsHearASessionEnd(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	erin := newActor(t, "erin")
	script := `export default function ({ event, actions }) {
		actions.log(event.session.name + ' ' + event.session.state + ': ' + event.session.answer + ' (' + event.session.changed.length + ' changed)')
	}`
	mine := register(t, dana, automation.Input{Triggers: []string{chat.EventSessionEnded}, Script: script})
	scoped := register(t, dana, automation.Input{Name: "scoped", Triggers: []string{chat.EventSessionEnded}, Script: script, Scope: automation.Scope{Space: "wiki"}})
	notHers := register(t, erin, automation.Input{Name: "erin's", Triggers: []string{chat.EventSessionEnded}, Script: script})

	payload := []byte(`{"session":{"name":"check-a","state":"done","answer":"Page A is current.","changed":["wiki:a"],"pages":[]}}`)
	id := domain.NewID()
	ev := outbox.Event{ID: id, Type: chat.EventSessionEnded, SubjectType: "chat_session", ActorID: &dana.ID, Payload: payload, CreatedAt: time.Now()}
	if err := consumer().Handle(ctx(), ev); err != nil {
		t.Fatalf("handle: %v", err)
	}
	runs := runsFor(t, dana, mine)
	if len(runs) != 1 || !strings.Contains(runs[0].Logs, "check-a done: Page A is current. (1 changed)") {
		t.Fatalf("runs = %+v", runs)
	}
	if n := len(runsFor(t, dana, scoped)); n != 0 {
		t.Fatalf("an automation scoped to a space ran %d times", n)
	}
	if n := len(runsFor(t, erin, notHers)); n != 0 {
		t.Fatalf("someone else's automation heard of Dana's session %d times", n)
	}
}
