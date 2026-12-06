package connection_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
)

/* ------------------------------------------------ a Jira source (0047) -- */

const jiraToken = "ATATT-secret-token-xyz"

// fakeJira is a Jira Cloud site on this machine with issues NCL-1 to NCL-n,
// which takes dana@acme.ge's token until refuse is set.
type fakeJira struct {
	mu       sync.Mutex
	n        int
	refuse   bool
	searches int
	posted   []string
}

func (f *fakeJira) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("dana@acme.ge:"+jiraToken))
	if f.refuse || r.Header.Get("Authorization") != want {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"errorMessages":["Unauthorized"]}`)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch {
	case r.URL.Path == "/rest/api/3/myself":
		fmt.Fprint(w, `{"displayName":"Dana Beridze","emailAddress":"dana@acme.ge"}`)
	case r.URL.Path == "/rest/api/3/search/jql" && r.Method == http.MethodPost:
		f.searches++
		if body["jql"] == "bad jql" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"errorMessages":["Error in the JQL Query"]}`)
			return
		}
		from, _ := strconv.Atoi(fmt.Sprint(body["nextPageToken"]))
		size := int(body["maxResults"].(float64))
		if size > 100 {
			size = 100 // Jira gives at most 100
		}
		var issues []string
		for i := from; i < from+size && i < f.n; i++ {
			issues = append(issues, fmt.Sprintf(`{"key":"NCL-%d","fields":{"summary":"Task %d",
				"project":{"key":"NCL"},"issuetype":{"name":"Task"},
				"status":{"name":"In Progress","statusCategory":{"name":"In Progress"}},
				"priority":{"name":"High"},"assignee":{"displayName":"Dana Beridze"},"reporter":null,
				"labels":["a","b"],"created":"2026-10-01T09:30:00.000+0400","updated":"2026-11-02T10:00:00.000+0400",
				"resolutiondate":null,"duedate":"2026-12-01"}}`, i+1, i+1))
		}
		next := from + len(issues)
		last := next >= f.n
		token := ""
		if !last {
			token = fmt.Sprintf(`,"nextPageToken":"%d"`, next)
		}
		fmt.Fprintf(w, `{"issues":[%s],"isLast":%t%s}`, strings.Join(issues, ","), last, token)
	case r.URL.Path == "/rest/api/3/search/approximate-count":
		fmt.Fprintf(w, `{"count":%d}`, f.n)
	case strings.HasSuffix(r.URL.Path, "/transitions") && r.Method == http.MethodGet:
		fmt.Fprint(w, `{"transitions":[{"id":"11","name":"Start","to":{"name":"In Progress"}},
			{"id":"61","name":"Ready for test","to":{"name":"In Testing"}}]}`)
	case r.Method == http.MethodPost:
		raw, _ := json.Marshal(body)
		f.posted = append(f.posted, r.URL.Path+" "+string(raw))
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// jira sets up a Jira site on this machine and dana's connection to it.
func jira(t *testing.T, n int, methods ...string) (*connection.Service, *fakeJira, domain.Actor, *httptest.Server) {
	t.Helper()
	reset(t)
	on(t)
	members(t)
	f := &fakeJira{n: n}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	svc := reading(t, srv)
	dana := person(t, "dana")
	c, err := svc.Create(ctx(), dana, connection.Input{
		Name: "jira", Kind: connection.KindJira, URL: strings.TrimPrefix(srv.URL, "https://"),
		Email: "dana@acme.ge", Token: jiraToken, Methods: methods,
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.OAuthAccount != "Dana Beridze" || c.HeaderName != "Authorization" {
		t.Fatalf("made %+v: want it signed in as Dana Beridze", c)
	}
	return svc, f, dana, srv
}

// A Jira connection is made from a site, an email and an API token: CoDNA
// builds the header, signs in to say whose account it is, and refuses a
// token Jira won't take, or a header given by hand.
func TestAJiraConnectionSignsInWithAnEmailAndToken(t *testing.T) {
	svc, _, dana, srv := jira(t, 0)
	site := strings.TrimPrefix(srv.URL, "https://")
	for name, in := range map[string]connection.Input{
		"a wrong token":  {Name: "j2", Kind: connection.KindJira, URL: site, Email: "dana@acme.ge", Token: "nope"},
		"no email":       {Name: "j3", Kind: connection.KindJira, URL: site, Token: jiraToken},
		"its own header": {Name: "j4", Kind: connection.KindJira, URL: site, HeaderName: "Authorization", HeaderValue: "Basic x"},
		"http":           {Name: "j5", Kind: connection.KindJira, URL: "http://" + site, Email: "dana@acme.ge", Token: jiraToken},
		"a webhook":      {Name: "j6", URL: "https://hooks.example.com/x", Email: "dana@acme.ge", Token: jiraToken},
	} {
		if _, err := svc.Create(ctx(), dana, in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
	res, err := svc.Test(ctx(), dana, "jira")
	if err != nil || !res.Delivered || res.SignedInAs != "Dana Beridze" {
		t.Fatalf("test = %+v (%v)", res, err)
	}
	// A new token alone keeps the email; one Jira refuses is not kept.
	bad := "wrong"
	if _, err := svc.Update(ctx(), dana, "jira", connection.Change{Token: &bad}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a token Jira refuses was kept: %v", err)
	}
	good := jiraToken
	if c, err := svc.Update(ctx(), dana, "jira", connection.Change{Token: &good}); err != nil || c.OAuthAccount != "Dana Beridze" {
		t.Fatalf("a new token: %+v (%v)", c, err)
	}
}

// A JQL read pages Jira's search itself, as one read: 295 issues in three
// pages, each flattened, with the total and nothing cut.
func TestAJiraSearchPagesItself(t *testing.T) {
	svc, f, dana, _ := jira(t, 295)
	got := svc.Read(ctx(), dana, map[string]connection.ReadRequest{
		"mine": {Source: "jira", JQL: "assignee = currentUser()", Max: 2000},
	}, false)["mine"]
	if got.Error != "" || got.Truncated || got.Total == nil || *got.Total != 295 {
		t.Fatalf("mine = error %q, truncated %v, total %v", got.Error, got.Truncated, got.Total)
	}
	var rows []map[string]any
	if err := json.Unmarshal(got.Rows, &rows); err != nil || len(rows) != 295 {
		t.Fatalf("%d rows (%v)", len(rows), err)
	}
	if f.searches != 3 {
		t.Errorf("%d searches, want 3 pages of 100", f.searches)
	}
	want := map[string]any{
		"key": "NCL-1", "summary": "Task 1", "project": "NCL", "type": "Task", "status": "In Progress",
		"category": "In Progress", "priority": "High", "assignee": "Dana Beridze", "reporter": "",
		"labels": "a, b", "created": "2026-10-01", "updated": "2026-11-02", "resolved": "",
	}
	for k, v := range want {
		if rows[0][k] != v {
			t.Errorf("row[%s] = %v, want %v", k, rows[0][k], v)
		}
	}
	if _, kept := rows[0]["fields"]; kept {
		t.Error("fields were kept though the read named none")
	}
	if s := got.ForScript(); s["total"] != 295 || s["truncated"] != false {
		t.Errorf("for the script: total %v, truncated %v", s["total"], s["truncated"])
	}

	// At most max, said to be cut, with Jira's count; fields as Jira sent
	// them when the read names some.
	cut := svc.Read(ctx(), dana, map[string]connection.ReadRequest{
		"some": {Source: "jira", JQL: "project = NCL", Fields: []string{"duedate"}, Max: 150},
		"bad":  {Source: "jira", JQL: "bad jql"},
		"raw":  {Source: "jira", Path: "/rest/api/3/myself"},
		"none": {Source: "jira"},
	}, false)
	some := cut["some"]
	rows = nil
	_ = json.Unmarshal(some.Rows, &rows)
	if len(rows) != 150 || !some.Truncated || some.Total == nil || *some.Total != 295 {
		t.Fatalf("some: %d rows, truncated %v, total %v, error %q", len(rows), some.Truncated, some.Total, some.Error)
	}
	if fields, _ := rows[0]["fields"].(map[string]any); fields["duedate"] != "2026-12-01" {
		t.Errorf("fields = %v", rows[0]["fields"])
	}
	if !strings.Contains(cut["bad"].Error, "Error in the JQL Query") {
		t.Errorf("bad = %q", cut["bad"].Error)
	}
	if cut["raw"].Error != "" || !strings.Contains(string(cut["raw"].Data), "Dana Beridze") {
		t.Errorf("raw = %+v", cut["raw"])
	}
	if !strings.Contains(cut["none"].Error, "jql") {
		t.Errorf("none = %q", cut["none"].Error)
	}
}

// A token Jira refuses stops the connection: it needs a new one, which its
// owner is told once; a test that Jira takes again starts it again.
func TestARefusedJiraTokenNeedsSigningIn(t *testing.T) {
	svc, f, dana, _ := jira(t, 5)
	f.mu.Lock()
	f.refuse = true
	f.mu.Unlock()
	got := svc.Read(ctx(), dana, map[string]connection.ReadRequest{"x": {Source: "jira", JQL: "project = NCL"}}, false)["x"]
	if !strings.Contains(got.Error, "401") {
		t.Fatalf("read = %q", got.Error)
	}
	c, err := svc.Get(ctx(), dana, "jira")
	if err != nil || !strings.Contains(c.NeedsSignIn, "API token") {
		t.Fatalf("needs_sign_in = %q (%v)", c.NeedsSignIn, err)
	}
	again := svc.Read(ctx(), dana, map[string]connection.ReadRequest{"x": {Source: "jira", JQL: "project = NCL"}}, false)["x"]
	if !strings.Contains(again.Error, "signing in again") {
		t.Errorf("a read while stopped = %q", again.Error)
	}
	f.mu.Lock()
	f.refuse = false
	f.mu.Unlock()
	if res, err := svc.Test(ctx(), dana, "jira"); err != nil || !res.Delivered {
		t.Fatalf("test = %+v (%v)", res, err)
	}
	if c, _ := svc.Get(ctx(), dana, "jira"); c.NeedsSignIn != "" {
		t.Errorf("still stopped: %q", c.NeedsSignIn)
	}
}

// Its token is never shown: not in what anyone is told of it, a read's
// record, nor what a refused read says.
func TestAJiraTokenIsNeverShown(t *testing.T) {
	svc, f, dana, _ := jira(t, 3)
	basic := base64.StdEncoding.EncodeToString([]byte("dana@acme.ge:" + jiraToken))
	list, err := svc.List(ctx(), dana)
	if err != nil {
		t.Fatal(err)
	}
	got := svc.Read(ctx(), dana, map[string]connection.ReadRequest{"x": {Source: "jira", JQL: "project = NCL"}}, false)["x"]
	f.mu.Lock()
	f.refuse = true
	f.mu.Unlock()
	refused := svc.Read(ctx(), dana, map[string]connection.ReadRequest{"x": {Source: "jira", JQL: "project = NCL"}}, false)["x"]
	shown, _ := json.Marshal(map[string]any{
		"list": list, "call": list[0].Call(), "recorded": got.Recorded("x"), "script": got.ForScript(),
		"refused": refused.Recorded("x"),
	})
	for _, secret := range []string{jiraToken, basic} {
		if strings.Contains(string(shown), secret) {
			t.Fatalf("the token is shown: %s", shown)
		}
	}
	if !strings.Contains(list[0].Call(), "source('jira', { jql:") {
		t.Errorf("call = %s", list[0].Call())
	}
}
