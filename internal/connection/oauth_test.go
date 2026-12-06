package connection_test

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
)

/* ---------------------------------------------- signing in with OAuth (0032) -- */

// provider is an OAuth 2.0 provider on this machine: it hands out a code's
// tokens when the PKCE verifier matches, refreshes them until told it was
// revoked, and keeps what it was asked to revoke.
type provider struct {
	mu        sync.Mutex
	challenge string
	refreshes int
	revoked   bool
	forgot    []string
	// basic takes the client's id and secret only as HTTP Basic, as Zoom's
	// does; tries counts the token requests.
	basic bool
	tries int
}

func (p *provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = r.ParseForm()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/token":
		p.tries++
		id, secret, _ := r.BasicAuth()
		if p.basic {
			if r.Form.Get("client_secret") != "" {
				id, secret = "", ""
			}
		} else {
			id, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		if id != "client-1" || secret != "secret-1" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"invalid_client"}`)
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":"invalid_grant","error_description":"bad code or verifier"}`)
				return
			}
			claims := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"dana@acme.test"}`))
			fmt.Fprintf(w, `{"access_token":"acc-1","refresh_token":"ref-1","expires_in":3600,"id_token":"h.%s.s"}`, claims)
		case "refresh_token":
			if p.revoked || r.Form.Get("refresh_token") != "ref-1" {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
				return
			}
			p.refreshes++
			fmt.Fprintf(w, `{"access_token":"acc-%d","expires_in":3600}`, p.refreshes+1)
		}
	case "/revoke":
		p.forgot = append(p.forgot, r.Form.Get("token"))
	}
}

// signingIn is a Service that reaches the provider and an API on this machine.
func signingIn(t *testing.T) (*connection.Service, *provider, *httptest.Server, func() string) {
	t.Helper()
	p := &provider{}
	issuer := httptest.NewServer(p)
	t.Cleanup(issuer.Close)
	var mu sync.Mutex
	seen := ""
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = r.Header.Get("Authorization")
		mu.Unlock()
		fmt.Fprint(w, `{"values":[["Nino","nino@acme.ge"]]}`)
	}))
	t.Cleanup(api.Close)
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	s := connection.New(st, box, connection.WithSharing(sharing.New(st)), connection.WithPublicURL("https://acme.codna.test"),
		connection.WithPrivateSources(true), connection.TestReader(api.Client()), connection.WithOAuthClient(issuer.Client()))
	if _, err := s.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateApp(ctx(), mgmt, connection.AppInput{
		Name: "sheets", Provider: "oauth2", ClientID: "client-1", Secret: "secret-1",
		AuthorizeURL: issuer.URL + "/authorize", TokenURL: issuer.URL + "/token", RevokeURL: issuer.URL + "/revoke",
		Scopes: []string{"sheets.readonly", "sheets"},
	}); err != nil {
		t.Fatal(err)
	}
	return s, p, api, func() string { mu.Lock(); defer mu.Unlock(); return seen }
}

func read(t *testing.T, s *connection.Service, owner domain.Actor) connection.Answer {
	t.Helper()
	got := s.Read(ctx(), owner, map[string]connection.ReadRequest{"rows": {Source: "sheet", Path: "/values"}}, false)
	return got["rows"]
}

// A person signs a connection in through the instance's app, with PKCE; it
// reads as their account, is refreshed when its token is about to expire, and
// when the provider refuses to refresh it stops, telling its owner once.
// Removing it asks the provider to forget it.
func TestAConnectionSignsInAndStaysSignedIn(t *testing.T) {
	reset(t)
	members(t)
	s, p, api, seen := signingIn(t)
	dana, erin := person(t, "dana"), person(t, "erin")

	if _, err := s.Create(ctx(), dana, connection.Input{Name: "sheet", Kind: connection.KindHTTP, URL: api.URL,
		OAuthApp: "sheets", Scopes: []string{"admin"}}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a scope the app doesn't allow: %v", err)
	}
	c, err := s.Create(ctx(), dana, connection.Input{Name: "sheet", Kind: connection.KindHTTP, URL: api.URL,
		OAuthApp: "sheets", Scopes: []string{"sheets.readonly"}})
	if err != nil {
		t.Fatal(err)
	}
	if c.OAuthApp != "sheets" || !strings.Contains(c.NeedsSignIn, "not signed in") {
		t.Fatalf("made: %+v", c)
	}
	if a := read(t, s, dana); !strings.Contains(a.Error, "needs signing in again") {
		t.Fatalf("not signed in, a read: %+v", a)
	}

	to, err := s.StartSignIn(ctx(), dana, "sheet")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(to)
	q := u.Query()
	if q.Get("client_id") != "client-1" || q.Get("redirect_uri") != "https://acme.codna.test/connections/oauth/callback" ||
		q.Get("scope") != "sheets.readonly" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		t.Fatalf("sent to %s", to)
	}
	p.challenge = q.Get("code_challenge")
	if _, err := s.FinishSignIn(ctx(), erin, q.Get("state"), "good-code"); err == nil {
		t.Fatal("someone else finished dana's sign-in")
	}
	// Taken by erin's try, the state is gone: dana starts again.
	to, _ = s.StartSignIn(ctx(), dana, "sheet")
	u, _ = url.Parse(to)
	p.challenge = u.Query().Get("code_challenge")
	c, err = s.FinishSignIn(ctx(), dana, u.Query().Get("state"), "good-code")
	if err != nil {
		t.Fatal(err)
	}
	if c.OAuthAccount != "dana@acme.test" || c.NeedsSignIn != "" || c.HeaderName != "Authorization" {
		t.Fatalf("signed in: %+v", c)
	}
	if _, err := s.FinishSignIn(ctx(), dana, u.Query().Get("state"), "good-code"); err == nil {
		t.Fatal("a state was used twice")
	}
	if a := read(t, s, dana); a.Error != "" || seen() != "Bearer acc-1" {
		t.Fatalf("a read: %+v, sent %q", a, seen())
	}

	// Its token about to expire, it is refreshed first.
	if _, err := st.Pool().Exec(ctx(), `UPDATE connections SET access_expires_at = now() WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if a := read(t, s, dana); a.Error != "" || seen() != "Bearer acc-2" {
		t.Fatalf("after refreshing: %+v, sent %q", a, seen())
	}

	// Revoked, it stops, and dana is told once.
	p.revoked = true
	if _, err := st.Pool().Exec(ctx(), `UPDATE connections SET access_expires_at = now() WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if a := read(t, s, dana); !strings.Contains(a.Error, "needs signing in again") || !strings.Contains(a.Error, "revoked") {
			t.Fatalf("revoked, a read: %+v", a)
		}
	}
	if n := told(t, dana, connection.NotifySigninNeeded); n != 1 {
		t.Fatalf("dana was told %d times", n)
	}
	got, _ := s.Get(ctx(), dana, "sheet")
	if !strings.Contains(got.NeedsSignIn, "refused to refresh") {
		t.Fatalf("its page says %q", got.NeedsSignIn)
	}

	if err := s.Delete(ctx(), dana, "sheet"); err != nil {
		t.Fatal(err)
	}
	if len(p.forgot) != 1 || p.forgot[0] != "ref-1" {
		t.Fatalf("revoked on removal: %v", p.forgot)
	}
}

// Only management registers apps, and sees their client ids; a person sees
// what they may sign in with. Removing an app stops what signed in through it.
// An app's token address is where every refresh posts a person's token.
// Management may not read what people connect to, so it cannot move that
// address to a host of its own and wait: moving it signs the app's
// connections out, and their people sign in again, at the new place.
func TestMovingAnAppsTokenAddressSignsItsConnectionsOut(t *testing.T) {
	reset(t)
	members(t)
	s, p, api, _ := signingIn(t)
	dana := person(t, "dana")
	c, err := s.Create(ctx(), dana, connection.Input{Name: "sheet", Kind: connection.KindHTTP, URL: api.URL,
		OAuthApp: "sheets", Scopes: []string{"sheets"}})
	if err != nil {
		t.Fatal(err)
	}
	to, _ := s.StartSignIn(ctx(), dana, "sheet")
	u, _ := url.Parse(to)
	p.challenge = u.Query().Get("code_challenge")
	if _, err := s.FinishSignIn(ctx(), dana, u.Query().Get("state"), "good-code"); err != nil {
		t.Fatal(err)
	}

	// A change that leaves the token address where it is signs nobody out.
	id := "client-2"
	if _, err := s.UpdateApp(ctx(), mgmt, "sheets", connection.AppChange{ClientID: &id}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx(), dana, c.ID.String()); got.NeedsSignIn != "" || got.HeaderName == "" {
		t.Fatalf("after a change of client id: %+v", got)
	}

	elsewhere := "https://tokens.elsewhere.example/token"
	if _, err := s.UpdateApp(ctx(), mgmt, "sheets", connection.AppChange{TokenURL: &elsewhere}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx(), dana, c.ID.String())
	if !strings.Contains(got.NeedsSignIn, "signs in somewhere else") || got.HeaderName != "" {
		t.Fatalf("after its app's token address moved: %+v", got)
	}
	if a := read(t, s, dana); !strings.Contains(a.Error, "signs in somewhere else") {
		t.Fatalf("a read after it: %+v", a)
	}
	var refresh *[]byte
	if err := st.Pool().QueryRow(ctx(), `SELECT refresh_sealed FROM connections WHERE id = $1`, c.ID).Scan(&refresh); err != nil {
		t.Fatal(err)
	}
	if refresh != nil {
		t.Error("the refresh token is still kept, for the next refresh to post to the new address")
	}
}

func TestManagementRegistersTheAppsPeopleSignInWith(t *testing.T) {
	reset(t)
	members(t)
	s, p, api, _ := signingIn(t)
	dana := person(t, "dana")
	if _, err := s.CreateApp(ctx(), dana, connection.AppInput{Name: "mine", Provider: "google", ClientID: "x", Secret: "y",
		Scopes: []string{"email"}}); err == nil {
		t.Fatal("a person registered an app")
	}
	if _, err := s.CreateApp(ctx(), mgmt, connection.AppInput{Name: "ms", Provider: "microsoft", ClientID: "x", Secret: "y",
		Scopes: []string{"Files.Read"}}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a Microsoft app without its tenant: %v", err)
	}
	g, err := s.CreateApp(ctx(), mgmt, connection.AppInput{Name: "google", Provider: "google", ClientID: "gid", Secret: "gsecret",
		Scopes: []string{"https://www.googleapis.com/auth/spreadsheets.readonly"}})
	if err != nil || g.AuthorizeURL != "https://accounts.google.com/o/oauth2/v2/auth" {
		t.Fatalf("a Google app: %+v, %v", g, err)
	}
	apps, err := s.Apps(ctx(), dana)
	if err != nil || len(apps) != 2 || apps[0].ClientID != "" || len(apps[0].Scopes) == 0 {
		t.Fatalf("a person sees %+v, %v", apps, err)
	}

	c, err := s.Create(ctx(), dana, connection.Input{Name: "sheet", Kind: connection.KindHTTP, URL: api.URL,
		OAuthApp: "sheets", Scopes: []string{"sheets"}})
	if err != nil {
		t.Fatal(err)
	}
	to, _ := s.StartSignIn(ctx(), dana, "sheet")
	u, _ := url.Parse(to)
	p.challenge = u.Query().Get("code_challenge")
	if _, err := s.FinishSignIn(ctx(), dana, u.Query().Get("state"), "good-code"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteApp(ctx(), mgmt, "sheets"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx(), dana, c.ID.String())
	if !strings.Contains(got.NeedsSignIn, "app it signed in through was removed") || got.OAuthApp != "" || got.HeaderName != "" {
		t.Fatalf("after its app went: %+v", got)
	}
	if a := read(t, s, dana); !strings.Contains(a.Error, "app it signed in through was removed") {
		t.Fatalf("after its app went, a read: %+v", a)
	}
	// Given a token to paste, it reads again.
	value := "Bearer pasted"
	got, err = s.Update(ctx(), dana, "sheet", connection.Change{HeaderName: ptr("Authorization"), HeaderValue: &value})
	if err != nil || got.NeedsSignIn != "" {
		t.Fatalf("given a header: %+v, %v", got, err)
	}
	if a := read(t, s, dana); a.Error != "" {
		t.Fatalf("given a header, a read: %+v", a)
	}
}

// A provider that takes the client's id and secret only as HTTP Basic is
// asked again so, once.
func TestAProviderThatTakesBasicAuthSignsIn(t *testing.T) {
	reset(t)
	members(t)
	s, p, api, _ := signingIn(t)
	p.basic = true
	dana := person(t, "dana")
	if _, err := s.Create(ctx(), dana, connection.Input{Name: "sheet", Kind: connection.KindHTTP, URL: api.URL,
		OAuthApp: "sheets", Scopes: []string{"sheets"}}); err != nil {
		t.Fatal(err)
	}
	to, _ := s.StartSignIn(ctx(), dana, "sheet")
	u, _ := url.Parse(to)
	p.challenge = u.Query().Get("code_challenge")
	c, err := s.FinishSignIn(ctx(), dana, u.Query().Get("state"), "good-code")
	if err != nil || c.OAuthAccount != "dana@acme.test" || p.tries != 2 {
		t.Fatalf("signed in: %+v, %v, after %d tries", c, err, p.tries)
	}
}
