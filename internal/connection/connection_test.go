package connection_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/mail"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

const key = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

var (
	st      *store.Store
	svc     *connection.Service
	authSvc *auth.Service
	mgmt    = domain.Management(domain.AuthCLI, uuid.Nil)
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "connection")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping connection tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	box, err := secrets.New(key)
	if err != nil {
		panic(err)
	}
	svc = connection.New(s, box)
	authSvc = auth.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(ctx(), mgmt, name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatal(err)
	}
	a, err := authSvc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func on(t *testing.T) {
	t.Helper()
	if _, err := svc.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
}

func make1(t *testing.T, in connection.Input) connection.Connection {
	t.Helper()
	c, err := svc.Create(ctx(), mgmt, in)
	if err != nil {
		t.Fatalf("make %s: %v", in.Name, err)
	}
	return c
}

/* ------------------------------------------------- who makes, who sees -- */

// Only management makes, changes or removes a connection; each change is in
// its audit, and nothing secret is anywhere but sealed.
func TestOnlyManagementMakesAConnectionAndNothingSecretShows(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	secretURL := "https://hooks.slack.com/services/T0/B0/very-secret"

	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "x", URL: secretURL}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a person made a connection: %v", err)
	}
	c := make1(t, connection.Input{
		Name: "Slack-Ops", Kind: connection.KindSlack, URL: secretURL,
		HeaderName: "X-Token", HeaderValue: "header-secret",
		Description: "The #ops channel", Example: `"Deploy finished"`,
	})
	if c.Name != "slack-ops" || c.Host != "hooks.slack.com" || c.HeaderName != "X-Token" || !c.Enabled {
		t.Errorf("made = %+v", c)
	}
	if c.Call() != `actions.post('slack-ops', "Deploy finished")` {
		t.Errorf("call = %s", c.Call())
	}

	row, err := st.GetConnection(ctx(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(row.UrlSealed, []byte("very-secret")) || bytes.Contains(row.HeaderSealed, []byte("header-secret")) {
		t.Error("a secret is stored in the clear")
	}

	// The instance's connections are not a person's to change: to them it is
	// not there, under its name or its id.
	for _, change := range []func() error{
		func() error {
			_, err := svc.Update(ctx(), dana, "slack-ops", connection.Change{NoHeader: true})
			return err
		},
		func() error { return svc.Delete(ctx(), dana, c.ID.String()) },
	} {
		if err := change(); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("a person changed what management keeps: %v", err)
		}
	}
	if _, err := svc.SetCapability(ctx(), dana, connection.CapConnections, true); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person switched connections on: %v", err)
	}

	off := false
	if _, err := svc.Update(ctx(), mgmt, "slack-ops", connection.Change{Enabled: &off, NoHeader: true}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx(), mgmt, c.ID.String()); err != nil {
		t.Fatal(err)
	}

	audit, err := st.ListManagementAudit(ctx(), sqlcgen.ListManagementAuditParams{RowLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, a := range audit {
		actions = append(actions, a.Action)
		if bytes.Contains(a.Details, []byte("secret")) {
			t.Errorf("the audit holds a secret: %s", a.Details)
		}
	}
	for _, want := range []string{"connection.create", "connection.update", "connection.delete"} {
		if !strings.Contains(strings.Join(actions, " "), want) {
			t.Errorf("audit %v has no %s", actions, want)
		}
	}
}

// A person sees the connections a script of theirs could post to now: none
// while connections are switched off, and none switched off itself.
func TestAPersonSeesWhatTheirScriptsCouldPostTo(t *testing.T) {
	reset(t)
	dana := person(t, "dana")
	make1(t, connection.Input{Name: "ops", URL: "https://example.com/hook"})
	off := false
	make1(t, connection.Input{Name: "quiet", URL: "https://example.com/other", Enabled: &off})

	if list, err := svc.List(ctx(), dana); err != nil || len(list) != 0 {
		t.Fatalf("while switched off, a person sees %v (%v)", list, err)
	}
	on(t)
	list, err := svc.List(ctx(), dana)
	if err != nil || len(list) != 1 || list[0].Name != "ops" {
		t.Fatalf("switched on, a person sees %+v (%v)", list, err)
	}
	if all, _ := svc.List(ctx(), mgmt); len(all) != 2 {
		t.Errorf("management sees %d, want both", len(all))
	}

	// Email is switched on only where there are mail settings to send it
	// with; the model, only with a provider's key.
	if _, err := svc.SetCapability(ctx(), mgmt, connection.CapEmail, true); err == nil || !strings.Contains(err.Error(), "no mail settings") {
		t.Errorf("email was switched on without mail settings: %v", err)
	}
	settings, _ := mail.Parse("smtp://127.0.0.1:2525", "no-reply@codna.test")
	withMail := connection.New(st, nil, connection.WithMail(settings))
	caps, err := withMail.SetCapability(ctx(), mgmt, connection.CapEmail, true)
	if err != nil || !caps.Email || !caps.EmailReady {
		t.Errorf("with mail settings, email = %+v (%v)", caps, err)
	}
	if _, err := withMail.SetCapability(ctx(), mgmt, connection.CapModel, true); err == nil || !strings.Contains(err.Error(), "no model provider's key") {
		t.Errorf("the model was switched on without a key: %v", err)
	}
	keyed := connection.New(st, nil, connection.WithModelKeys(func(context.Context) bool { return true }))
	if caps, err := keyed.SetCapability(ctx(), mgmt, connection.CapModel, true); err != nil || !caps.Model {
		t.Errorf("with a key, model = %+v (%v)", caps, err)
	}
}

func TestAConnectionIsRefusedWhatCannotWork(t *testing.T) {
	reset(t)
	for name, in := range map[string]connection.Input{
		"a name with spaces":  {Name: "slack ops", URL: "https://example.com"},
		"plain http":          {Name: "a", URL: "http://example.com/hook"},
		"loopback":            {Name: "a", URL: "https://127.0.0.1/hook"},
		"a private address":   {Name: "a", URL: "https://10.1.2.3/hook"},
		"metadata":            {Name: "a", URL: "https://169.254.169.254/latest"},
		"localhost":           {Name: "a", URL: "https://localhost:8080/"},
		"an unknown kind":     {Name: "a", Kind: "smtp", URL: "https://example.com"},
		"a header CoDNA sets": {Name: "a", URL: "https://example.com", HeaderName: "Content-Type", HeaderValue: "x"},
		"a header no value":   {Name: "a", URL: "https://example.com", HeaderName: "X-Token"},
		"an example not JSON": {Name: "a", URL: "https://example.com", Example: "{text: hi}"},
		"slack takes no list": {Name: "a", Kind: connection.KindSlack, URL: "https://example.com", Example: "[1]"},
		"a routine elsewhere": {Name: "a", Kind: connection.KindClaudeRoutine, URL: "https://example.com/v1/claude_code/routines/trig_1/fire", HeaderValue: "t"},
		"not a fire URL":      {Name: "a", Kind: connection.KindClaudeRoutine, URL: "https://api.anthropic.com/v1/messages", HeaderValue: "t"},
		"a fire URL, a query": {Name: "a", Kind: connection.KindClaudeRoutine, URL: routineURL + "?x=1", HeaderValue: "t"},
		"a routine, no token": {Name: "a", Kind: connection.KindClaudeRoutine, URL: routineURL},
		"a token as X-Token":  {Name: "a", Kind: connection.KindClaudeRoutine, URL: routineURL, HeaderName: "X-Token", HeaderValue: "t"},
		"a token with spaces": {Name: "a", Kind: connection.KindClaudeRoutine, URL: routineURL, HeaderValue: "Bearer a b"},
	} {
		if _, err := svc.Create(ctx(), mgmt, in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v, want it refused", name, err)
		}
	}
	keyless := connection.New(st, nil)
	if _, err := keyless.Create(ctx(), mgmt, connection.Input{Name: "a", URL: "https://example.com"}); err == nil ||
		!strings.Contains(err.Error(), "CODNA_SECRETS_KEY") {
		t.Errorf("without a key: %v", err)
	}
}

func TestWhatAPostSends(t *testing.T) {
	cases := []struct {
		kind, payload, want, reason string
	}{
		{connection.KindWebhook, `{"a":1}`, `{"a":1}`, ""},
		{connection.KindSlack, `"Deploy done"`, `{"text":"Deploy done"}`, ""},
		{connection.KindSlack, `{"blocks":[]}`, `{"blocks":[]}`, ""},
		{connection.KindSlack, `3`, "", "Slack takes a message"},
		{connection.KindWebhook, `null`, "", "needs a payload"},
		{connection.KindClaudeRoutine, `"Check wiki:decisions/x"`, `{"text":"Check wiki:decisions/x"}`, ""},
		{connection.KindClaudeRoutine, `{"page": "wiki:x"}`, `{"text":"{\"page\": \"wiki:x\"}"}`, ""},
		{connection.KindClaudeRoutine, `[1, 2]`, `{"text":"[1, 2]"}`, ""},
		{connection.KindWebhook, `"` + strings.Repeat("x", connection.MaxPayloadBytes) + `"`, "", "at most 64 KB"},
	}
	for _, c := range cases {
		body, reason := connection.Body(c.kind, json.RawMessage(c.payload))
		if string(body) != c.want || !strings.Contains(reason, c.reason) {
			t.Errorf("Body(%s, %.20s) = %s, %q", c.kind, c.payload, body, reason)
		}
	}
}

func TestOnlyPublicAddressesArePostedTo(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.0.0.5": false, "172.20.1.1": false, "192.168.1.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "::1": false,
		"fe80::1": false, "fd00::1": false, "224.0.0.1": false,
	} {
		if got := connection.Public(net.ParseIP(addr)); got != want {
			t.Errorf("Public(%s) = %v, want %v", addr, got, want)
		}
	}
}

const routineURL = "https://api.anthropic.com/v1/claude_code/routines/trig_01ABCDEFGHJKLMNOPQRSTUVW/fire"

// A Claude routine is made from the Fire URL and the token its API trigger
// shows. The token goes as a bearer token, given with "Bearer " or without,
// and a routine cannot be left without one.
func TestAClaudeRoutineIsMadeFromItsFireURLAndToken(t *testing.T) {
	reset(t)
	c := make1(t, connection.Input{
		Name: "decision-check", Kind: connection.KindClaudeRoutine, URL: routineURL, HeaderValue: "sk-ant-oat01-secret",
	})
	if c.Host != "api.anthropic.com" || c.HeaderName != "Authorization" || c.Call() != `actions.post('decision-check', '…')` {
		t.Errorf("made = %+v, call %s", c, c.Call())
	}
	box, _ := secrets.New(key)
	row, _ := st.GetConnection(ctx(), c.ID)
	if value, err := box.Open(row.HeaderSealed); err != nil || string(value) != "Bearer sk-ant-oat01-secret" {
		t.Errorf("the header holds %q, %v", value, err)
	}
	if bytes.Contains(row.HeaderSealed, []byte("secret")) {
		t.Error("the token is stored in the clear")
	}
	twice := make1(t, connection.Input{
		Name: "said-bearer", Kind: connection.KindClaudeRoutine, URL: routineURL, HeaderName: "authorization", HeaderValue: "Bearer sk-ant-oat01-x",
	})
	row, _ = st.GetConnection(ctx(), twice.ID)
	if value, _ := box.Open(row.HeaderSealed); string(value) != "Bearer sk-ant-oat01-x" {
		t.Errorf("given with Bearer, the header holds %q", value)
	}

	for name, ch := range map[string]connection.Change{
		"no token":           {NoHeader: true},
		"another header":     {HeaderName: ptr("X-Token")},
		"somewhere else":     {URL: ptr("https://hooks.example.com/fire")},
		"an empty new one":   {HeaderValue: ptr("  ")},
		"another endpoint":   {URL: ptr("https://api.anthropic.com/v1/claude_code/routines/trig_1/run")},
		"a token, two words": {HeaderValue: ptr("one two")},
	} {
		if _, err := svc.Update(ctx(), mgmt, "decision-check", ch); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v, want it refused", name, err)
		}
	}
	if _, err := svc.Update(ctx(), mgmt, "decision-check", connection.Change{HeaderValue: ptr("sk-ant-oat01-new")}); err != nil {
		t.Fatalf("a new token: %v", err)
	}
	row, _ = st.GetConnection(ctx(), c.ID)
	if value, _ := box.Open(row.HeaderSealed); string(value) != "Bearer sk-ant-oat01-new" {
		t.Errorf("after a new token the header holds %q", value)
	}
}

/* --------------------------------------------------------------- delivery -- */

// receiver is a destination: it records what it was sent, and answers with
// the codes it is given in turn.
type receiver struct {
	mu      sync.Mutex
	bodies  []string
	headers []http.Header
	paths   []string
	codes   []int
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	body, _ := io.ReadAll(req.Body)
	r.bodies = append(r.bodies, string(body))
	r.headers = append(r.headers, req.Header.Clone())
	r.paths = append(r.paths, req.URL.Path)
	code := http.StatusOK
	if len(r.codes) > 0 {
		code, r.codes = r.codes[0], r.codes[1:]
	}
	w.WriteHeader(code)
	fmt.Fprint(w, "said so")
}

// queued makes a connection to url and one post to it, as a run would, and
// answers the event that carries it.
func queued(t *testing.T, name, kind, url, payload string) (outbox.Event, uuid.UUID) {
	t.Helper()
	// Made straight in the store: Create refuses a destination on this
	// machine, which is the only one a test has.
	box, _ := secrets.New(key)
	sealed, _ := box.Seal([]byte(url))
	header := "X-Token"
	sealedHeader, _ := box.Seal([]byte("header-secret"))
	if kind == connection.KindClaudeRoutine {
		header = "Authorization"
		sealedHeader, _ = box.Seal([]byte("Bearer sk-ant-oat01-secret"))
	}
	row, err := st.CreateConnection(ctx(), sqlcgen.CreateConnectionParams{
		ID: domain.NewID(), Name: name, Kind: kind, UrlSealed: sealed, Host: "127.0.0.1",
		HeaderName: &header, HeaderSealed: sealedHeader, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Anyone's script may use the instance's connections.
	conn, reason := svc.Usable(ctx(), domain.Actor{ID: domain.NewID()}, name)
	if reason != "" {
		t.Fatalf("usable: %s", reason)
	}
	if conn.ID != row.ID {
		t.Fatal("a different connection")
	}
	body, reason := connection.Body(kind, json.RawMessage(payload))
	if reason != "" {
		t.Fatal(reason)
	}
	auto := automationFor(t)
	run := domain.NewID()
	if err := connection.Queue(ctx(), st.Queries, auto, run, 0, conn, body); err != nil {
		t.Fatal(err)
	}
	events, err := st.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
		MaxAttempts: 10, BatchSize: 10, WorkerID: ptr("test"), Lease: outboxLease(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.EventType == connection.EventDelivery {
			return outbox.Event{ID: e.ID, Type: e.EventType, SubjectID: e.SubjectID, Attempts: e.Attempts}, *e.SubjectID
		}
	}
	t.Fatal("no delivery event was written")
	return outbox.Event{}, uuid.Nil
}

func TestAPostIsDeliveredAsItsKindSaysWithItsHeader(t *testing.T) {
	reset(t)
	on(t)
	rcv := &receiver{}
	server := httptest.NewServer(rcv)
	defer server.Close()
	d := connection.NewDeliverer(st, svc, connection.WithPrivateAddresses())

	ev, id := queued(t, "slack-ops", connection.KindSlack, server.URL+"/services/secret-path", `"Deploy finished"`)
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatal(err)
	}
	var sent map[string]string
	if len(rcv.bodies) != 1 || json.Unmarshal([]byte(rcv.bodies[0]), &sent) != nil || sent["text"] != "Deploy finished" || len(sent) != 1 {
		t.Fatalf("sent %v", rcv.bodies)
	}
	if rcv.headers[0].Get("X-Token") != "header-secret" || rcv.headers[0].Get("Content-Type") != "application/json" {
		t.Errorf("headers %v", rcv.headers[0])
	}
	row, _ := st.GetDelivery(ctx(), id)
	if row.Status != connection.StatusDelivered || row.FinishedAt == nil {
		t.Errorf("delivery = %+v", row)
	}
	// Handled again -- the outbox is at least once -- it is not sent twice.
	if err := d.Handle(ctx(), ev); err != nil || len(rcv.bodies) != 1 {
		t.Errorf("a second handling sent it again: %d posts, %v", len(rcv.bodies), err)
	}
}

func TestAPostIsTriedAgainOnlyWhenThatCouldHelp(t *testing.T) {
	reset(t)
	on(t)
	rcv := &receiver{codes: []int{http.StatusBadGateway, http.StatusBadGateway, http.StatusBadRequest}}
	server := httptest.NewServer(rcv)
	defer server.Close()
	d := connection.NewDeliverer(st, svc, connection.WithPrivateAddresses(), connection.WithMaxAttempts(2))

	ev, id := queued(t, "hook", connection.KindWebhook, server.URL+"/secret-path", `{"n":1}`)
	err := d.Handle(ctx(), ev)
	if err == nil {
		t.Fatal("a 502 was taken as delivered")
	}
	if strings.Contains(err.Error(), "secret-path") {
		t.Errorf("the error names the URL: %v", err)
	}
	if row, _ := st.GetDelivery(ctx(), id); row.Status != connection.StatusQueued || row.LastError == nil {
		t.Errorf("after a 502: %+v", row)
	}
	// The last attempt gives up, and says why.
	ev.Attempts = 2
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatalf("the last attempt asked for another: %v", err)
	}
	if row, _ := st.GetDelivery(ctx(), id); row.Status != connection.StatusFailed || !strings.Contains(*row.LastError, "502") {
		t.Errorf("after the last attempt: %+v", row)
	}

	// A refusal is not tried again: it would be refused again.
	ev, id = queued(t, "hook2", connection.KindWebhook, server.URL+"/x", `{"n":2}`)
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatalf("a 400 was tried again: %v", err)
	}
	row, _ := st.GetDelivery(ctx(), id)
	if row.Status != connection.StatusFailed || !strings.Contains(*row.LastError, "400, said so") {
		t.Errorf("after a 400: %+v (%s)", row, deref(row.LastError))
	}
}

// What changed after a post was queued and before it was sent is honoured:
// connections switched off, or its connection removed.
func TestAPostQueuedBeforeAChangeDoesNotGo(t *testing.T) {
	reset(t)
	on(t)
	rcv := &receiver{}
	server := httptest.NewServer(rcv)
	defer server.Close()
	d := connection.NewDeliverer(st, svc, connection.WithPrivateAddresses())

	ev, id := queued(t, "hook", connection.KindWebhook, server.URL, `{"n":1}`)
	if _, err := svc.SetCapability(ctx(), mgmt, connection.CapConnections, false); err != nil {
		t.Fatal(err)
	}
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatal(err)
	}
	if row, _ := st.GetDelivery(ctx(), id); row.Status != connection.StatusFailed || !strings.Contains(*row.LastError, "switched off") {
		t.Errorf("switched off: %+v", row)
	}

	on(t)
	ev, id = queued(t, "hook2", connection.KindWebhook, server.URL, `{"n":2}`)
	if err := svc.Delete(ctx(), mgmt, "hook2"); err != nil {
		t.Fatal(err)
	}
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatal(err)
	}
	if row, _ := st.GetDelivery(ctx(), id); row.Status != connection.StatusFailed || !strings.Contains(*row.LastError, "removed") {
		t.Errorf("removed: %+v", row)
	}
	if len(rcv.bodies) != 0 {
		t.Errorf("%d posts went anyway", len(rcv.bodies))
	}
}

// Left as it ships, a deliverer does not post to this machine, whatever the
// name resolves to, and says so without the URL.
func TestADelivererPostsToNoPrivateAddress(t *testing.T) {
	reset(t)
	on(t)
	rcv := &receiver{}
	server := httptest.NewServer(rcv)
	defer server.Close()
	d := connection.NewDeliverer(st, svc)

	ev, id := queued(t, "inside", connection.KindWebhook, server.URL+"/secret-path", `{"n":1}`)
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatalf("refused, it was tried again: %v", err)
	}
	row, _ := st.GetDelivery(ctx(), id)
	if row.Status != connection.StatusFailed || !strings.Contains(*row.LastError, "public addresses") ||
		strings.Contains(*row.LastError, "secret-path") {
		t.Errorf("delivery = %+v (%s)", row, deref(row.LastError))
	}
	if len(rcv.bodies) != 0 {
		t.Error("it posted to a private address")
	}

	// Named by a name, the address the name led to is not said: what names
	// inside the hosting network resolve to is not the script owner's.
	_, port, _ := strings.Cut(strings.TrimPrefix(server.URL, "http://"), ":")
	ev, id = queued(t, "inside-by-name", connection.KindWebhook, "http://localhost:"+port+"/x", `{"n":1}`)
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatalf("refused, it was tried again: %v", err)
	}
	row, _ = st.GetDelivery(ctx(), id)
	if row.LastError == nil || !strings.Contains(*row.LastError, "public addresses") ||
		strings.Contains(*row.LastError, "127.0.0.1") || strings.Contains(*row.LastError, "::1") {
		t.Errorf("refused by name: %s", deref(row.LastError))
	}
}

// routine is a Claude routine's fire endpoint: it answers the codes it is
// given in turn, and a fire it takes with the session it started.
type routine struct {
	receiver
	fired int
}

func (r *routine) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	code := http.StatusOK
	if len(r.codes) > 0 {
		code, r.codes = r.codes[0], r.codes[1:]
	}
	body, _ := io.ReadAll(req.Body)
	r.bodies = append(r.bodies, string(body))
	r.headers = append(r.headers, req.Header.Clone())
	if code == http.StatusOK {
		r.fired++
	}
	n := r.fired
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if code == http.StatusOK {
		fmt.Fprintf(w, `{"type":"routine_fire","claude_code_session_id":"session_%d","claude_code_session_url":"https://claude.ai/code/session_%d"}`, n, n)
		return
	}
	fmt.Fprint(w, `{"type":"error","error":{"type":"api_error","message":"said so"}}`)
}

// A post to a Claude routine goes with its token and the version of the
// endpoint, its payload as the run's text, and the delivery keeps the link to
// the session it started.
func TestAPostStartsAClaudeRoutineAndKeepsItsSession(t *testing.T) {
	reset(t)
	on(t)
	fire := &routine{}
	server := httptest.NewServer(fire)
	defer server.Close()
	d := connection.NewDeliverer(st, svc, connection.WithPrivateAddresses())

	ev, id := queued(t, "decision-check", connection.KindClaudeRoutine, server.URL+"/v1/claude_code/routines/trig_1/fire",
		`{"page": "wiki:decisions/x", "event": "e1"}`)
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatal(err)
	}
	var sent map[string]string
	if len(fire.bodies) != 1 || json.Unmarshal([]byte(fire.bodies[0]), &sent) != nil ||
		sent["text"] != `{"page": "wiki:decisions/x", "event": "e1"}` || len(sent) != 1 {
		t.Fatalf("sent %v", fire.bodies)
	}
	h := fire.headers[0]
	if h.Get("Authorization") != "Bearer sk-ant-oat01-secret" || h.Get("anthropic-version") != "2023-06-01" ||
		h.Get("anthropic-beta") == "" || h.Get("Content-Type") != "application/json" {
		t.Errorf("headers %v", h)
	}
	row, _ := st.GetDelivery(ctx(), id)
	if row.Status != connection.StatusDelivered || row.Link == nil || *row.Link != "https://claude.ai/code/session_1" {
		t.Errorf("delivery = %+v (link %s)", row, deref(row.Link))
	}
}

// Every post that gets to a routine may start a run, so one is posted again
// only when the endpoint said it started nothing: a 429, 500 or 503. Any
// other trouble after it got there fails at once, saying why.
func TestAPostToAClaudeRoutineIsNeverSentTwiceWhenItMayHaveStartedARun(t *testing.T) {
	reset(t)
	on(t)
	fire := &routine{receiver: receiver{codes: []int{
		http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusOK,
		http.StatusBadGateway,
		http.StatusGatewayTimeout,
	}}}
	server := httptest.NewServer(fire)
	defer server.Close()
	d := connection.NewDeliverer(st, svc, connection.WithPrivateAddresses(), connection.WithMaxAttempts(5))
	url := server.URL + "/v1/claude_code/routines/trig_1/fire"

	ev, id := queued(t, "r1", connection.KindClaudeRoutine, url, `"go"`)
	for attempt := int32(1); attempt <= 3; attempt++ {
		ev.Attempts = attempt
		if err := d.Handle(ctx(), ev); err == nil {
			t.Fatalf("attempt %d: an answer that started nothing was not tried again", attempt)
		}
	}
	ev.Attempts = 4
	if err := d.Handle(ctx(), ev); err != nil {
		t.Fatal(err)
	}
	if row, _ := st.GetDelivery(ctx(), id); row.Status != connection.StatusDelivered || deref(row.Link) != "https://claude.ai/code/session_1" {
		t.Errorf("after 503, 429, 500 and a 200: %+v", row)
	}

	for _, name := range []string{"r2", "r3"} {
		ev, id := queued(t, name, connection.KindClaudeRoutine, url, `"go"`)
		if err := d.Handle(ctx(), ev); err != nil {
			t.Fatalf("%s: a post that may have started a run was tried again: %v", name, err)
		}
		row, _ := st.GetDelivery(ctx(), id)
		if row.Status != connection.StatusFailed || !strings.Contains(deref(row.LastError), "may have started a run") {
			t.Errorf("%s: %+v (%s)", name, row, deref(row.LastError))
		}
	}
	if fire.fired != 1 {
		t.Errorf("%d runs started, want 1", fire.fired)
	}
}

// A test post to a routine starts a run as any post does, and says which.
func TestATestPostToAClaudeRoutineSaysTheRunItStarted(t *testing.T) {
	reset(t)
	fire := &routine{}
	server := httptest.NewServer(fire)
	defer server.Close()
	box, _ := secrets.New(key)
	local := connection.New(st, box, connection.TestPrivateAddresses())
	stored(t, "decision-check", connection.KindClaudeRoutine, server.URL+"/v1/claude_code/routines/trig_1/fire", "", true)

	res, err := local.Test(ctx(), mgmt, "decision-check")
	if err != nil || !res.Delivered || res.Link != "https://claude.ai/code/session_1" {
		t.Fatalf("test = %+v, %v", res, err)
	}
	var sent map[string]string
	if json.Unmarshal([]byte(fire.bodies[0]), &sent); !strings.HasPrefix(sent["text"], "A test post from CoDNA") || len(sent) != 1 {
		t.Errorf("sent %s", fire.bodies[0])
	}
}

/* ---------------------------------------------------------------- helpers -- */

// automationFor makes an automation for a delivery to belong to.
func automationFor(t *testing.T) uuid.UUID {
	t.Helper()
	dana := person(t, "owner-"+uuid.NewString()[:8])
	row, err := st.CreateAutomation(ctx(), sqlcgen.CreateAutomationParams{
		ID: domain.NewID(), Name: "posts", Kind: sqlcgen.AutomationKindEvent,
		TriggerEvents: []string{"document.created"}, Scope: []byte(`{}`), Timezone: "UTC",
		Script: "export default function () {}", ScriptHash: []byte("x"), OwnerID: dana.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	return row.ID
}

func ptr(s string) *string { return &s }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func outboxLease() pgtype.Interval {
	return pgtype.Interval{Microseconds: time.Minute.Microseconds(), Valid: true}
}

/* -------------------------------------------------------------- a test -- */

// stored makes a connection to this machine straight in the store: Create
// refuses it, and a test has nowhere else to post.
func stored(t *testing.T, name, kind, url, example string, enabled bool) {
	t.Helper()
	box, _ := secrets.New(key)
	sealed, _ := box.Seal([]byte(url))
	if _, err := st.CreateConnection(ctx(), sqlcgen.CreateConnectionParams{
		ID: domain.NewID(), Name: name, Kind: kind, UrlSealed: sealed, Host: "127.0.0.1",
		Example: example, Enabled: enabled,
	}); err != nil {
		t.Fatal(err)
	}
}

// A test post lands now, posting switched on or not, connection on or not:
// the example when there is one, a line saying it is a test when there is
// not. A refusal is answered in the destination's words.
func TestATestPostSaysWhetherItLands(t *testing.T) {
	reset(t)
	rcv := &receiver{codes: []int{http.StatusOK, http.StatusOK, http.StatusNotFound}}
	server := httptest.NewServer(rcv)
	defer server.Close()
	box, _ := secrets.New(key)
	local := connection.New(st, box, connection.TestPrivateAddresses())

	stored(t, "slack-ops", connection.KindSlack, server.URL+"/slack", "", false)
	stored(t, "hook", connection.KindWebhook, server.URL+"/hook", `{"n": 1}`, true)

	res, err := local.Test(ctx(), mgmt, "slack-ops")
	if err != nil || !res.Delivered {
		t.Fatalf("slack-ops: %+v, %v", res, err)
	}
	var sent map[string]string
	if json.Unmarshal([]byte(rcv.bodies[0]), &sent); !strings.Contains(sent["text"], "test post from CoDNA") {
		t.Errorf("slack-ops was sent %s", rcv.bodies[0])
	}
	if res, _ := local.Test(ctx(), mgmt, "hook"); !res.Delivered || !strings.Contains(rcv.bodies[1], `"n"`) {
		t.Errorf("hook: %+v, sent %s", res, rcv.bodies[1])
	}
	res, err = local.Test(ctx(), mgmt, "hook")
	if err != nil || res.Delivered || !strings.Contains(res.Reason, "404, said so") {
		t.Errorf("a refused test: %+v, %v", res, err)
	}

	dana := person(t, "dana")
	if _, err := local.Test(ctx(), dana, "hook"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a person sent a test post to the instance's: %v", err)
	}
	audit, _ := st.ListManagementAudit(ctx(), sqlcgen.ListManagementAuditParams{RowLimit: 10})
	tests := 0
	for _, a := range audit {
		if a.Action == "connection.test" {
			tests++
		}
	}
	if tests != 3 {
		t.Errorf("%d test posts in the audit, want 3", tests)
	}

	// As shipped, it does not post to this machine either.
	if res, _ := svc.Test(ctx(), mgmt, "hook"); res.Delivered || !strings.Contains(res.Reason, "public addresses") {
		t.Errorf("as shipped: %+v", res)
	}
}

/* ------------------------------------------------------------- its health -- */

// A connection's health counts its posts over the last week and says when the
// last landed and the last failed, and why, to management alone. What a
// destination answered stays out unless it is a short code: it can echo what
// was posted.
func TestHealthCountsPostsAndKeepsWhatWasPostedOut(t *testing.T) {
	reset(t)
	quiet := make1(t, connection.Input{Name: "quiet", Kind: connection.KindWebhook, URL: "https://hooks.example.com/q"})
	busy := make1(t, connection.Input{Name: "busy", Kind: connection.KindSlack, URL: "https://hooks.slack.com/services/T/B/x"})
	echo := make1(t, connection.Input{Name: "echo", Kind: connection.KindWebhook, URL: "https://hooks.example.com/e"})
	auto := automationFor(t)

	post := func(c connection.Connection, status, reason string, age time.Duration) {
		t.Helper()
		id, run := domain.NewID(), domain.NewID()
		if err := st.CreateDelivery(ctx(), sqlcgen.CreateDeliveryParams{
			ID: id, AutomationID: auto, RunID: run, ActionIndex: 0, ConnectionID: &c.ID,
			Connection: c.Name, Payload: []byte(`{"text":"Zephyr salary review"}`),
		}); err != nil {
			t.Fatal(err)
		}
		if status != connection.StatusQueued {
			var why *string
			if reason != "" {
				why = &reason
			}
			if err := st.FinishDelivery(ctx(), sqlcgen.FinishDeliveryParams{ID: id, Status: status, Attempts: 1, LastError: why}); err != nil {
				t.Fatal(err)
			}
		}
		// Back-dated by its age, as if it were posted then.
		if _, err := st.Pool().Exec(ctx(),
			`UPDATE automation_deliveries SET created_at = now() - $2::interval,
			        finished_at = CASE WHEN finished_at IS NULL THEN NULL ELSE now() - $2::interval END
			  WHERE id = $1`, id, fmt.Sprintf("%d seconds", int(age.Seconds()))); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	post(busy, connection.StatusFailed, "it answered 500; trying again later", 10*day) // before the week
	post(busy, connection.StatusDelivered, "", 10*day)
	post(busy, connection.StatusDelivered, "", 3*day)
	post(busy, connection.StatusFailed, "it refused the post: 404, no_service", 2*day)
	post(busy, connection.StatusDelivered, "", day)
	post(busy, connection.StatusQueued, "", time.Minute)
	post(echo, connection.StatusDelivered, "", 2*day)
	post(echo, connection.StatusFailed, `it refused the post: 400, {"error":"bad","got":{"text":"Zephyr salary review"}}`, day)

	// A person reads only their own connections' health; these are the
	// instance's.
	if theirs, err := svc.Health(ctx(), person(t, "dana")); err != nil || len(theirs) != 0 {
		t.Errorf("a person read the instance's connections' health: %v (%v)", theirs, err)
	}
	health, err := svc.Health(ctx(), mgmt)
	if err != nil {
		t.Fatal(err)
	}

	if h := health[quiet.ID]; h.Delivered != 0 || h.Failed != 0 || h.Queued != 0 || h.LastDeliveredAt != nil || h.LastFailedAt != nil || h.Failing() {
		t.Errorf("quiet = %+v, want nothing", h)
	}

	b := health[busy.ID]
	if b.Delivered != 2 || b.Failed != 1 || b.Queued != 1 {
		t.Errorf("busy counted %d delivered, %d failed, %d queued; want 2, 1, 1 over the week", b.Delivered, b.Failed, b.Queued)
	}
	if b.LastFailure != "it refused the post: 404, no_service" {
		t.Errorf("busy's last failure = %q, want Slack's code kept", b.LastFailure)
	}
	if b.LastDeliveredAt == nil || time.Since(*b.LastDeliveredAt) > day+time.Hour || b.Failing() {
		t.Errorf("busy landed a post a day ago, after its failure: last delivered %v, failing %v", b.LastDeliveredAt, b.Failing())
	}
	if since := time.Since(b.Since); since < connection.HealthWindow-time.Minute || since > connection.HealthWindow+time.Minute {
		t.Errorf("counted since %v ago, want %v", since, connection.HealthWindow)
	}

	e := health[echo.ID]
	if !e.Failing() || e.Delivered != 1 || e.Failed != 1 {
		t.Errorf("echo = %+v, want failing since its last post", e)
	}
	if e.LastFailure != "it refused the post: 400" {
		t.Errorf("echo's last failure = %q, want it to end at the status", e.LastFailure)
	}
	raw, _ := json.Marshal(health)
	if strings.Contains(string(raw), "Zephyr") {
		t.Errorf("health holds what was posted: %s", raw)
	}
}

/* ------------------------------------------------------------ what uses it -- */

// What uses a connection is the automations whose script names it in quotes,
// or that posted to it this week, counted by whose they are; never what they
// are called or say. Removing it records how many it left without.
func TestWhatUsesAConnectionIsCountedByWhoseItIs(t *testing.T) {
	reset(t)
	c := make1(t, connection.Input{Name: "slack-ops", Kind: connection.KindSlack, URL: "https://hooks.slack.com/services/T/B/x"})
	make1(t, connection.Input{Name: "slack", Kind: connection.KindSlack, URL: "https://hooks.slack.com/services/T/B/y"})
	dana, erin, frank := person(t, "dana"), person(t, "erin"), person(t, "frank")

	automation := func(owner domain.Actor, name, script string, enabled bool) uuid.UUID {
		t.Helper()
		row, err := st.CreateAutomation(ctx(), sqlcgen.CreateAutomationParams{
			ID: domain.NewID(), Name: name, Kind: sqlcgen.AutomationKindEvent, Enabled: enabled,
			TriggerEvents: []string{"document.created"}, Scope: []byte(`{}`), Timezone: "UTC",
			Script: script, ScriptHash: []byte("x"), OwnerID: owner.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	posted := func(auto uuid.UUID, age time.Duration) {
		t.Helper()
		id := domain.NewID()
		if err := st.CreateDelivery(ctx(), sqlcgen.CreateDeliveryParams{
			ID: id, AutomationID: auto, RunID: domain.NewID(), ConnectionID: &c.ID, Connection: c.Name, Payload: []byte(`"x"`),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool().Exec(ctx(), `UPDATE automation_deliveries SET created_at = now() - $2::interval WHERE id = $1`,
			id, fmt.Sprintf("%d seconds", int(age.Seconds()))); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	automation(dana, "Zephyr digest", `export default function (e, { actions }) { actions.post('slack-ops', 'hi') }`, true)
	automation(dana, "Zephyr weekly", "export default function (e, { actions }) {\n  const to = \"slack-ops\"\n  actions.post(to, 'hi')\n}", false)
	posted(automation(erin, "Built name", "export default function (e, { actions }) { actions.post('slack-' + 'ops', 'hi') }", true), 2*day)
	automation(erin, "Another", `export default function (e, { actions }) { actions.post('slack-ops-2', 'x'); actions.post('slack', 'x') }`, true)
	posted(automation(frank, "Long ago", `export default function () {}`, true), 10*day)

	if _, err := svc.Uses(ctx(), dana, "slack-ops"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a person read what uses a connection: %v", err)
	}
	uses, err := svc.Uses(ctx(), mgmt, "slack-ops")
	if err != nil {
		t.Fatal(err)
	}
	if uses.Automations != 3 || uses.Enabled != 2 || len(uses.Owners) != 2 {
		t.Fatalf("uses = %+v, want 3 automations, 2 on, of dana and erin", uses)
	}
	if d := uses.Owners[0]; d.ID != dana.ID || d.Automations != 2 || d.Enabled != 1 || d.Email != "dana@codna.test" {
		t.Errorf("dana's = %+v, want 2, 1 on", d)
	}
	if e := uses.Owners[1]; e.ID != erin.ID || e.Automations != 1 || e.Enabled != 1 {
		t.Errorf("erin's = %+v, want the one that posted this week", e)
	}
	if raw, _ := json.Marshal(uses); strings.Contains(string(raw), "Zephyr") || strings.Contains(string(raw), "actions.post") {
		t.Errorf("what uses it says what the automations are: %s", raw)
	}
	if other, _ := svc.Uses(ctx(), mgmt, "slack"); other.Automations != 1 {
		t.Errorf("slack is named by one script, got %+v", other)
	}

	if err := svc.Delete(ctx(), mgmt, "slack-ops"); err != nil {
		t.Fatal(err)
	}
	audit, err := st.ListManagementAudit(ctx(), sqlcgen.ListManagementAuditParams{RowLimit: 5})
	if err != nil {
		t.Fatal(err)
	}
	var details map[string]any
	for _, a := range audit {
		if a.Action == "connection.delete" {
			_ = json.Unmarshal(a.Details, &details)
		}
	}
	if details["automations"] != float64(3) || details["enabled"] != float64(2) {
		t.Errorf("the removal's audit = %v, want 3 automations, 2 on", details)
	}
}

// A post goes out on its automation owner's right to the connection, as it
// stands when the post is sent: a connection unshared from them after the
// run queued the post sends nothing, and the post says why.
func TestAPostWaitsOnTheOwnersRightToItsConnection(t *testing.T) {
	reset(t)
	on(t)
	members(t)
	sh := withSharing(t)
	dana, erin := person(t, "dana"), person(t, "erin")
	rcv := &receiver{}
	server := httptest.NewServer(rcv)
	defer server.Close()

	box, _ := secrets.New(key)
	sealed, _ := box.Seal([]byte(server.URL + "/hook"))
	if _, err := st.CreateConnection(ctx(), sqlcgen.CreateConnectionParams{
		ID: domain.NewID(), Name: "ads", Kind: connection.KindWebhook, UrlSealed: sealed, Host: "127.0.0.1",
		Enabled: true, OwnerID: &dana.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := sh.Share(ctx(), dana, "ads", erin.Email, ""); err != nil {
		t.Fatal(err)
	}
	conn, reason := sh.Usable(ctx(), erin, "ads")
	if reason != "" {
		t.Fatalf("erin's ads: %s", reason)
	}
	auto, err := st.CreateAutomation(ctx(), sqlcgen.CreateAutomationParams{
		ID: domain.NewID(), Name: "posts", Kind: sqlcgen.AutomationKindEvent,
		TriggerEvents: []string{"document.created"}, Scope: []byte(`{}`), Timezone: "UTC",
		Script: "export default function () {}", ScriptHash: []byte("x"), OwnerID: erin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := connection.Queue(ctx(), st.Queries, auto.ID, domain.NewID(), 0, conn, json.RawMessage(`{"text":"spend"}`)); err != nil {
		t.Fatal(err)
	}
	if err := sh.Unshare(ctx(), dana, "ads", erin.Email); err != nil {
		t.Fatal(err)
	}

	events, err := st.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
		MaxAttempts: 10, BatchSize: 10, WorkerID: ptr("test"), Lease: outboxLease(),
	})
	if err != nil {
		t.Fatal(err)
	}
	d := connection.NewDeliverer(st, sh, connection.WithPrivateAddresses())
	handled := 0
	for _, e := range events {
		if e.EventType != connection.EventDelivery {
			continue
		}
		handled++
		if err := d.Handle(ctx(), outbox.Event{ID: e.ID, Type: e.EventType, SubjectID: e.SubjectID, Attempts: e.Attempts}); err != nil {
			t.Fatal(err)
		}
		row, _ := st.GetDelivery(ctx(), *e.SubjectID)
		if row.Status != connection.StatusFailed || row.LastError == nil || !strings.Contains(*row.LastError, "no longer") {
			t.Errorf("delivery after the unshare = %s, %v", row.Status, deref(row.LastError))
		}
	}
	if handled != 1 || len(rcv.bodies) != 0 {
		t.Errorf("handled %d deliveries; sent %v after the connection was unshared", handled, rcv.bodies)
	}
}
