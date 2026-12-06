package connection_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/testdb"
)

/* ------------------------------------------- sources read before a run -- */

// reading is a Service that may read sources on this machine, as an instance
// with CODNA_SOURCES_PRIVATE does, through srv's client when there is one.
func reading(t *testing.T, srv *httptest.Server) *connection.Service {
	t.Helper()
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	opts := []connection.Option{connection.WithPrivateSources(true)}
	if srv != nil {
		c := srv.Client()
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		opts = append(opts, connection.TestReader(c))
	}
	return connection.New(st, box, opts...)
}

// An http source is read with its header, at a path under its address, and
// its answer must be JSON; a path that leaves the address, an answer that is
// not JSON or is refused, are each the read's error, not the run's.
func TestAnHTTPSourceIsReadUnderItsAddress(t *testing.T) {
	reset(t)
	on(t)
	members(t)
	// The reads go in parallel: what each asked is kept by its path.
	var mu sync.Mutex
	asked := map[string]string{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path] = r.Header.Get("Authorization") + " " + r.URL.RawQuery
		mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/stats":
			fmt.Fprint(w, `{"clicks": 42}`)
		case "/api/v1/page":
			fmt.Fprint(w, `<html>not json</html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	svc := reading(t, srv)
	dana := person(t, "dana")
	if _, err := svc.Create(ctx(), dana, connection.Input{
		Name: "ads", Kind: connection.KindHTTP, URL: srv.URL + "/api/v1",
		HeaderName: "Authorization", HeaderValue: "Bearer ads-token",
	}); err != nil {
		t.Fatal(err)
	}

	got := svc.Read(ctx(), dana, map[string]connection.ReadRequest{
		"stats":   {Source: "ads", Path: "/stats", Query: map[string]any{"day": "2026-10-28", "n": float64(2)}},
		"page":    {Source: "ads", Path: "page"},
		"gone":    {Source: "ads", Path: "/missing"},
		"escape":  {Source: "ads", Path: "/../admin"},
		"nothing": {Source: "nobody"},
	}, false)
	if s := got["stats"]; s.Error != "" || string(s.Data) != `{"clicks": 42}` || s.Connection != "dana@codna.test/ads" {
		t.Errorf("stats = %+v", s)
	}
	if asked["/api/v1/stats"] != "Bearer ads-token day=2026-10-28&n=2" {
		t.Errorf("stats was asked %q", asked["/api/v1/stats"])
	}
	for key, want := range map[string]string{
		"page": "not JSON", "gone": "answered 404", "escape": "leaves the address", "nothing": "no connection called",
	} {
		if !strings.Contains(got[key].Error, want) {
			t.Errorf("%s = %+v, want an error saying %q", key, got[key], want)
		}
	}
	if _, left := asked["/admin"]; left {
		t.Error("a path left the source's address")
	}

	// A dry run reads nothing and says what it would read.
	dry := svc.Read(ctx(), dana, map[string]connection.ReadRequest{"stats": {Source: "ads", Path: "/stats"}}, true)
	if !strings.Contains(dry["stats"].Error, "a dry run reads nothing; it would read dana@codna.test/ads") {
		t.Errorf("dry = %+v", dry["stats"])
	}

	// A source takes no posts, and a connection to post to is no source.
	if _, reason := connection.Body(connection.KindHTTP, json.RawMessage(`{"x":1}`)); !strings.Contains(reason, "source") {
		t.Errorf("a post to a source: %q", reason)
	}
	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "hook", URL: "https://hooks.example.com/x"}); err != nil {
		t.Fatal(err)
	}
	if r := svc.Read(ctx(), dana, map[string]connection.ReadRequest{"x": {Source: "hook"}}, false)["x"]; !strings.Contains(r.Error, "not a source") {
		t.Errorf("reading a webhook = %+v", r)
	}

	// A test of a source reads it once.
	if res, err := svc.Test(ctx(), dana, "ads"); err != nil || !res.Delivered {
		t.Errorf("a test read = %+v (%v)", res, err)
	}
}

// Without CODNA_SOURCES_PRIVATE a source is at a public address, as a post is.
func TestASourceIsPublicUnlessTheInstanceAllowsPrivate(t *testing.T) {
	reset(t)
	members(t)
	dana := person(t, "dana")
	for _, in := range []connection.Input{
		{Name: "ads", Kind: connection.KindHTTP, URL: "https://127.0.0.1/api"},
		{Name: "db", Kind: connection.KindPostgres, URL: "postgres://reader:pw@10.0.0.5:5432/marketing"},
		{Name: "db2", Kind: connection.KindPostgres, URL: "https://db.example.com/marketing"},
		{Name: "db3", Kind: connection.KindPostgres, URL: "postgres://reader:pw@db.example.com/m", HeaderName: "X", HeaderValue: "y"},
		// The server is the one the URL shows: a parameter that names
		// another, a second host, or a file on CoDNA's own server is refused.
		{Name: "db4", Kind: connection.KindPostgres, URL: "postgres://reader:pw@db.example.com/m?host=10.0.0.5"},
		{Name: "db5", Kind: connection.KindPostgres, URL: "postgres://reader:pw@db.example.com/m?hostaddr=169.254.169.254"},
		{Name: "db6", Kind: connection.KindPostgres, URL: "postgres://reader:pw@db.example.com,10.0.0.5/m"},
		{Name: "db7", Kind: connection.KindPostgres, URL: "postgres://reader@db.example.com/m?passfile=/etc/passwd"},
		{Name: "db8", Kind: connection.KindPostgres, URL: "postgres://reader:pw@db.example.com/m?sslcert=/var/lib/codna/x&sslkey=/var/lib/codna/y"},
		{Name: "db9", Kind: connection.KindPostgres, URL: "postgres://reader:pw@db.example.com/m?service=other"},
		{Name: "db10", Kind: connection.KindPostgres, URL: "postgres://reader:pw@db.example.com/m?SSLROOTCERT=/etc/shadow"},
	} {
		if _, err := svc.Create(ctx(), dana, in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s was made: %v", in.Name, err)
		}
	}
	db, err := svc.Create(ctx(), dana, connection.Input{
		Name: "db", Kind: connection.KindPostgres, URL: "postgres://reader:pw@db.example.com:5432/marketing?sslmode=require&search_path=reports",
		Example: `{"sql": "select 1", "params": []}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if db.Host != "db.example.com" || !strings.HasPrefix(db.Call(), "source('db', {") {
		t.Errorf("db = %+v, call %s", db, db.Call())
	}
}

// A postgres source is one query and its parameters, in a read-only
// transaction, at most MaxReadRows rows.
func TestAPostgresSourceIsReadInAReadOnlyTransaction(t *testing.T) {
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

	got := svc.Read(ctx(), dana, map[string]connection.ReadRequest{
		"day":   {Source: "db", SQL: "select $1::int + 1 as next, $2::date as day, 'x' as word", Params: []any{float64(41), "2026-10-28"}},
		"write": {Source: "db", SQL: "create table nope (x int)"},
		"many":  {Source: "db", SQL: "select g from generate_series(1, 10001) g"},
		"bad":   {Source: "db", SQL: "select * from no_such_table"},
	}, false)
	var rows []map[string]any
	if err := json.Unmarshal(got["day"].Rows, &rows); err != nil || len(rows) != 1 {
		t.Fatalf("day = %+v (%v)", got["day"], err)
	}
	if rows[0]["next"] != float64(42) || rows[0]["word"] != "x" || !strings.HasPrefix(rows[0]["day"].(string), "2026-10-28") {
		t.Errorf("row = %v", rows[0])
	}
	if !strings.Contains(got["write"].Error, "read-only") {
		t.Errorf("a write = %+v", got["write"])
	}
	var many []any
	_ = json.Unmarshal(got["many"].Rows, &many)
	if len(many) != connection.MaxReadRows || !got["many"].Truncated {
		t.Errorf("many: %d rows, truncated %v", len(many), got["many"].Truncated)
	}
	if !strings.Contains(got["bad"].Error, "no_such_table") {
		t.Errorf("bad = %+v", got["bad"])
	}
	// What the script is given, and what a run's record keeps.
	if s := got["day"].ForScript(); s["rows"] == nil || s["error"] != nil {
		t.Errorf("for the script: %v", s)
	}
	if r := got["bad"].Recorded("bad"); r["error"] == nil || r["input"] != "bad" {
		t.Errorf("recorded: %v", r)
	}
	if res, err := svc.Test(ctx(), dana, "db"); err != nil || !res.Delivered {
		t.Errorf("a test read = %+v (%v)", res, err)
	}
}
