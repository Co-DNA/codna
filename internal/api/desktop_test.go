package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/testdb"
	"github.com/Co-DNA/codna/internal/testidp"
)

// A desktop app's sign-in through the browser (docs/adr/0069), end to end:
// the app's page, single sign-on in between, the confirmation, the trip back
// to the loopback address, and the code traded for a session.

func setupDesktop(t *testing.T, withSSO bool) {
	t.Helper()
	if !haveStore {
		t.Skip("no database")
	}
	if err := testdb.Reset(context.Background(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	idp = testidp.New(t)
	authSvc = auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
		Issuer: idp.Issuer(), Audience: "codna-mcp",
	})))
	mux := http.NewServeMux()
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	cfg := api.Config{
		Auth: authSvc, People: people.New(st),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Instance:   api.Instance{ID: "test-instance-id", OrgName: "Acme", PublicURL: srv.URL},
		DesktopKey: []byte(strings.Repeat("d", 32)),
	}
	if withSSO {
		cfg.SSO = &api.SSOConfig{ClientID: webClient, PublicURL: srv.URL, Key: []byte(strings.Repeat("s", 32))}
	}
	server := api.New(cfg)
	mux.Handle("/api/", server.Routes())
	if sso := server.SSORoutes(); sso != nil {
		mux.Handle("GET /auth/sso", sso)
		mux.Handle("GET /auth/callback", sso)
	}
	mux.Handle("GET /auth/desktop", server.DesktopRoutes())
	mux.Handle("POST /auth/desktop", server.DesktopRoutes())
	if _, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), "ada@acme.test", "Ada", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	idp.SignInAs(testidp.User{Subject: "ada-at-idp", Email: "ada@acme.test", Name: "Ada"})
}

// app is the desktop app's half: a verifier and the address it opens.
type app struct {
	verifier, challenge, state string
}

func newApp() app {
	verifier := strings.Repeat("v", 43) + uuid.NewString()
	sum := sha256.Sum256([]byte(verifier))
	return app{verifier: verifier, challenge: base64.RawURLEncoding.EncodeToString(sum[:]), state: "state-" + uuid.NewString()[:8]}
}

func (a app) start() string {
	return "/auth/desktop?" + url.Values{"port": {"53682"}, "challenge": {a.challenge}, "state": {a.state}}.Encode()
}

// confirm presses Continue on the page and returns where the browser goes.
func (b *browser) confirm(page string, fetchSite string) *http.Response {
	b.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+page, nil)
	if fetchSite != "" {
		req.Header.Set("Sec-Fetch-Site", fetchSite)
	}
	resp, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// trade is the app trading a code for a session.
func trade(t *testing.T, code, verifier string) (*http.Response, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"code": code, "verifier": verifier})
	resp, err := http.Post(srv.URL+"/api/auth/desktop/token", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestDesktopSignsInThroughSingleSignOn(t *testing.T) {
	setupDesktop(t, true)
	a := newApp()
	b := newBrowser(t)

	// Not signed in: the browser goes through the provider and comes back.
	toSSO := b.redirect(srv.URL + a.start())
	if !strings.HasPrefix(toSSO, "/auth/sso?return=") {
		t.Fatalf("not signed in went to %q, want single sign-on", toSSO)
	}
	back := b.signIn(toSSO)
	if back != a.start() {
		t.Fatalf("after sign-in went to %q, want the desktop page %q", back, a.start())
	}

	// Signed in: the page asks.
	resp, err := b.http.Get(srv.URL + back)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "Ada") || !strings.Contains(string(page), "<form method=\"post\"") {
		t.Fatalf("page: %d %s", resp.StatusCode, page)
	}

	// Continue: back to the app's loopback address with a code.
	resp = b.confirm(back, "same-origin")
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(loc, "http://127.0.0.1:53682/callback?") {
		t.Fatalf("continue: %d to %q", resp.StatusCode, loc)
	}
	q := mustQuery(t, loc)
	if q.Get("state") != a.state || q.Get("code") == "" {
		t.Fatalf("callback query: %v", q)
	}

	// The app trades it for a session of its own.
	got, body := trade(t, q.Get("code"), a.verifier)
	user, _ := body["user"].(map[string]any)
	if got.StatusCode != http.StatusOK || user["email"] != "ada@acme.test" {
		t.Fatalf("trade: %d %v", got.StatusCode, body)
	}
	var session *http.Cookie
	for _, c := range got.Cookies() {
		if c.Name == auth.CookieName(false) {
			session = c
		}
	}
	if session == nil || session.Value == "" {
		t.Fatal("no session cookie for the app")
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/auth/me", nil)
	req.AddCookie(session)
	me, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	me.Body.Close()
	if me.StatusCode != http.StatusOK {
		t.Fatalf("the app's session does not work: %d", me.StatusCode)
	}

	// A code is good once.
	if again, _ := trade(t, q.Get("code"), a.verifier); again.StatusCode == http.StatusOK {
		t.Fatal("the same code worked twice")
	}
}

func TestDesktopCodeNeedsTheAppsVerifier(t *testing.T) {
	setupDesktop(t, true)
	a := newApp()
	b := newBrowser(t)
	back := b.signIn(b.redirect(srv.URL + a.start()))
	q := mustQuery(t, b.confirm(back, "same-origin").Header.Get("Location"))
	if got, _ := trade(t, q.Get("code"), newApp().verifier); got.StatusCode == http.StatusOK {
		t.Fatal("a code worked with another app's verifier")
	}
	if got, _ := trade(t, q.Get("code")+"x", a.verifier); got.StatusCode == http.StatusOK {
		t.Fatal("a tampered code worked")
	}
	// The right verifier still works: the failures did not use the code up.
	if got, body := trade(t, q.Get("code"), a.verifier); got.StatusCode != http.StatusOK {
		t.Fatalf("trade: %d %v", got.StatusCode, body)
	}
}

func TestDesktopWithoutSingleSignOnUsesThePasswordPage(t *testing.T) {
	setupDesktop(t, false)
	a := newApp()
	loc := newBrowser(t).redirect(srv.URL + a.start())
	if loc != "/login?return="+url.QueryEscape(a.start()) {
		t.Fatalf("not signed in went to %q", loc)
	}
}

func TestDesktopRefusesAnotherSitesForm(t *testing.T) {
	setupDesktop(t, true)
	a := newApp()
	b := newBrowser(t)
	back := b.signIn(b.redirect(srv.URL + a.start()))
	if resp := b.confirm(back, "cross-site"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site post: %d, want 403", resp.StatusCode)
	}
}

func TestDesktopRefusesABadLink(t *testing.T) {
	setupDesktop(t, true)
	a := newApp()
	for _, bad := range []string{
		"/auth/desktop?port=80&challenge=" + a.challenge + "&state=" + a.state,
		"/auth/desktop?port=53682&challenge=short&state=" + a.state,
		"/auth/desktop?port=53682&challenge=" + a.challenge + "&state=x",
		"/auth/desktop?port=evil.example:443&challenge=" + a.challenge + "&state=" + a.state,
	} {
		resp, err := http.Get(srv.URL + bad)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, resp.StatusCode)
		}
	}
}
