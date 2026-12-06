package automation_test

import (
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
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

const testSecretsKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

// posting sets up what a post needs: the connection service, a runner that
// posts through it, a destination on this machine, and a connection to it.
func posting(t *testing.T, switchedOn bool) (*automation.Runner, *connection.Service, *collected) {
	t.Helper()
	box, err := secrets.New(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	conns := connection.New(st, box)
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if switchedOn {
		if _, err := conns.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
			t.Fatal(err)
		}
	}
	got := &collected{}
	server := httptest.NewServer(got)
	t.Cleanup(server.Close)
	// Made in the store: management cannot make one to this machine, which
	// is the only destination a test has.
	sealed, _ := box.Seal([]byte(server.URL + "/hook"))
	if _, err := st.CreateConnection(ctx(), sqlcgen.CreateConnectionParams{
		ID: domain.NewID(), Name: "ops", Kind: connection.KindWebhook, UrlSealed: sealed,
		Host: "127.0.0.1", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		automation.WithConnections(conns))
	return r, conns, got
}

type collected struct {
	mu     sync.Mutex
	bodies []string
}

func (c *collected) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	c.bodies = append(c.bodies, string(body))
}

// deliverAll carries out every post waiting in the outbox.
func deliverAll(t *testing.T, conns *connection.Service) {
	t.Helper()
	w := outbox.New(st, []outbox.Consumer{
		connection.NewDeliverer(st, conns, connection.WithPrivateAddresses()),
	}, outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	if _, err := w.DrainOnce(ctx()); err != nil {
		t.Fatal(err)
	}
}

const postScript = `export default function ({ doc, actions }) {
	actions.post('ops', { text: doc.title + ' changed' })
}`

func TestAScriptPostsToAConnectionAfterItsRun(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")
	r, conns, got := posting(t, true)
	a := register(t, dana, automation.Input{Script: postScript})

	trigger := automation.Trigger{Type: "document.updated", At: time.Now().UTC(), Document: &doc, Actor: &dana}
	run, err := r.Run(ctx(), a, trigger)
	if err != nil {
		t.Fatal(err)
	}
	act := run.Actions[0]
	if run.Status != automation.StatusOK || !act.Applied || act.Delivery == nil || act.Delivery.Status != "queued" {
		t.Fatalf("run = %s, action %+v", run.Status, act)
	}
	if len(got.bodies) != 0 {
		t.Fatal("posted before the outbox carried it out")
	}

	deliverAll(t, conns)
	if len(got.bodies) != 1 || !strings.Contains(got.bodies[0], "Deploy Runbook changed") {
		t.Fatalf("sent %v", got.bodies)
	}
	runs, err := svc.Runs(ctx(), dana, a.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if d := runs[0].Actions[0].Delivery; d == nil || d.Status != "delivered" {
		t.Errorf("the run's record says %+v, want delivered", d)
	}
}

func TestAPostIsRefusedWhileConnectionsAreSwitchedOff(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")
	r, _, _ := posting(t, false)
	a := register(t, dana, automation.Input{Script: `export default function ({ actions }) {
		actions.post('ops', { n: 1 })
		actions.post('nowhere', { n: 2 })
	}`})

	run, err := r.Run(ctx(), a, automation.Trigger{Type: "document.updated", At: time.Now().UTC(), Document: &doc, Actor: &dana})
	if err != nil {
		t.Fatal(err)
	}
	for _, act := range run.Actions {
		if act.Applied || !strings.Contains(act.Reason, "switched off") {
			t.Errorf("while switched off: %+v", act)
		}
	}
	if !run.Failed() {
		t.Error("a run whose every post was refused did not count as failed")
	}
	rows, _ := st.DeliveriesForRuns(ctx(), []uuid.UUID{run.ID})
	if len(rows) != 0 {
		t.Errorf("%d deliveries queued", len(rows))
	}
}

// A dry run says it would post, and posts nothing; a run that rolls back
// takes its post with it.
func TestAPostIsTriedWithoutBeingSentAndUndoneWithItsRun(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Deploy Runbook")
	r, conns, got := posting(t, true)

	a := register(t, dana, automation.Input{Script: postScript})
	result, err := r.RunNow(ctx(), a, automation.ManualRun{Document: doc.ID.String(), DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if act := result.Outcomes[0].Actions[0]; !act.WouldApply || act.Target != "ops" || len(act.Payload) == 0 {
		t.Errorf("dry run: %+v", act)
	}
	deliverAll(t, conns)
	if len(got.bodies) != 0 {
		t.Fatal("a dry run posted")
	}

	// A tag that is no tag at all fails inside the transaction, after the
	// post was queued in it.
	broken := register(t, dana, automation.Input{Script: `export default function ({ actions }) {
		actions.post('ops', { n: 1 })
		actions.addTag('!!!')
	}`})
	run, err := r.Run(ctx(), broken, automation.Trigger{Type: "document.updated", At: time.Now().UTC(), Document: &doc, Actor: &dana})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusFailed || run.Actions[0].Applied || run.Actions[0].Delivery != nil {
		t.Fatalf("run = %s, post %+v", run.Status, run.Actions[0])
	}
	deliverAll(t, conns)
	if len(got.bodies) != 0 {
		t.Errorf("a run that rolled back posted: %v", got.bodies)
	}
	if rows, _ := st.DeliveriesForRuns(ctx(), []uuid.UUID{run.ID}); len(rows) != 0 {
		t.Errorf("a run that rolled back left %d deliveries", len(rows))
	}
}

// fireEndpoint answers a post as a Claude routine's fire endpoint does: with
// the session it started.
type fireEndpoint struct {
	collected
}

func (f *fireEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.collected.ServeHTTP(w, r)
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"type":"routine_fire","claude_code_session_id":"session_7","claude_code_session_url":"https://claude.ai/code/session_7"}`)
}

// A script that posts to a Claude routine starts a run of it, given the
// payload as its text, and the run's record links to the session it started.
func TestAScriptStartsAClaudeRoutineAndItsRunLinksTheSession(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Keycloak replaces Dex")
	_, conns, _ := posting(t, true)
	fire := &fireEndpoint{}
	server := httptest.NewServer(fire)
	t.Cleanup(server.Close)
	box, _ := secrets.New(testSecretsKey)
	sealed, _ := box.Seal([]byte(server.URL + "/v1/claude_code/routines/trig_1/fire"))
	header := "Authorization"
	token, _ := box.Seal([]byte("Bearer sk-ant-oat01-x"))
	if _, err := st.CreateConnection(ctx(), sqlcgen.CreateConnectionParams{
		ID: domain.NewID(), Name: "decision-check", Kind: connection.KindClaudeRoutine, UrlSealed: sealed,
		Host: "127.0.0.1", HeaderName: &header, HeaderSealed: token, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		automation.WithConnections(conns))
	a := register(t, dana, automation.Input{Script: `export default function ({ event, doc, actions }) {
		actions.post('decision-check', { page: doc.address, event: event.id })
	}`})

	run, err := r.Run(ctx(), a, automation.Trigger{Type: "document.created", At: time.Now().UTC(), Document: &doc, Actor: &dana})
	if err != nil || run.Status != automation.StatusOK || !run.Actions[0].Applied {
		t.Fatalf("run = %+v, %v", run, err)
	}
	deliverAll(t, conns)
	// The payload reaches the routine as text: its JSON, inside "text".
	if len(fire.bodies) != 1 || !strings.Contains(fire.bodies[0], `{\"page\":\"`+doc.Address.String()+`\"`) {
		t.Fatalf("sent %v", fire.bodies)
	}
	runs, err := svc.Runs(ctx(), dana, a.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if d := runs[0].Actions[0].Delivery; d == nil || d.Status != "delivered" || d.Link != "https://claude.ai/code/session_7" {
		t.Errorf("the run's record says %+v, want delivered with the session", d)
	}
}
