package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/notify"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/breakglass"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/export"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/status"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/Co-DNA/codna/internal/testdb"
	"github.com/Co-DNA/codna/internal/testidp"
	"github.com/Co-DNA/codna/internal/usage"
)

var (
	st        *store.Store
	srv       *httptest.Server
	authSvc   *auth.Service
	idp       *testidp.IdP
	haveStore bool
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "api")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping api tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	haveStore = true
	code := m.Run()
	s.Close()
	os.Exit(code)
}

// setup builds a server per test, so each gets a fresh identity provider and a
// clean database. Options add what most tests do without, such as live
// updates.
func setup(t *testing.T, opts ...func(*api.Config)) *httptest.Server {
	t.Helper()
	if !haveStore {
		t.Skip("no database")
	}
	if err := testdb.Reset(context.Background(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}

	idp = testidp.New(t)
	// A token makes nobody: whoever a test's token is for is added first,
	// as management adds people.
	idp.OnMint = func(o testidp.TokenOpts) {
		if o.Email == "" {
			return
		}
		if err := testdb.Person(context.Background(), st, o.Email, o.Name); err != nil {
			t.Fatalf("add %s: %v", o.Email, err)
		}
	}
	authSvc = auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
		Issuer: idp.Issuer(), Audience: "codna-mcp", AutoProvision: true,
	})))

	// Search is optional here: these tests are about transport and
	// authorization, and every search-specific behaviour is covered against a
	// real Typesense in internal/search.
	searchClient := search.New(search.Config{
		URL:    envOr("TYPESENSE_URL", "http://127.0.0.1:8108"),
		APIKey: envOr("TYPESENSE_API_KEY", "codna_dev_typesense_key"),
		Alias:  fmt.Sprintf("codna_api_%d", time.Now().UnixNano()),
	})

	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}

	cfg := api.Config{
		Auth: authSvc, Documents: document.New(st), Sharing: sharing.New(st),
		Notify:      notify.NewService(st, document.New(st)),
		Search:      search.NewSearcher(searchClient, document.New(st), nil),
		Ingest:      ingest.New(st, blobs),
		Automations: automation.NewService(st, sandbox.NewQuickJS()),
		Connections: connection.New(st, testBox),
		People:      people.New(st, people.WithAgentIssuer(idp.Issuer())),
		Suggest:     suggest.New(st, document.New(st)),
		Questions:   question.New(st),
		Comments:    comment.New(st, document.New(st)),
		Checks:      check.New(st, document.New(st)),
		Gaps:        gap.New(st, document.New(st)),
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Instance:    api.Instance{ID: "test-instance-id", OrgName: "Acme", PublicURL: "http://codna.test"},
		Status: status.New(st, status.Config{
			MaxAttempts: 3, StartedAt: time.Now(), OrgName: "Acme", InstanceID: "test-instance-id",
			Settings: map[string]any{"storage_driver": "local"},
		}),
		Exporter:   export.New(st, document.New(st), blobs),
		Audit:      audit.New(st),
		Breakglass: breakglass.New(st),
		Usage:      usage.New(st, nil),
	}
	for _, o := range opts {
		o(&cfg)
	}
	srv = httptest.NewServer(api.New(cfg).Routes())
	t.Cleanup(srv.Close)
	return srv
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// client is an HTTP client with a cookie jar, so a login persists.
type client struct {
	t    *testing.T
	http *http.Client
	auth string // bearer token, when not using cookies
	// headers are sent with every request, such as X-Codna-View-As.
	headers map[string]string
}

// signedIn is a person at the web app whose AI tool holds token: the token
// makes or finds them as their tool's sign-in over MCP would, and the client
// carries their session. The REST API does not take the token itself.
func signedIn(t *testing.T, token string) *client {
	t.Helper()
	actor, err := authSvc.ResolveBearer(context.Background(), token)
	if err != nil {
		t.Fatalf("the tool's sign-in: %v", err)
	}
	session, _, err := authSvc.CreateSession(context.Background(), actor.ID, "test")
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	c := newClient(t)
	at, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Jar.SetCookies(at, []*http.Cookie{{Name: auth.CookieName(false), Value: session, Path: "/"}})
	return c
}

func newClient(t *testing.T) *client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, http: &http.Client{Jar: jar}}
}

func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequest(method, srv.URL+path, reader)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.auth != "" {
		req.Header.Set("Authorization", "Bearer "+c.auth)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()

	var decoded map[string]any
	raw, _ := io.ReadAll(resp.Body)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	return resp.StatusCode, decoded
}

// rawBody posts a literal body, for malformed-JSON cases.
func (c *client) rawBody(method, path, body string) int {
	c.t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader([]byte(body)))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func (c *client) login(email, password string) {
	c.t.Helper()
	status, body := c.do("POST", "/api/auth/login", map[string]string{
		"email": email, "password": password,
	})
	if status != http.StatusOK {
		c.t.Fatalf("login as %s: status %d (%v)", email, status, body)
	}
}

// makeUser adds a person the way management does, and returns them as they
// would sign in: with their groups, Everyone included.
func makeUser(t *testing.T, email, name, password string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil),
		email, name, password)
	if err != nil {
		t.Fatalf("create person: %v", err)
	}
	actor, err := authSvc.ActorByID(context.Background(), u.ID)
	if err != nil {
		t.Fatalf("load person: %v", err)
	}
	return actor
}

const testPassword = "a-sufficiently-long-password"

func errCode(body map[string]any) string {
	if e, ok := body["error"].(map[string]any); ok {
		if code, ok := e["code"].(string); ok {
			return code
		}
	}
	return ""
}

func docID(body map[string]any) string {
	if d, ok := body["document"].(map[string]any); ok {
		if id, ok := d["id"].(string); ok {
			return id
		}
	}
	return ""
}

func TestAuthenticationIsRequired(t *testing.T) {
	setup(t)
	c := newClient(t)

	for _, path := range []string{
		"/api/auth/me", "/api/documents", "/api/search?q=x", "/api/me/recent-access",
	} {
		status, body := c.do("GET", path, nil)
		if status != http.StatusUnauthorized {
			t.Errorf("GET %s = %d, want 401", path, status)
		}
		if code := errCode(body); code != "unauthenticated" {
			t.Errorf("GET %s error code = %q", path, code)
		}
	}
}

func TestLoginLifecycle(t *testing.T) {
	setup(t)
	makeUser(t, "dana@acme.test", "Dana", testPassword)
	c := newClient(t)

	t.Run("a wrong password is 401 with a generic message", func(t *testing.T) {
		status, body := c.do("POST", "/api/auth/login", map[string]string{
			"email": "dana@acme.test", "password": "wrong-password-x",
		})
		if status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
		if code := errCode(body); code != "invalid_credentials" {
			t.Errorf("code = %q", code)
		}
	})

	t.Run("an unknown email is indistinguishable from a wrong password", func(t *testing.T) {
		_, unknown := c.do("POST", "/api/auth/login", map[string]string{
			"email": "nobody@acme.test", "password": testPassword,
		})
		_, wrong := c.do("POST", "/api/auth/login", map[string]string{
			"email": "dana@acme.test", "password": "wrong-password-x",
		})
		if errCode(unknown) != errCode(wrong) {
			t.Errorf("unknown=%q wrong=%q; these must not differ", errCode(unknown), errCode(wrong))
		}
	})

	t.Run("login then me", func(t *testing.T) {
		c.login("dana@acme.test", testPassword)
		status, body := c.do("GET", "/api/auth/me", nil)
		if status != http.StatusOK {
			t.Fatalf("me = %d (%v)", status, body)
		}
		user := body["user"].(map[string]any)
		if user["email"] != "dana@acme.test" || user["via"] != "session" {
			t.Errorf("user = %v", user)
		}
	})

	t.Run("logout ends the session", func(t *testing.T) {
		if status, _ := c.do("POST", "/api/auth/logout", nil); status != http.StatusNoContent {
			t.Errorf("logout = %d", status)
		}
		if status, _ := c.do("GET", "/api/auth/me", nil); status != http.StatusUnauthorized {
			t.Errorf("me after logout = %d, want 401", status)
		}
	})
}

func TestBearerTokenAuthentication(t *testing.T) {
	setup(t)
	c := newClient(t)

	t.Run("a valid sign-in token is refused: it is for MCP", func(t *testing.T) {
		// An AI tool's token at the REST API would be the whole API behind
		// one credential, past the tools cut to what the tool may do and the
		// address for runs nobody watches (docs/adr/0060).
		token := idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-1", Email: "agent@acme.test", Name: "Agent", Audience: "codna-mcp",
		})
		c.auth = token
		for _, call := range [][2]string{
			{"GET", "/api/auth/me"}, {"GET", "/api/documents"}, {"POST", "/api/documents"},
		} {
			status, body := c.do(call[0], call[1], nil)
			if status != http.StatusForbidden || !strings.Contains(errMessage(body), "/mcp") {
				t.Errorf("%s %s with a sign-in token = %d (%v), want 403 naming /mcp", call[0], call[1], status, body)
			}
		}
		// The person it names is at the web app as ever.
		if status, body := signedIn(t, token).do("GET", "/api/auth/me", nil); status != http.StatusOK {
			t.Errorf("their session = %d (%v)", status, body)
		}
	})

	t.Run("an invalid token is 401, not a silent fall through to anonymous", func(t *testing.T) {
		// Falling back to anonymous would turn an expired token into a
		// confusing 404 on a document the caller can actually read.
		c.auth = idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-1", Email: "agent@acme.test", Audience: "codna-mcp",
			Expires: time.Now().Add(-time.Hour),
		})
		status, body := c.do("GET", "/api/auth/me", nil)
		if status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
		if code := errCode(body); code != "unauthenticated" {
			t.Errorf("code = %q", code)
		}
	})

	t.Run("a token for another audience is rejected", func(t *testing.T) {
		c.auth = idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-1", Email: "agent@acme.test", Audience: "some-other-service",
		})
		if status, _ := c.do("GET", "/api/auth/me", nil); status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", status)
		}
	})
}

func TestDocumentLifecycle(t *testing.T) {
	setup(t)
	makeUser(t, "author@acme.test", "Author", testPassword)
	c := newClient(t)
	c.login("author@acme.test", testPassword)

	status, body := c.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "Engineering", "title": "Deploy Runbook",
		"content": "# Deploy Runbook\n\nSteps.\n", "tags": []string{"Runbook"},
	})
	if status != http.StatusCreated {
		t.Fatalf("create = %d (%v)", status, body)
	}
	id := docID(body)
	doc := body["document"].(map[string]any)

	t.Run("address and tags are normalised", func(t *testing.T) {
		if doc["address"] != "wiki:engineering/deploy-runbook" {
			t.Errorf("address = %v", doc["address"])
		}
		tags := doc["tags"].([]any)
		if len(tags) != 1 || tags[0] != "runbook" {
			t.Errorf("tags = %v", tags)
		}
	})

	t.Run("get by id and by address agree", func(t *testing.T) {
		byID, _ := c.do("GET", "/api/documents/"+id, nil)
		byAddr, addrBody := c.do("GET", "/api/documents/by-address?address=wiki:engineering/deploy-runbook", nil)
		if byID != http.StatusOK || byAddr != http.StatusOK {
			t.Fatalf("byID=%d byAddr=%d", byID, byAddr)
		}
		if docID(addrBody) != id {
			t.Error("address lookup returned a different document")
		}
	})

	t.Run("update bumps the version", func(t *testing.T) {
		status, body := c.do("PATCH", "/api/documents/"+id, map[string]any{
			"content": "# Deploy Runbook\n\nRevised.\n", "change_summary": "revise",
		})
		if status != http.StatusOK {
			t.Fatalf("update = %d (%v)", status, body)
		}
		if v := body["document"].(map[string]any)["version"].(float64); v != 2 {
			t.Errorf("version = %v, want 2", v)
		}
	})

	t.Run("a stale expected_version is 409", func(t *testing.T) {
		status, body := c.do("PATCH", "/api/documents/"+id, map[string]any{
			"content": "conflicting", "expected_version": 1,
		})
		if status != http.StatusConflict {
			t.Errorf("status = %d, want 409", status)
		}
		if code := errCode(body); code != "version_conflict" {
			t.Errorf("code = %q", code)
		}
	})

	t.Run("history records every change with its kind", func(t *testing.T) {
		status, body := c.do("GET", "/api/documents/"+id+"/history", nil)
		if status != http.StatusOK {
			t.Fatalf("history = %d", status)
		}
		revisions := body["revisions"].([]any)
		if len(revisions) != 2 {
			t.Fatalf("%d revisions, want 2", len(revisions))
		}
		if revisions[0].(map[string]any)["change_kind"] != "content" {
			t.Errorf("newest revision = %v", revisions[0])
		}
	})

	t.Run("diff renders a unified patch", func(t *testing.T) {
		status, body := c.do("GET", "/api/documents/"+id+"/diff?from=1&to=2", nil)
		if status != http.StatusOK {
			t.Fatalf("diff = %d (%v)", status, body)
		}
		unified, _ := body["unified"].(string)
		if unified == "" {
			t.Error("empty diff")
		}
	})

	t.Run("delete then restore", func(t *testing.T) {
		if status, _ := c.do("DELETE", "/api/documents/"+id, nil); status != http.StatusNoContent {
			t.Errorf("delete = %d", status)
		}
		if status, _ := c.do("GET", "/api/documents/"+id, nil); status != http.StatusNotFound {
			t.Errorf("get after delete = %d, want 404", status)
		}
		if status, _ := c.do("POST", "/api/documents/"+id+"/restore", nil); status != http.StatusOK {
			t.Errorf("restore = %d", status)
		}
	})
}

// A denied read must be 404, never 403: 403 confirms the document exists, and
// the address usually gives away the content.
func TestDeniedReadsAreNotFound(t *testing.T) {
	setup(t)
	makeUser(t, "owner@acme.test", "Owner", testPassword)
	makeUser(t, "stranger@acme.test", "Stranger", testPassword)

	owner := newClient(t)
	owner.login("owner@acme.test", testPassword)
	_, body := owner.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "legal", "title": "Acquisition 2027", "content": "secret",
	})
	id := docID(body)

	stranger := newClient(t)
	stranger.login("stranger@acme.test", testPassword)

	for _, path := range []string{
		"/api/documents/" + id,
		"/api/documents/by-address?address=wiki:legal/acquisition-2027",
		"/api/documents/" + id + "/history",
		"/api/documents/" + id + "/access",
		"/api/documents/" + id + "/backlinks",
		"/api/graph?around=" + id,
	} {
		status, body := stranger.do("GET", path, nil)
		if status != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 (got code %q)", path, status, errCode(body))
		}
	}
}

// Adding people is management's: a person may not, and a token may, with a
// password only where the instance has no single sign-on.
func TestManagementAddsPeople(t *testing.T) {
	setup(t)
	member := personClient(t, "member@acme.test", "Member")
	status, _ := member.do("POST", "/api/users", map[string]any{
		"email": "new@acme.test", "name": "New", "password": testPassword,
	})
	if status != http.StatusForbidden {
		t.Errorf("a person adding someone = %d, want 403", status)
	}

	status, body := managementClient(t).do("POST", "/api/users", map[string]any{
		"email": "new@acme.test", "name": "New", "password": testPassword,
	})
	if status != http.StatusCreated {
		t.Fatalf("management adding someone = %d (%v)", status, body)
	}
	user, _ := body["user"].(map[string]any)
	if user["sso_only"] != false || user["email"] != "new@acme.test" {
		t.Errorf("user = %v", user)
	}
	if _, present := user["role"]; present {
		t.Errorf("user carries a role: %v", user)
	}
	newcomer := newClient(t)
	newcomer.login("new@acme.test", testPassword)
}

func TestMalformedRequests(t *testing.T) {
	setup(t)
	makeUser(t, "dana@acme.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@acme.test", testPassword)

	t.Run("invalid json is 400", func(t *testing.T) {
		if status := c.rawBody("POST", "/api/documents", "{not json"); status != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", status)
		}
	})

	t.Run("an unknown field is rejected rather than ignored", func(t *testing.T) {
		// A typo in a field name should be visible, not a silent no-op that
		// looks like it worked.
		status := c.rawBody("POST", "/api/documents",
			`{"space":"wiki","title":"X","content":"y","tagz":["oops"]}`)
		if status != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", status)
		}
	})

	t.Run("an unknown space is 400", func(t *testing.T) {
		status, body := c.do("POST", "/api/documents", map[string]any{
			"space": "nonsense", "title": "X", "content": "y",
		})
		if status != http.StatusBadRequest {
			t.Errorf("status = %d (%v), want 400", status, body)
		}
	})

	t.Run("creating a raw document is refused", func(t *testing.T) {
		status, _ := c.do("POST", "/api/documents", map[string]any{
			"space": "raw", "title": "Forged", "content": "y",
		})
		if status != http.StatusForbidden {
			t.Errorf("status = %d, want 403", status)
		}
	})

	// Keeping a link answers a question this person was asked; one they were
	// not asked about, or that does not exist, is the same not-found. (The
	// whole flow is in internal/notify, where the outbox runs.)
	t.Run("keeping a link nobody asked about is 404", func(t *testing.T) {
		status, body := c.do("POST", "/api/links/"+uuid.NewString()+"/keep", nil)
		if status != http.StatusNotFound {
			t.Errorf("status = %d (%v), want 404", status, body)
		}
	})
	t.Run("keeping something that is not a link id is 400", func(t *testing.T) {
		status, body := c.do("POST", "/api/links/not-a-link/keep", nil)
		if status != http.StatusBadRequest {
			t.Errorf("status = %d (%v), want 400", status, body)
		}
	})
}

// The inbox badge asks one question -- how much is waiting? -- in one request.
// News that has not been read counts, and marking it all read clears it
// without losing it.
func TestInboxCountsAndMarkingAllRead(t *testing.T) {
	setup(t)
	makeUser(t, "author@acme.test", "Author", testPassword)
	makeUser(t, "dana@acme.test", "Dana", testPassword)
	author := newClient(t)
	author.login("author@acme.test", testPassword)
	dana := newClient(t)
	dana.login("dana@acme.test", testPassword)

	counts := func() map[string]any {
		t.Helper()
		status, body := dana.do("GET", "/api/me/inbox-counts", nil)
		if status != http.StatusOK {
			t.Fatalf("inbox counts = %d (%v)", status, body)
		}
		return body
	}
	if c := counts(); c["decisions"] != float64(0) || c["suggestions"] != float64(0) || c["unread"] != float64(0) {
		t.Fatalf("a new person's counts = %v, want all zero", c)
	}

	_, created := author.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "title": "Runbook", "content": "# Runbook\n",
	})
	if status, body := author.do("POST", "/api/share", map[string]any{
		"documents": []string{docID(created)}, "recipient": "dana@acme.test", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share = %d (%v)", status, body)
	}
	if c := counts(); c["unread"] != float64(1) {
		t.Errorf("unread after a share = %v, want 1", c["unread"])
	}

	if status, body := dana.do("POST", "/api/me/notifications/read", nil); status != http.StatusNoContent {
		t.Fatalf("mark all read = %d (%v)", status, body)
	}
	if c := counts(); c["unread"] != float64(0) {
		t.Errorf("unread after marking all read = %v, want 0", c["unread"])
	}
	_, list := dana.do("GET", "/api/me/notifications", nil)
	items, _ := list["notifications"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["status"] != "read" {
		t.Errorf("notifications after marking all read = %v, want the one share, read", items)
	}

	// Somebody else's news is theirs to read.
	_, mine := author.do("GET", "/api/me/inbox-counts", nil)
	if mine["unread"] != float64(0) {
		t.Errorf("the sharer has unread news about their own share: %v", mine)
	}
}

func TestSharingOverHTTP(t *testing.T) {
	setup(t)
	makeUser(t, "author@acme.test", "Author", testPassword)
	makeUser(t, "dana@acme.test", "Dana", testPassword)

	author := newClient(t)
	author.login("author@acme.test", testPassword)
	_, body := author.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "title": "Onboarding", "content": "# Onboarding\n",
	})
	id := docID(body)

	t.Run("preview grants nothing", func(t *testing.T) {
		status, body := author.do("POST", "/api/documents/"+id+"/share/preview", map[string]any{
			"recipient": "dana@acme.test", "permission": "read",
		})
		if status != http.StatusOK {
			t.Fatalf("preview = %d (%v)", status, body)
		}
		if body["already_has_access"] != false {
			t.Errorf("already_has_access = %v", body["already_has_access"])
		}

		dana := newClient(t)
		dana.login("dana@acme.test", testPassword)
		if status, _ := dana.do("GET", "/api/documents/"+id, nil); status != http.StatusNotFound {
			t.Error("preview granted access")
		}
	})

	t.Run("share grants it", func(t *testing.T) {
		status, body := author.do("POST", "/api/share", map[string]any{
			"documents": []string{id}, "recipient": "dana@acme.test", "permission": "read",
		})
		if status != http.StatusOK {
			t.Fatalf("share = %d (%v)", status, body)
		}
		if len(body["granted"].([]any)) != 1 {
			t.Errorf("granted = %v", body["granted"])
		}

		dana := newClient(t)
		dana.login("dana@acme.test", testPassword)
		status, docBody := dana.do("GET", "/api/documents/"+id, nil)
		if status != http.StatusOK {
			t.Fatalf("dana reading = %d", status)
		}
		access := docBody["document"].(map[string]any)["access"].(map[string]any)
		if access["can_read"] != true || access["can_write"] != false || access["can_share"] != false {
			t.Errorf("access = %v; a read grant must not confer write or share", access)
		}
	})

	t.Run("recent access reports the grant", func(t *testing.T) {
		dana := newClient(t)
		dana.login("dana@acme.test", testPassword)
		status, body := dana.do("GET", "/api/me/recent-access", nil)
		if status != http.StatusOK {
			t.Fatalf("recent access = %d", status)
		}
		if len(body["granted"].([]any)) != 1 {
			t.Errorf("granted = %v", body["granted"])
		}
	})

	t.Run("a read grantee cannot re-share", func(t *testing.T) {
		dana := newClient(t)
		dana.login("dana@acme.test", testPassword)
		status, _ := dana.do("POST", "/api/documents/"+id+"/share/preview", map[string]any{
			"recipient": "author@acme.test",
		})
		if status != http.StatusForbidden {
			t.Errorf("status = %d, want 403", status)
		}
	})

	t.Run("a page Everyone can read says so, and through what", func(t *testing.T) {
		makeUser(t, "erin@acme.test", "Erin", testPassword)
		_, body := author.do("POST", "/api/documents", map[string]any{
			"space": "wiki", "title": "Handbook", "content": "# Handbook\n",
		})
		handbook := docID(body)
		if status, body := author.do("POST", "/api/share", map[string]any{
			"documents": []string{handbook}, "recipient": "everyone", "permission": "read",
		}); status != http.StatusOK {
			t.Fatalf("share with everyone = %d (%v)", status, body)
		}
		status, body := author.do("POST", "/api/documents/"+handbook+"/share/preview", map[string]any{
			"recipient": "erin@acme.test", "permission": "read",
		})
		if status != http.StatusOK {
			t.Fatalf("preview = %d (%v)", status, body)
		}
		through, _ := body["through"].(map[string]any)
		if body["already_has_access"] != true || body["current_permission"] != "read" || through["label"] != "everyone" {
			t.Errorf("already %v, current %v, through %v; want true, read, everyone",
				body["already_has_access"], body["current_permission"], body["through"])
		}
	})
}

// testBox seals connections' secrets in the API's tests.
var testBox = func() *secrets.Box {
	box, err := secrets.New("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	if err != nil {
		panic(err)
	}
	return box
}()
