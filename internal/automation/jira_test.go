package automation_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
)

/* ------------------------------------------------- a Jira source (0047) -- */

// A script reads every one of its owner's Jira issues in one source() and
// moves one by its status's name: the search is paged for it, the
// transition's id is looked up as the call is made, and the token appears
// nowhere in the run's record.
func TestAScriptReadsAllItsJiraIssuesAndMovesOne(t *testing.T) {
	reset(t)
	const token = "ATATT-jira-secret"
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("dana@acme.ge:"+token))
	var mu sync.Mutex
	var posted []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != basic {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case r.URL.Path == "/rest/api/3/myself":
			fmt.Fprint(w, `{"displayName":"Dana Beridze"}`)
		case r.URL.Path == "/rest/api/3/search/jql":
			from, _ := strconv.Atoi(fmt.Sprint(body["nextPageToken"]))
			var issues []string
			for i := from; i < from+100 && i < 295; i++ {
				issues = append(issues, fmt.Sprintf(`{"key":"NCL-%d","fields":{"summary":"Task","status":{"name":"In Progress","statusCategory":{"name":"In Progress"}}}}`, i+1))
			}
			next := from + len(issues)
			fmt.Fprintf(w, `{"issues":[%s],"isLast":%t,"nextPageToken":"%d"}`, strings.Join(issues, ","), next >= 295, next)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/transitions"):
			fmt.Fprint(w, `{"transitions":[{"id":"61","name":"Ready for test","to":{"name":"In Testing"}}]}`)
		case r.Method == http.MethodPost:
			raw, _ := json.Marshal(body)
			posted = append(posted, r.URL.Path+" "+string(raw))
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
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
	dana := newActor(t, "dana")
	if _, err := conns.Create(ctx(), dana, connection.Input{
		Name: "jira", Kind: connection.KindJira, URL: srv.URL, Email: "dana@acme.ge", Token: token, Methods: []string{"POST"},
	}); err != nil {
		t.Fatal(err)
	}
	s := callSetup{
		conns: conns, owner: dana,
		runner: automation.NewRunner(st, docs, shares, authSvc, rt,
			automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), automation.WithConnections(conns)),
	}
	run := s.run(t, `export function inputs() {
  return { mine: source('jira', { jql: 'assignee = currentUser()', max: 2000 }) }
}
export default function ({ inputs, actions }) {
  const m = inputs.mine
  actions.log(m.rows.length + ' of ' + m.total + ', truncated ' + m.truncated)
  actions.call('jira', { transition: { key: m.rows[18].key, to: 'In Testing' } })
}`)
	if run.Status != automation.StatusOK || !strings.Contains(run.Logs, "295 of 295, truncated false") {
		t.Fatalf("run = %s %s, logs %q, actions %+v", run.Status, run.Error, run.Logs, run.Actions)
	}
	s.deliver(t, 3)
	mu.Lock()
	got := strings.Join(posted, "\n")
	mu.Unlock()
	if got != `/rest/api/3/issue/NCL-19/transitions {"transition":{"id":"61"}}` {
		t.Errorf("posted %q", got)
	}
	runs, err := svc.Runs(ctx(), dana, run.AutomationID, 5)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs: %v", err)
	}
	recorded, _ := json.Marshal(runs)
	for _, secret := range []string{token, strings.TrimPrefix(basic, "Basic ")} {
		if strings.Contains(string(recorded), secret) {
			t.Fatal("the run's record holds the token")
		}
	}
}
