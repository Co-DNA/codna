package api_test

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
	"github.com/Co-DNA/codna/internal/testidp"
)

// The web UI's sign-in through the identity provider, driven end to end
// against testidp. Redirects are followed by hand so every hop is checked:
// CoDNA to the provider, the provider back to /auth/callback, and CoDNA on to
// where the person was going.

const webClient = "codna-web"

func setupSSO(t *testing.T, autoProvision bool) *testidp.IdP {
	t.Helper()
	if !haveStore {
		t.Skip("no database")
	}
	if err := testdb.Reset(context.Background(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}

	idp = testidp.New(t)
	authSvc = auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
		Issuer: idp.Issuer(), Audience: "codna-mcp", AutoProvision: autoProvision,
	})))

	mux := http.NewServeMux()
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	server := api.New(api.Config{
		Auth: authSvc, People: people.New(st),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Instance: api.Instance{ID: "test-instance-id", OrgName: "Acme", PublicURL: srv.URL},
		SSO: &api.SSOConfig{
			ClientID: webClient, PublicURL: srv.URL,
			Key: []byte(strings.Repeat("s", 32)),
		},
	})
	mux.Handle("/api/", server.Routes())
	sso := server.SSORoutes()
	mux.Handle("GET /auth/sso", sso)
	mux.Handle("GET /auth/callback", sso)
	return idp
}

// browser keeps cookies and stops at every redirect.
type browser struct {
	t    *testing.T
	http *http.Client
}

func newBrowser(t *testing.T) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &browser{t: t, http: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// redirect GETs a URL and returns where it redirects to.
func (b *browser) redirect(target string) string {
	b.t.Helper()
	resp, err := b.http.Get(target)
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		b.t.Fatalf("GET %s: status %d, want 302", target, resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

// toProvider starts a sign-in and returns the provider's answer: the
// /auth/callback URL it sends the browser back to.
func (b *browser) toProvider(start string) string {
	b.t.Helper()
	authorize := b.redirect(srv.URL + start)
	if !strings.HasPrefix(authorize, idp.Issuer()+"/auth?") {
		b.t.Fatalf("sign-in went to %s, not the provider", authorize)
	}
	q := mustQuery(b.t, authorize)
	if q.Get("client_id") != webClient || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" ||
		q.Get("redirect_uri") != srv.URL+"/auth/callback" ||
		!strings.Contains(q.Get("scope"), "email") {
		b.t.Fatalf("authorization request is missing something: %v", q)
	}
	return b.redirect(authorize)
}

// signIn goes all the way and returns where CoDNA finally sends the browser.
func (b *browser) signIn(start string) string {
	b.t.Helper()
	return b.redirect(b.toProvider(start))
}

func (b *browser) me() (int, map[string]any) {
	b.t.Helper()
	resp, err := b.http.Get(srv.URL + "/api/auth/me")
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	user, _ := body["user"].(map[string]any)
	return resp.StatusCode, user
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func TestSSOSignsInAnAccountMadeForSingleSignOn(t *testing.T) {
	setupSSO(t, false)
	// The hosted flow: `codna bootstrap --sso-only` makes the first person
	// with no password at all.
	if _, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), "ada@acme.test", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	idp.SignInAs(testidp.User{Subject: "ada-at-idp", Email: "ada@acme.test", Name: "Ada"})

	b := newBrowser(t)
	if final := b.signIn("/auth/sso?return=/d/wiki:handbook"); final != "/d/wiki:handbook" {
		t.Fatalf("after sign-in went to %q, want the page the person was on", final)
	}
	status, user := b.me()
	if status != http.StatusOK || user["email"] != "ada@acme.test" || user["kind"] != "person" {
		t.Fatalf("me: %d %v", status, user)
	}
	if user["has_password"] != false {
		t.Errorf("has_password = %v; an SSO-only account must not be offered a password form", user["has_password"])
	}

	// The second sign-in finds the person by subject, not by email.
	b2 := newBrowser(t)
	if final := b2.signIn("/auth/sso"); final != "/" {
		t.Fatalf("second sign-in went to %q", final)
	}
}

func TestSSOAndPasswordsReportHasPassword(t *testing.T) {
	setupSSO(t, false)
	if _, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), "bo@acme.test", "Bo", "a-long-enough-password"); err != nil {
		t.Fatal(err)
	}

	c := newClient(t)
	status, body := c.do("POST", "/api/auth/login", map[string]string{"email": "bo@acme.test", "password": "a-long-enough-password"})
	if status != http.StatusOK || body["user"].(map[string]any)["has_password"] != true {
		t.Fatalf("password login: %d %v", status, body)
	}

	idp.SignInAs(testidp.User{Subject: "bo-at-idp", Email: "bo@acme.test"})
	b := newBrowser(t)
	b.signIn("/auth/sso")
	if _, user := b.me(); user["has_password"] != true {
		t.Errorf("someone with a password who came through SSO: has_password = %v", user["has_password"])
	}
}

func TestSSOTurnsAwaySomeoneWithNoAccount(t *testing.T) {
	setupSSO(t, false)
	idp.SignInAs(testidp.User{Subject: "stranger", Email: "stranger@elsewhere.test"})

	b := newBrowser(t)
	if final := b.signIn("/auth/sso"); final != "/login?sso_error=no_account" {
		t.Fatalf("went to %q", final)
	}
	if status, _ := b.me(); status != http.StatusUnauthorized {
		t.Errorf("me: %d; no session should exist", status)
	}
}

func TestSSOTurnsAwayADeactivatedAccount(t *testing.T) {
	setupSSO(t, false)
	ctx := context.Background()
	actor, err := authSvc.CreatePerson(ctx, domain.Management(domain.AuthCLI, uuid.Nil), "cy@acme.test", "Cy", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetUserActive(ctx, sqlcgen.SetUserActiveParams{ID: actor.ID, IsActive: false}); err != nil {
		t.Fatal(err)
	}
	idp.SignInAs(testidp.User{Subject: "cy-at-idp", Email: "cy@acme.test"})

	if final := newBrowser(t).signIn("/auth/sso"); final != "/login?sso_error=inactive" {
		t.Fatalf("went to %q", final)
	}
}

func TestSSOCallbackNeedsTheBrowserThatStartedIt(t *testing.T) {
	setupSSO(t, false)
	if _, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), "di@acme.test", "Di", ""); err != nil {
		t.Fatal(err)
	}
	idp.SignInAs(testidp.User{Subject: "di-at-idp", Email: "di@acme.test"})

	// A callback URL handed to another browser -- a login CSRF -- has no
	// flow cookie to match and signs nobody in.
	callback := newBrowser(t).toProvider("/auth/sso")
	other := newBrowser(t)
	if final := other.redirect(callback); final != "/login?sso_error=expired" {
		t.Fatalf("callback in another browser went to %q", final)
	}
	if status, _ := other.me(); status != http.StatusUnauthorized {
		t.Error("the other browser was signed in")
	}

	// The same browser with the state changed is refused too.
	b := newBrowser(t)
	callback = b.toProvider("/auth/sso")
	u, _ := url.Parse(callback)
	q := u.Query()
	q.Set("state", "forged")
	u.RawQuery = q.Encode()
	if final := b.redirect(u.String()); final != "/login?sso_error=expired" {
		t.Fatalf("forged state went to %q", final)
	}
}

func TestSSOFlowWorksOnce(t *testing.T) {
	setupSSO(t, false)
	if _, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), "ed@acme.test", "Ed", ""); err != nil {
		t.Fatal(err)
	}
	idp.SignInAs(testidp.User{Subject: "ed-at-idp", Email: "ed@acme.test"})

	b := newBrowser(t)
	callback := b.toProvider("/auth/sso")
	if final := b.redirect(callback); final != "/" {
		t.Fatalf("first use went to %q", final)
	}
	if final := b.redirect(callback); final != "/login?sso_error=expired" {
		t.Fatalf("replayed callback went to %q", final)
	}
}

func TestSSORefusesAnIDTokenWithTheWrongNonce(t *testing.T) {
	setupSSO(t, false)
	if _, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), "fa@acme.test", "Fa", ""); err != nil {
		t.Fatal(err)
	}
	idp.SignInAs(testidp.User{Subject: "fa-at-idp", Email: "fa@acme.test"})
	idp.SendWrongNonce()

	if final := newBrowser(t).signIn("/auth/sso"); final != "/login?sso_error=failed" {
		t.Fatalf("went to %q", final)
	}
}

func TestSSOWhenThePersonCancels(t *testing.T) {
	setupSSO(t, false)
	idp.Refuse()
	if final := newBrowser(t).signIn("/auth/sso"); final != "/login?sso_error=denied" {
		t.Fatalf("went to %q", final)
	}
}

func TestSSOOnlyReturnsToThisSite(t *testing.T) {
	setupSSO(t, false)
	if _, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), "gu@acme.test", "Gu", ""); err != nil {
		t.Fatal(err)
	}
	idp.SignInAs(testidp.User{Subject: "gu-at-idp", Email: "gu@acme.test"})

	for _, ret := range []string{"https://evil.test/x", "//evil.test/x", `/\evil.test`, "javascript:alert(1)"} {
		if final := newBrowser(t).signIn("/auth/sso?return=" + url.QueryEscape(ret)); final != "/" {
			t.Errorf("return=%q led to %q, want /", ret, final)
		}
	}
}

// A link opened signed out -- from Slack, from an email -- ends at its page:
// with its query and its heading, and still after a first try that failed.
func TestSSOReturnsToTheWholeLink(t *testing.T) {
	setupSSO(t, false)
	if _, err := authSvc.CreatePerson(context.Background(), domain.Management(domain.AuthCLI, uuid.Nil), "hal@acme.test", "Hal", ""); err != nil {
		t.Fatal(err)
	}
	idp.SignInAs(testidp.User{Subject: "hal-at-idp", Email: "hal@acme.test"})

	for _, link := range []string{
		"/d/wiki:handbook#leave",
		"/browse?space=output&path=campaigns/daily",
		"/d/output:campaigns/daily/2026-11-04?v=3#sent-out",
	} {
		if final := newBrowser(t).signIn("/auth/sso?return=" + url.QueryEscape(link)); final != link {
			t.Errorf("return=%q led to %q", link, final)
		}
	}
}

func TestSSOThatFailsKeepsWhereThePersonWasGoing(t *testing.T) {
	setupSSO(t, false)
	idp.Refuse()
	start := "/auth/sso?return=" + url.QueryEscape("/d/wiki:handbook#leave")
	want := "/login?sso_error=denied&return=" + url.QueryEscape("/d/wiki:handbook#leave")
	if final := newBrowser(t).signIn(start); final != want {
		t.Fatalf("went to %q, want %q", final, want)
	}
	// Another site is not somewhere to go back to, failed or not.
	if final := newBrowser(t).signIn("/auth/sso?return=" + url.QueryEscape("//evil.test/x")); final != "/login?sso_error=denied" {
		t.Fatalf("went to %q", final)
	}
}

func TestSSOIsOffWithoutAWebClient(t *testing.T) {
	server := api.New(api.Config{Auth: auth.New(nil)})
	if server.SSORoutes() != nil {
		t.Error("SSORoutes should be nil when no web client is configured")
	}
}

// Over HTTPS the sign-in's own cookie is a __Host- cookie for the whole of
// this host, as the session's is: the browser keeps it only Secure, with no
// Domain, so another host under the same parent domain cannot set one in its
// place and have this browser finish a sign-in it started.
func TestSSOFlowCookieIsForThisHostOnly(t *testing.T) {
	setupSSO(t, false)
	server := api.New(api.Config{
		Auth: authSvc, People: people.New(st), SecureCookies: true,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Instance: api.Instance{ID: "test-instance-id", OrgName: "Acme", PublicURL: srv.URL},
		SSO:      &api.SSOConfig{ClientID: webClient, PublicURL: srv.URL, Key: []byte(strings.Repeat("s", 32))},
	})
	rec := httptest.NewRecorder()
	server.SSORoutes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/sso", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("start: status %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("set %d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != "__Host-codna_sso" || !c.Secure || c.Path != "/" || c.Domain != "" || !c.HttpOnly {
		t.Errorf("flow cookie = %s, want __Host-codna_sso, Secure, HttpOnly, Path=/, no Domain", c.String())
	}
}
