package automation_test

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/secrets"
)

/* ------------------------------------------ automations other apps start (0027) -- */

type incomingSetup struct {
	conns    *connection.Service
	svc      *automation.Service
	runner   *automation.Runner
	consumer *automation.Consumer
}

// incoming sets up what an incoming automation needs: connections switched
// on, people making their own, and a service and runner that know them.
func incoming(t *testing.T) incomingSetup {
	t.Helper()
	box, err := secrets.New(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	conns := connection.New(st, box, connection.WithSharing(shares), connection.WithPublicURL("https://acme.codna.test"))
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := conns.SetPolicy(ctx(), mgmt, connection.PolicyChange{Members: &yes}); err != nil {
		t.Fatal(err)
	}
	r := automation.NewRunner(st, docs, shares, authSvc, rt, automation.WithLogger(quiet), automation.WithConnections(conns))
	return incomingSetup{
		conns:    conns,
		svc:      automation.NewService(st, rt).WithConnections(conns),
		runner:   r,
		consumer: automation.NewConsumer(st, docs, r, authSvc, quiet),
	}
}

func (s incomingSetup) connection(t *testing.T, owner domain.Actor, name, example string) connection.Connection {
	t.Helper()
	c, err := s.conns.Create(ctx(), owner, connection.Input{Name: name, Kind: connection.KindIncoming, Example: example})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// send is an app sending JSON to a connection's address.
func (s incomingSetup) send(t *testing.T, c connection.Connection, body string) uuid.UUID {
	t.Helper()
	_, secret, _ := strings.Cut(c.Address, "/in/")
	h := http.Header{"Content-Type": {"application/json"}}
	got := s.conns.Receive(ctx(), secret, connection.Request{
		Method: http.MethodPost, ContentType: "application/json", Header: h, Query: url.Values{}, Body: []byte(body),
	})
	if got.Status != http.StatusAccepted {
		t.Fatalf("sent to %s: %d %q", c.Name, got.Status, got.Reason)
	}
	return got.ID
}

// drain carries out what the outbox holds: the runs a request starts.
func (s incomingSetup) drain(t *testing.T) {
	t.Helper()
	w := outbox.New(st, []outbox.Consumer{s.consumer}, outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	if _, err := w.DrainOnce(ctx()); err != nil {
		t.Fatal(err)
	}
}

const fileSignups = `export default function ({ event, actions }) {
  const company = event.request.body.company
  actions.log('from ' + event.request.from + ', ' + event.request.method)
  actions.write({ into: 'output:signups/' + company.toLowerCase(), title: 'Sign-up: ' + company, content: 'Plan: ' + event.request.body.plan + '\n' })
}`

// An app sends to an incoming connection's address, and the automation
// listening to it runs as its owner, given what was sent. Its run leads back
// to the request, and keeps it.
func TestARequestStartsTheAutomationListening(t *testing.T) {
	reset(t)
	s := incoming(t)
	dana := newActor(t, "dana")
	form := s.connection(t, dana, "signup-form", "")
	a, err := s.svc.Create(ctx(), dana, automation.Input{
		Name: "file sign-ups", Kind: automation.KindIncoming, From: "signup-form", Script: fileSignups, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.From != "signup-form" || a.ConnectionID == nil || *a.ConnectionID != form.ID {
		t.Fatalf("listens to %q (%v), want signup-form", a.From, a.ConnectionID)
	}

	id := s.send(t, form, `{"company":"Acme","plan":"team"}`)
	s.drain(t)

	runs, err := s.svc.Runs(ctx(), dana, a.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %d, %v; want 1", len(runs), err)
	}
	run := runs[0]
	if run.Status != automation.StatusOK || run.Failed() {
		t.Fatalf("the run: %s %q %+v", run.Status, run.Error, run.Actions)
	}
	if !strings.Contains(run.Logs, "from signup-form, POST") {
		t.Fatalf("the script was told %q", run.Logs)
	}
	page, err := docs.Get(ctx(), dana, "output:signups/acme")
	if err != nil || page.Title != "Sign-up: Acme" || !strings.Contains(page.Content, "Plan: team") {
		t.Fatalf("the page it wrote: %+v, %v", page, err)
	}
	var inputs []map[string]any
	if err := json.Unmarshal(run.Inputs, &inputs); err != nil || len(inputs) != 1 || inputs[0]["input"] != "event.request" ||
		inputs[0]["request_id"] != id.String() {
		t.Fatalf("the run keeps %s, want the request", run.Inputs)
	}
	requests, err := s.conns.Requests(ctx(), dana, "signup-form", 0)
	if err != nil || len(requests) != 1 || requests[0].Runs != 1 {
		t.Fatalf("requests = %+v, %v; want one that started one run", requests, err)
	}

	// Switched off, it listens no more; the request is still kept.
	if _, err := s.svc.SetEnabled(ctx(), dana, a.ID, false); err != nil {
		t.Fatal(err)
	}
	s.send(t, form, `{"company":"Beta","plan":"solo"}`)
	s.drain(t)
	if runs, _ := s.svc.Runs(ctx(), dana, a.ID, 10); len(runs) != 1 {
		t.Fatalf("switched off, it ran: %d runs", len(runs))
	}
}

// An automation listens only to an incoming connection its owner may use,
// named the way a post names one; and an incoming automation stays one.
func TestAnIncomingAutomationIsRefusedWhatCannotWork(t *testing.T) {
	reset(t)
	s := incoming(t)
	dana, erin := newActor(t, "dana"), newActor(t, "erin")
	s.connection(t, dana, "form", "")
	if _, err := s.conns.Create(ctx(), dana, connection.Input{Name: "ops", Kind: connection.KindWebhook, URL: "https://hooks.example.com/x"}); err != nil {
		t.Fatal(err)
	}
	cases := map[string]automation.Input{
		"no from":            {Kind: automation.KindIncoming},
		"a webhook":          {Kind: automation.KindIncoming, From: "ops"},
		"nothing so named":   {Kind: automation.KindIncoming, From: "missing"},
		"from on an event":   {Kind: automation.KindEvent, Triggers: []string{"document.created"}, From: "form"},
		"with a schedule":    {Kind: automation.KindIncoming, From: "form", Schedule: "0 9 * * 1"},
		"someone else's one": {Kind: automation.KindIncoming, From: "form", Name: "erin's"},
	}
	for name, in := range cases {
		in.Script, in.Name = fileSignups, name
		owner := dana
		if name == "someone else's one" {
			owner = erin
		}
		if _, err := s.svc.Create(ctx(), owner, in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}

	a, err := s.svc.Create(ctx(), dana, automation.Input{Name: "ok", Kind: automation.KindIncoming, From: "form", Script: fileSignups})
	if err != nil {
		t.Fatal(err)
	}
	// An update without from keeps what it listens to; one to another kind
	// is refused.
	updated, err := s.svc.Update(ctx(), dana, a.ID, automation.Input{Name: "renamed", Kind: automation.KindIncoming, Script: fileSignups})
	if err != nil || updated.From != "form" {
		t.Fatalf("updated: %q, %v; want it still listening to form", updated.From, err)
	}
	if _, err := s.svc.Update(ctx(), dana, a.ID, automation.Input{Name: "x", Kind: automation.KindSchedule, Schedule: "0 9 * * 1", Script: fileSignups}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("made scheduled: %v, want refused", err)
	}
}

// Shared for use, a connection may be listened to by someone else's
// automation. Unshared, their next run is recorded as failed, saying why, and
// the script does not run.
func TestAnAutomationStopsListeningWhenItsConnectionIsUnshared(t *testing.T) {
	reset(t)
	s := incoming(t)
	dana, erin := newActor(t, "dana"), newActor(t, "erin")
	form := s.connection(t, dana, "form", "")
	if _, err := s.conns.Share(ctx(), dana, "form", erin.Email, ""); err != nil {
		t.Fatal(err)
	}
	a, err := s.svc.Create(ctx(), erin, automation.Input{Name: "erin's", Kind: automation.KindIncoming, From: "form", Script: fileSignups, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	s.send(t, form, `{"company":"Acme","plan":"team"}`)
	s.drain(t)
	if _, err := docs.Get(ctx(), erin, "output:signups/acme"); err != nil {
		t.Fatalf("shared, erin's automation wrote nothing: %v", err)
	}
	if err := s.conns.Unshare(ctx(), dana, "form", erin.Email); err != nil {
		t.Fatal(err)
	}
	s.send(t, form, `{"company":"Beta","plan":"solo"}`)
	s.drain(t)
	runs, _ := s.svc.Runs(ctx(), erin, a.ID, 10)
	if len(runs) != 2 || runs[0].Status != automation.StatusFailed || !strings.Contains(runs[0].Error, "no longer") {
		t.Fatalf("after unsharing: %+v", runs)
	}
	if _, err := docs.Get(ctx(), erin, "output:signups/beta"); err == nil {
		t.Fatal("unshared, the script still ran")
	}
}

// By hand, an incoming automation runs on the latest request taken, on one
// given, or on the connection's example when nothing has come yet.
func TestAnIncomingAutomationIsTriedOnARequest(t *testing.T) {
	reset(t)
	s := incoming(t)
	dana := newActor(t, "dana")
	form := s.connection(t, dana, "form", `{"company":"Example","plan":"free"}`)
	a, err := s.svc.Create(ctx(), dana, automation.Input{Name: "try", Kind: automation.KindIncoming, From: "form", Script: fileSignups})
	if err != nil {
		t.Fatal(err)
	}
	dry := func(request string) automation.ManualOutcome {
		t.Helper()
		res, err := s.runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true, Request: json.RawMessage(request)})
		if err != nil {
			t.Fatal(err)
		}
		if res.Event != connection.EventRequest || len(res.Outcomes) != 1 {
			t.Fatalf("ran as %s, %d outcomes", res.Event, len(res.Outcomes))
		}
		return res.Outcomes[0]
	}
	wouldWrite := func(o automation.ManualOutcome) string {
		t.Helper()
		for _, act := range o.Actions {
			if act.Type == "write" && act.WouldApply {
				return act.Document
			}
		}
		t.Fatalf("would write nothing: %s %q %+v", o.Status, o.Error, o.Actions)
		return ""
	}
	if into := wouldWrite(dry("")); into != "output:signups/example" {
		t.Fatalf("on its example, it would write %s", into)
	}
	s.send(t, form, `{"company":"Acme","plan":"team"}`)
	if into := wouldWrite(dry("")); into != "output:signups/acme" {
		t.Fatalf("on the latest request, it would write %s", into)
	}
	if into := wouldWrite(dry(`{"company":"Given","plan":"x"}`)); into != "output:signups/given" {
		t.Fatalf("on a request given, it would write %s", into)
	}
	if _, err := s.runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true, Document: "wiki:x"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("run on a document: %v, want refused", err)
	}
	if runs, _ := s.svc.Runs(ctx(), dana, a.ID, 10); len(runs) != 0 {
		t.Fatalf("dry runs recorded %d runs", len(runs))
	}
}
