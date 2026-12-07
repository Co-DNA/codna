package connection_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

/* ------------------------------------ a person reads and sends, now -- */

// A person reads through a connection they may use, from their chat or their
// own AI tool (docs/adr/0050); nobody else does, management never, and an
// agent never through the instance's.
func TestAPersonReadsThroughAConnectionTheyMayUse(t *testing.T) {
	reset(t)
	on(t)
	members(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tasks": ["CAMP-1", "CAMP-2"]}`)
	}))
	defer srv.Close()
	box, _ := secrets.New(key)
	c := srv.Client()
	svc := connection.New(st, box, connection.WithPrivateSources(true), connection.TestReader(c), connection.WithSharing(sharing.New(st)))
	dana, erin, finn := person(t, "dana"), person(t, "erin"), person(t, "finn")
	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "tasks", Kind: connection.KindHTTP, URL: srv.URL + "/api"}); err != nil {
		t.Fatal(err)
	}

	a, err := svc.ReadAs(ctx(), dana, connection.ReadRequest{Source: "tasks", Path: "/mine"})
	if err != nil || string(a.Data) != `{"tasks": ["CAMP-1", "CAMP-2"]}` {
		t.Fatalf("dana read %+v, %v", a, err)
	}
	if _, err := svc.ReadAs(ctx(), erin, connection.ReadRequest{Source: "dana@codna.test/tasks"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("erin read dana's connection unshared: %v", err)
	}
	// Seeing a connection's pages is not using it.
	if _, err := svc.Share(ctx(), dana, "tasks", "erin@codna.test", connection.ShareSee); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReadAs(ctx(), erin, connection.ReadRequest{Source: "dana@codna.test/tasks"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("erin read it on a see share: %v", err)
	}
	if _, err := svc.Share(ctx(), dana, "tasks", "erin@codna.test", connection.ShareUse); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReadAs(ctx(), erin, connection.ReadRequest{Source: "dana@codna.test/tasks"}); err != nil {
		t.Errorf("erin, given use: %v", err)
	}
	if _, err := svc.ReadAs(ctx(), mgmt, connection.ReadRequest{Source: "tasks"}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("management read a connection: %v", err)
	}
	// A failed read says why.
	if _, err := svc.ReadAs(ctx(), finn, connection.ReadRequest{Source: "nothing"}); err == nil || !strings.Contains(err.Error(), "no connection called") {
		t.Errorf("a connection that is not there: %v", err)
	}

	// The instance's connections are for every person, never for an agent.
	stored(t, "hook", connection.KindWebhook, "http://127.0.0.1:9/x", "", true)
	bot := person(t, "bot")
	bot.Kind = domain.KindAgent
	if _, err := svc.SendNow(ctx(), bot, "hook", json.RawMessage(`{"text":"hi"}`)); err == nil || !strings.Contains(err.Error(), "agents never") {
		t.Errorf("an agent sent through the instance's connection: %v", err)
	}
	if _, err := svc.ReadAs(ctx(), finn, connection.ReadRequest{Source: "hook"}); err == nil || !strings.Contains(err.Error(), "send_to_connection") {
		t.Errorf("reading a webhook: %v", err)
	}
}

// A person sends a post, or a call its owner allows, now and once; the audit
// says so, without what was sent.
func TestAPersonSendsThroughAConnectionNowAndOnce(t *testing.T) {
	reset(t)
	on(t)
	members(t)
	var mu sync.Mutex
	var posts []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		posts = append(posts, string(body))
		mu.Unlock()
		if strings.Contains(string(body), "fail") {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer hook.Close()
	box, _ := secrets.New(key)
	poster := connection.New(st, box, connection.TestPrivateAddresses())
	stored(t, "campaigns", connection.KindSlack, hook.URL+"/slack", "", true)
	dana := person(t, "dana")

	sent, err := poster.SendNow(ctx(), dana, "campaigns", json.RawMessage(`"The March campaign is live."`))
	if err != nil || !sent.Delivered || sent.Kind != connection.KindSlack {
		t.Fatalf("sent %+v, %v", sent, err)
	}
	if len(posts) != 1 || posts[0] != `{"text":"The March campaign is live."}` {
		t.Errorf("slack got %v", posts)
	}
	// A failure is said, and nothing is sent again.
	sent, err = poster.SendNow(ctx(), dana, "campaigns", json.RawMessage(`"this will fail"`))
	if err != nil || sent.Delivered || !strings.Contains(sent.Reason, "it was not sent again") || len(posts) != 2 {
		t.Errorf("a failed post: %+v, %v (%d posts)", sent, err, len(posts))
	}
	if _, err := poster.SendNow(ctx(), dana, "campaigns", json.RawMessage(`42`)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a post Slack cannot take: %v", err)
	}

	// A call goes only with a method its owner allows.
	var called []string
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		called = append(called, r.Method+" "+r.URL.Path+" "+string(body))
		fmt.Fprint(w, `{"id": 7, "stage": "won"}`)
	}))
	defer api.Close()
	caller := reading(t, api)
	if _, err := caller.Create(ctx(), dana, connection.Input{Name: "crm", Kind: connection.KindHTTP, URL: api.URL + "/v3"}); err != nil {
		t.Fatal(err)
	}
	patch := json.RawMessage(`{"method":"PATCH","path":"/deals/7","body":{"stage":"won"}}`)
	if _, err := caller.SendNow(ctx(), dana, "crm", patch); err == nil || !strings.Contains(err.Error(), "its owner allows none") {
		t.Errorf("a call to a read-only connection: %v", err)
	}
	if _, err := caller.Update(ctx(), dana, "crm", connection.Change{Methods: &[]string{"PATCH"}}); err != nil {
		t.Fatal(err)
	}
	sent, err = caller.SendNow(ctx(), dana, "crm", patch)
	if err != nil || !sent.Delivered || sent.Status != 200 || sent.Method != "PATCH" || sent.Path != "/deals/7" || sent.Answer != `{"id": 7, "stage": "won"}` {
		t.Fatalf("the call: %+v, %v", sent, err)
	}
	if len(called) != 1 || called[0] != `PATCH /v3/deals/7 {"stage":"won"}` {
		t.Errorf("the API got %v", called)
	}
	if _, err := caller.SendNow(ctx(), mgmt, "crm", patch); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("management sent: %v", err)
	}

	rows, err := st.ListManagementAudit(ctx(), sqlcgen.ListManagementAuditParams{RowLimit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var sends int
	for _, a := range rows {
		if a.Action != "connection.send" {
			continue
		}
		sends++
		if bytes.Contains(a.Details, []byte("March")) || bytes.Contains(a.Details, []byte("won")) {
			t.Errorf("the audit holds what was sent: %s", a.Details)
		}
	}
	if sends != 3 {
		t.Errorf("%d sends audited, want 3", sends)
	}
}

// A read with a body is a POST, sent with the connection's secret, and the
// API cannot tell it from a write. So it needs what a call's POST needs: the
// owner allowing the method (docs/adr/0028). A run's reads and a person's
// own are held to it alike, and one a person makes now is in the audit,
// without what was sent.
func TestAReadWithABodyNeedsTheOwnersPOST(t *testing.T) {
	reset(t)
	on(t)
	members(t)
	var mu sync.Mutex
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		fmt.Fprint(w, `{"ok": true}`)
	}))
	defer srv.Close()
	box, _ := secrets.New(key)
	svc := connection.New(st, box, connection.WithPrivateSources(true), connection.TestReader(srv.Client()), connection.WithSharing(sharing.New(st)))
	dana := person(t, "dana")
	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "crm", Kind: connection.KindHTTP, URL: srv.URL + "/api"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "search", Kind: connection.KindHTTP, URL: srv.URL + "/api", Methods: []string{"POST"}}); err != nil {
		t.Fatal(err)
	}
	post := func(source string) connection.ReadRequest {
		return connection.ReadRequest{Source: source, Path: "/contacts", Method: "post", Body: json.RawMessage(`{"email":"x@acme.test"}`)}
	}

	if _, err := svc.ReadAs(ctx(), dana, post("crm")); err == nil || !strings.Contains(err.Error(), "its owner has not allowed POST") {
		t.Errorf("a POST read of a connection that is only read: %v", err)
	}
	if a := svc.Read(ctx(), dana, map[string]connection.ReadRequest{"x": post("crm")}, false)["x"]; !strings.Contains(a.Error, "its owner has not allowed POST") {
		t.Errorf("a run's POST read of it = %+v", a)
	}
	if len(got) != 0 {
		t.Fatalf("the API was sent %v", got)
	}
	if _, err := svc.ReadAs(ctx(), dana, connection.ReadRequest{Source: "crm", Path: "/contacts"}); err != nil {
		t.Errorf("a GET read of it: %v", err)
	}

	if a, err := svc.ReadAs(ctx(), dana, post("search")); err != nil || string(a.Data) != `{"ok": true}` {
		t.Fatalf("a POST read its owner allows: %+v, %v", a, err)
	}
	if want := []string{"GET /api/contacts ", `POST /api/contacts {"email":"x@acme.test"}`}; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the API was sent %q", got)
	}
	var n int
	var details string
	if err := st.Pool().QueryRow(ctx(), "SELECT count(*), coalesce(max(details::text), '') FROM management_audit WHERE action = 'connection.read'").Scan(&n, &details); err != nil {
		t.Fatal(err)
	}
	// Both POST reads a person made are there, the refused one too; the GET is not.
	if n != 2 || !strings.Contains(details, `"method": "POST"`) || strings.Contains(details, "x@acme.test") {
		t.Errorf("%d reads audited, the last as %s", n, details)
	}
}

// A query a person makes now, from their chat or their own AI tool, is in the
// audit: who, through which connection, whether it was answered and how many
// rows it gave. Never the statement or its parameters, which may name the
// people asked about. A run's reads are not there; its record keeps them.
func TestAQueryAPersonMakesNowIsAudited(t *testing.T) {
	reset(t)
	on(t)
	members(t)
	dsn, err := testdb.DSN("connection")
	if err != nil {
		t.Fatal(err)
	}
	svc := reading(t, nil)
	dana := person(t, "dana")
	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "db", Kind: connection.KindPostgres, URL: dsn}); err != nil {
		t.Fatal(err)
	}
	audited := func() (n int, last string) {
		t.Helper()
		err := st.Pool().QueryRow(ctx(), `SELECT count(*), coalesce((array_agg(details::text ORDER BY created_at DESC, id DESC))[1], '')
			FROM management_audit WHERE action = 'connection.read'`).Scan(&n, &last)
		if err != nil {
			t.Fatal(err)
		}
		return n, last
	}

	// A run's read is kept in the run's record, not here.
	if a := svc.Read(ctx(), dana, map[string]connection.ReadRequest{"x": {Source: "db", SQL: "select 1"}}, false)["x"]; a.Error != "" {
		t.Fatalf("a run's read = %+v", a)
	}
	if n, _ := audited(); n != 0 {
		t.Fatalf("%d reads audited after a run's", n)
	}

	a, err := svc.ReadAs(ctx(), dana, connection.ReadRequest{
		Source: "db", SQL: "select g, $1::text as who from generate_series(1, 3) g", Params: []any{"01024012345"},
	})
	if err != nil || a.Error != "" {
		t.Fatalf("a query = %+v, %v", a, err)
	}
	n, last := audited()
	if n != 1 {
		t.Fatalf("%d reads audited after one query", n)
	}
	var details map[string]any
	if err := json.Unmarshal([]byte(last), &details); err != nil {
		t.Fatal(err)
	}
	if details["connection"] != "dana@codna.test/db" || details["kind"] != "postgres" ||
		details["answered"] != true || details["rows"] != float64(3) || details["truncated"] != false {
		t.Errorf("audited as %s", last)
	}
	if strings.Contains(last, "generate_series") || strings.Contains(last, "01024012345") {
		t.Errorf("the audit keeps what was asked: %s", last)
	}

	// One that fails is there too, as not answered.
	if _, err := svc.ReadAs(ctx(), dana, connection.ReadRequest{Source: "db", SQL: "select * from no_such_table"}); err == nil {
		t.Fatal("a query of no table was answered")
	}
	if n, last := audited(); n != 2 || !strings.Contains(last, `"answered": false`) || strings.Contains(last, "no_such_table") {
		t.Errorf("%d reads audited, the last as %s", n, last)
	}
}
