package automation_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
)

// A script's inputs export is asked what to read, CoDNA reads the sources as
// its owner may use them, and the default export acts on the answers
// (docs/adr/0025). The run's record keeps what each read answered; a dry run
// reads nothing and says what it would read.
func TestAScriptReadsItsSourcesBeforeItRuns(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	asked := make(chan string, 4)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.RawQuery
		fmt.Fprint(w, `{"campaigns": [{"name": "Autumn", "clicks": 120}, {"name": "Clinic", "clicks": 30}]}`)
	}))
	defer srv.Close()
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
	if _, err := conns.Create(ctx(), dana, connection.Input{Name: "ads", Kind: connection.KindHTTP, URL: srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		automation.WithConnections(conns))

	a := register(t, dana, automation.Input{
		Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export function inputs({ event }) {
  return {
    ads: source('ads', { path: '/stats', query: { day: event.at.slice(0, 10) } }),
    missing: source('nowhere', {}),
  }
}
export default function ({ inputs, actions }) {
  const total = inputs.ads.data.campaigns.reduce((n, c) => n + c.clicks, 0)
  actions.notify('me', 'clicks yesterday: ' + total + (inputs.missing.error ? ' (one source failed)' : ''))
}`,
	})
	at := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: at})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || len(run.Actions) != 1 ||
		run.Actions[0].Message != "clicks yesterday: 150 (one source failed)" || !run.Actions[0].Applied {
		t.Fatalf("run = %s %s, actions %+v", run.Status, run.Error, run.Actions)
	}
	if q := <-asked; q != "day=2026-10-28" {
		t.Errorf("the source was asked %q", q)
	}

	var inputs []map[string]any
	if err := json.Unmarshal(run.Inputs, &inputs); err != nil || len(inputs) != 2 {
		t.Fatalf("the run's inputs = %s (%v)", run.Inputs, err)
	}
	if inputs[0]["input"] != "ads" || inputs[0]["connection"] != "dana@codna.test/ads" || inputs[0]["error"] != nil ||
		!strings.Contains(fmt.Sprint(inputs[0]["answer"]), "Autumn") {
		t.Errorf("ads = %v", inputs[0])
	}
	if inputs[1]["input"] != "missing" || !strings.Contains(fmt.Sprint(inputs[1]["error"]), "no connection called") {
		t.Errorf("missing = %v", inputs[1])
	}

	// A dry run reads nothing: the script is told so, and its reads say
	// what they would be.
	tried, err := r.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	o := tried.Outcomes[0]
	if !strings.Contains(string(o.Reads), "a dry run reads nothing; it would read dana@codna.test/ads") {
		t.Errorf("dry run reads = %s", o.Reads)
	}
	if len(asked) != 0 {
		t.Error("a dry run read the source")
	}
	if o.Status == automation.StatusOK {
		t.Errorf("a dry run's script got data it cannot have had: %+v", o)
	}
}

// A large answer gets time to be parsed: without it, a 2 MB read would end the
// run at 500 ms, before the script began.
func TestABigAnswerGetsTimeToBeRead(t *testing.T) {
	if raceDetector {
		t.Skip("timed against the real limit, which the race detector's slowdown would exceed")
	}
	reset(t)
	dana := newActor(t, "dana")
	var body strings.Builder
	body.WriteString(`{"rows":[`)
	for i := 0; body.Len() < 2<<20; i++ {
		if i > 0 {
			body.WriteString(",")
		}
		fmt.Fprintf(&body, `{"campaign":"c%d","clicks":%d}`, i, i%100)
	}
	body.WriteString(`]}`)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, body.String())
	}))
	defer srv.Close()
	box, _ := secrets.New(testSecretsKey)
	conns := connection.New(st, box, connection.WithPrivateSources(true), connection.TestReader(srv.Client()))
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	if _, err := conns.Create(ctx(), mgmt, connection.Input{Name: "big", Kind: connection.KindHTTP, URL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), automation.WithConnections(conns))
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export function inputs() { return { big: source('big', {}) } }
export default function ({ inputs, actions }) { actions.log('rows ' + inputs.big.data.rows.length) }`})
	run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || !strings.HasPrefix(run.Logs, "rows ") {
		t.Fatalf("run = %s %s %q", run.Status, run.Error, run.Logs)
	}
}
