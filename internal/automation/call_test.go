package automation_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/secrets"
)

/* ------------------------------------------------- calls to APIs (0028) -- */

// api is an API on this machine that records what it is called with, and
// answers as answer says.
type api struct {
	mu     sync.Mutex
	got    []string
	header []http.Header
	bodies []string
	answer func(method, path string, n int) int
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	where := r.URL.Path
	if r.URL.RawQuery != "" {
		where += "?" + r.URL.RawQuery
	}
	a.got = append(a.got, r.Method+" "+where)
	a.header = append(a.header, r.Header.Clone())
	a.bodies = append(a.bodies, string(body))
	status := http.StatusOK
	if a.answer != nil {
		status = a.answer(r.Method, r.URL.Path, len(a.got))
	}
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"ok": %t, "n": %d}`, status < 300, len(a.got))
}

type callSetup struct {
	conns  *connection.Service
	runner *automation.Runner
	api    *api
	owner  domain.Actor
}

// calling sets up an API connection, "crm", to a server on this machine,
// owned by dana, which lets scripts send methods.
func calling(t *testing.T, methods ...string) callSetup {
	t.Helper()
	got := &api{}
	srv := httptest.NewTLSServer(got)
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	box, err := secrets.New(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	conns := connection.New(st, box, connection.WithPrivateSources(true), connection.TestReader(client))
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := conns.SetPolicy(ctx(), mgmt, connection.PolicyChange{Members: &yes}); err != nil {
		t.Fatal(err)
	}
	dana := newActor(t, "dana")
	if _, err := conns.Create(ctx(), dana, connection.Input{
		Name: "crm", Kind: connection.KindHTTP, URL: srv.URL + "/api?tenant=acme",
		HeaderName: "Authorization", HeaderValue: "Bearer t0k",
		Methods: methods, PlainHeaders: map[string]string{"Crm-Version": "2"},
	}); err != nil {
		t.Fatal(err)
	}
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		automation.WithConnections(conns))
	return callSetup{conns: conns, runner: r, api: got, owner: dana}
}

func (s callSetup) run(t *testing.T, script string) automation.Run {
	t.Helper()
	a := register(t, s.owner, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: script})
	run, err := s.runner.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// deliver carries out what the outbox holds, as often as it takes, with no
// wait between attempts.
func (s callSetup) deliver(t *testing.T, rounds int) {
	t.Helper()
	w := outbox.New(st, []outbox.Consumer{connection.NewDeliverer(st, s.conns)},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		outbox.WithRetryDelay(time.Millisecond, time.Millisecond))
	for range rounds {
		if _, err := w.DrainOnce(ctx()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s callSetup) recorded(t *testing.T, run automation.Run) []automation.AppliedAction {
	t.Helper()
	runs, err := svc.Runs(ctx(), s.owner, run.AutomationID, 5)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs: %v", err)
	}
	return runs[0].Actions
}

// A script's calls go after the run, in the order it made them, beneath the
// connection's address and with its query, its secret and plain headers, and
// each call's own; what the API answered is kept on the run.
func TestCallsAreMadeInOrderWithTheConnectionsHeaders(t *testing.T) {
	reset(t)
	s := calling(t, "POST", "PATCH", "DELETE")
	run := s.run(t, `export default function ({ actions }) {
  actions.call('crm', { method: 'POST', path: '/contacts', body: { email: 'nino@acme.ge' }, headers: { 'Idempotency-Key': 'k1' } })
  actions.call('crm', { method: 'PATCH', path: '/deals/7', query: { notify: true }, body: { stage: 'won' } })
  actions.call('crm', { method: 'delete', path: 'labels/9' })
}`)
	if run.Status != automation.StatusOK || run.Failed() {
		t.Fatalf("run: %s %q %+v", run.Status, run.Error, run.Actions)
	}
	for _, a := range run.Actions {
		if !a.Applied || a.Delivery == nil || a.Delivery.Status != connection.StatusQueued {
			t.Fatalf("not queued: %+v", a)
		}
	}
	if len(s.api.got) != 0 {
		t.Fatalf("called during the run: %v", s.api.got)
	}
	s.deliver(t, 1)

	want := []string{"POST /api/contacts?tenant=acme", "PATCH /api/deals/7?notify=true&tenant=acme", "DELETE /api/labels/9?tenant=acme"}
	if strings.Join(s.api.got, "|") != strings.Join(want, "|") {
		t.Fatalf("called %v, want %v", s.api.got, want)
	}
	first := s.api.header[0]
	if first.Get("Authorization") != "Bearer t0k" || first.Get("Crm-Version") != "2" || first.Get("Idempotency-Key") != "k1" ||
		first.Get("Content-Type") != "application/json" {
		t.Fatalf("headers: %v", first)
	}
	var sent map[string]string
	if err := json.Unmarshal([]byte(s.api.bodies[0]), &sent); err != nil || sent["email"] != "nino@acme.ge" || s.api.bodies[2] != "" {
		t.Fatalf("bodies: %q", s.api.bodies)
	}
	for _, a := range s.recorded(t, run) {
		if a.Delivery == nil || a.Delivery.Status != connection.StatusDelivered || a.Delivery.AnswerStatus != 200 || !strings.Contains(a.Delivery.Answer, `"ok": true`) {
			t.Fatalf("recorded: %+v", a.Delivery)
		}
	}
}

// A form goes form-encoded, as Stripe's and Twilio's APIs take it.
func TestACallSendsAForm(t *testing.T) {
	reset(t)
	s := calling(t, "POST")
	s.run(t, `export default function ({ actions }) {
  actions.call('crm', { method: 'POST', path: '/v1/customers', form: { email: 'a@b.ge', 'metadata[plan]': 'team' } })
}`)
	s.deliver(t, 1)
	if len(s.api.got) != 1 || s.api.header[0].Get("Content-Type") != "application/x-www-form-urlencoded" ||
		s.api.bodies[0] != "email=a%40b.ge&metadata%5Bplan%5D=team" {
		t.Fatalf("sent %v %q %q", s.api.got, s.api.header[0].Get("Content-Type"), s.api.bodies)
	}
}

// A POST that may have been applied is not sent again, and the calls after
// it are not made; a PUT, which can be, is tried again until it lands.
func TestACallThatMayHaveBeenAppliedIsNotSentAgain(t *testing.T) {
	reset(t)
	s := calling(t, "POST", "PATCH", "PUT")
	s.api.answer = func(method, path string, n int) int {
		switch {
		case path == "/api/a":
			return http.StatusBadGateway
		case path == "/api/put" && n == 1:
			return http.StatusInternalServerError
		}
		return http.StatusOK
	}
	run := s.run(t, `export default function ({ actions }) {
  actions.call('crm', { method: 'POST', path: '/a', body: {} })
  actions.call('crm', { method: 'PATCH', path: '/b', body: {} })
}`)
	s.deliver(t, 3)
	if strings.Join(s.api.got, "|") != "POST /api/a?tenant=acme" {
		t.Fatalf("called %v, want the POST once and nothing after", s.api.got)
	}
	got := s.recorded(t, run)
	if d := got[0].Delivery; d.Status != connection.StatusFailed || !strings.Contains(d.Error, "may have been applied") || d.AnswerStatus != 502 {
		t.Fatalf("the POST: %+v", d)
	}
	if d := got[1].Delivery; d.Status != connection.StatusFailed || !strings.Contains(d.Error, "not made: the call before it, POST /a, failed") {
		t.Fatalf("the PATCH after it: %+v", d)
	}

	s.api.got = nil
	run = s.run(t, `export default function ({ actions }) {
  actions.call('crm', { method: 'PUT', path: '/put', body: { x: 1 } })
}`)
	s.deliver(t, 3)
	if len(s.api.got) != 2 {
		t.Fatalf("the PUT was called %d times, want twice: %v", len(s.api.got), s.api.got)
	}
	if d := s.recorded(t, run)[0].Delivery; d.Status != connection.StatusDelivered || d.Attempts != 2 {
		t.Fatalf("the PUT: %+v", d)
	}
}

// A call the connection or its owner won't take is refused in the run,
// saying why, and the others go ahead; a dry run calls nothing and shows
// each call as it would be made.
func TestACallIsRefusedWhatItsConnectionWontTake(t *testing.T) {
	reset(t)
	s := calling(t, "POST")
	cases := map[string]string{
		`{ method: 'DELETE', path: '/x' }`:                          "does not let scripts send",
		`{ method: 'POST', path: '/../../admin' }`:                  "leaves the address",
		`{ method: 'POST', body: {}, form: {} }`:                    "a body or a form",
		`{ method: 'POST', headers: { Authorization: 'x' } }`:       "credential",
		`{ method: 'POST', headers: { 'Content-Type': 'x' } }`:      "sets Content-Type itself",
		`{ method: 'POST', body: { big: 'x'.repeat(300 * 1024) } }`: "at most 256 KB",
	}
	for request, why := range cases {
		run := s.run(t, `export default function ({ actions }) { actions.call('crm', `+request+`) }`)
		if len(run.Actions) != 1 || run.Actions[0].Applied || !strings.Contains(run.Actions[0].Reason, why) {
			t.Errorf("%.60s: %+v, want refused: %s", request, run.Actions, why)
		}
	}
	if _, err := s.conns.Create(ctx(), s.owner, connection.Input{Name: "hook", Kind: connection.KindWebhook, URL: "https://hooks.example.com/x"}); err != nil {
		t.Fatal(err)
	}
	run := s.run(t, `export default function ({ actions }) { actions.call('hook', { method: 'POST' }) }`)
	if run.Actions[0].Applied || !strings.Contains(run.Actions[0].Reason, "actions.post") {
		t.Fatalf("a call to a webhook: %+v", run.Actions[0])
	}

	a := register(t, s.owner, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export default function ({ actions }) { actions.call('crm', { method: 'POST', path: '/contacts', query: { q: 1 }, body: { a: 1 } }) }`})
	res, err := s.runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	act := res.Outcomes[0].Actions[0]
	var shown connection.Call
	if err := json.Unmarshal(act.Payload, &shown); err != nil || !act.WouldApply || shown.Method != "POST" || shown.Path != "/contacts?q=1" {
		t.Fatalf("dry run: %+v (%s)", act, act.Payload)
	}
	s.deliver(t, 1)
	if len(s.api.got) != 0 {
		t.Fatalf("a dry run called: %v", s.api.got)
	}
}
