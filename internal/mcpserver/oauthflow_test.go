package mcpserver_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// This drives the OAuth authorization-code + PKCE flow against a real Dex and
// ends by calling CoDNA's MCP endpoint with the resulting token.
//
// Every other test here signs its own tokens, which proves CoDNA verifies them
// correctly but says nothing about whether a client can actually *obtain* one.
// That handshake -- discovery, redirect URIs, PKCE, the code exchange -- is
// where MCP integrations usually break, and it involves three parties none of
// which are exercised by a self-signed token.
//
// Skips unless Dex and CoDNA are both running:
//
//	podman compose --profile dev up -d
//	make run
//	go test ./internal/mcpserver/ -run TestOAuthAuthorizationCodeFlow
//
// A token introduces nobody (docs/adr/0012, amended 2026-12-05): with the web
// sign-in through Dex on, as .env.example has it, admin@codna.local must have
// signed in to the web app with "Continue with SSO" once before this passes.

const (
	dexDefault   = "http://127.0.0.1:5556"
	codnaDefault = "http://127.0.0.1:8080"
	// Matches a redirect URI registered in deploy/dev/dex.yaml. A mismatch
	// here is the single most common cause of a failed OAuth integration.
	devRedirectURI = "http://localhost:33418/oauth/callback"
)

func TestOAuthAuthorizationCodeFlow(t *testing.T) {
	dex := envOr("CODNA_DEX_URL", dexDefault)
	codna := envOr("CODNA_URL", codnaDefault)

	client := &http.Client{Timeout: 10 * time.Second}
	if _, err := client.Get(dex + "/.well-known/openid-configuration"); err != nil {
		t.Skipf("dex not running at %s", dex)
	}
	if _, err := client.Get(codna + "/healthz"); err != nil {
		t.Skipf("codna not running at %s", codna)
	}

	// 1. What an MCP client sees first: which authorization server to use.
	var resourceMeta struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	getJSON(t, client, codna+"/.well-known/oauth-protected-resource", &resourceMeta)
	if len(resourceMeta.AuthorizationServers) == 0 {
		t.Fatal("resource metadata names no authorization server")
	}

	var asMeta struct {
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		RegistrationEndpoint  string   `json:"registration_endpoint"`
		CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
	}
	getJSON(t, client, dex+"/.well-known/openid-configuration", &asMeta)

	if !contains(asMeta.CodeChallengeMethods, "S256") {
		t.Fatal("authorization server does not advertise S256; PKCE is required by MCP")
	}

	// Recorded rather than asserted: Dex has no Dynamic Client Registration,
	// so a client cannot register itself and must be configured with a client
	// id. If this ever becomes non-empty, local one-click auth is possible and
	// docs/mcp.md should be updated.
	if asMeta.RegistrationEndpoint != "" {
		t.Logf("note: authorization server now supports DCR at %s", asMeta.RegistrationEndpoint)
	}

	// 2. PKCE.
	verifier := randomString(t, 32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := randomString(t, 16)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	// Redirects are followed manually so the authorization code can be caught
	// at the callback URL, which no server is listening on.
	browser := &http.Client{
		Jar:     jar,
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 3. Authorization request.
	authURL := asMeta.AuthorizationEndpoint + "?" + url.Values{
		"client_id":             {"codna-mcp"},
		"redirect_uri":          {devRedirectURI},
		"response_type":         {"code"},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}.Encode()

	resp := do(t, browser, "GET", authURL, nil)
	location := resp.Header.Get("Location")
	if resp.StatusCode/100 != 3 || location == "" {
		t.Fatalf("authorization request did not redirect: HTTP %d", resp.StatusCode)
	}

	// 4. Log in at the connector.
	//
	// Dex may redirect once or twice before rendering the form -- straight to
	// the local connector when it is the only one, via a connector chooser
	// when it is not -- so follow until a page actually arrives.
	loginURL := resolve(t, dex, location)
	var page string
	for range 5 {
		resp = do(t, browser, "GET", loginURL, nil)
		if resp.StatusCode/100 == 3 {
			loginURL = resolve(t, loginURL, resp.Header.Get("Location"))
			continue
		}
		page = readAll(t, resp)
		break
	}
	action := regexp.MustCompile(`action="([^"]+)"`).FindStringSubmatch(page)
	if action == nil {
		t.Fatalf("no login form after following redirects; stopped at %s", loginURL)
	}
	// The action is HTML-escaped: "&amp;" must be unescaped or the query
	// string arrives as a single malformed parameter.
	postURL := resolve(t, loginURL, html.UnescapeString(action[1]))

	resp = do(t, browser, "POST", postURL, strings.NewReader(url.Values{
		"login":    {"admin@codna.local"},
		"password": {"codna-dev-password"},
	}.Encode()))
	if resp.StatusCode/100 != 3 {
		t.Fatalf("login did not redirect: HTTP %d (credentials in deploy/dev/dex.yaml)", resp.StatusCode)
	}

	// 5. Follow approval through to the callback and take the code.
	next := resolve(t, dex, resp.Header.Get("Location"))
	var code string
	for range 8 {
		if strings.HasPrefix(next, devRedirectURI) {
			q := mustParse(t, next).Query()
			code = q.Get("code")
			if got := q.Get("state"); got != state {
				t.Fatalf("state mismatch: %q vs %q -- a CSRF check would fail here", got, state)
			}
			break
		}
		resp = do(t, browser, "GET", next, nil)
		if resp.StatusCode/100 != 3 {
			t.Fatalf("stopped at %s with HTTP %d", next, resp.StatusCode)
		}
		next = resolve(t, next, resp.Header.Get("Location"))
	}
	if code == "" {
		t.Fatal("no authorization code was issued")
	}

	// 6. Exchange the code, proving possession of the PKCE verifier.
	var tokens struct {
		IDToken string `json:"id_token"`
	}
	postForm(t, client, asMeta.TokenEndpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {devRedirectURI},
		"client_id":     {"codna-mcp"},
		"client_secret": {"codna-dev-mcp-secret"},
		"code_verifier": {verifier},
	}, &tokens)
	if tokens.IDToken == "" {
		t.Fatal("no id_token returned")
	}

	t.Run("a wrong PKCE verifier is rejected", func(t *testing.T) {
		// The code is already spent, so this checks the endpoint refuses
		// rather than that it validates the challenge -- but a 200 here would
		// mean replay is possible, which is worth knowing either way.
		var out map[string]any
		status := postFormStatus(t, client, asMeta.TokenEndpoint, url.Values{
			"grant_type": {"authorization_code"}, "code": {code},
			"redirect_uri": {devRedirectURI}, "client_id": {"codna-mcp"},
			"client_secret": {"codna-dev-mcp-secret"},
			"code_verifier": {randomString(t, 32)},
		}, &out)
		if status == http.StatusOK {
			t.Error("an authorization code was accepted twice")
		}
	})

	// 7. The whole point: does that token open the MCP endpoint?
	req, err := http.NewRequest("POST", codna+"/mcp", strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"oauth-flow-test","version":"1"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tokens.IDToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	mcpResp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer mcpResp.Body.Close()
	body, _ := io.ReadAll(mcpResp.Body)
	if mcpResp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("MCP refused the token: %s\n(has admin@codna.local signed in to the web app through Dex once? A token links nobody)",
			truncate(string(body), 300))
	}
	if mcpResp.StatusCode != http.StatusOK {
		t.Fatalf("MCP initialize = HTTP %d: %s", mcpResp.StatusCode, truncate(string(body), 300))
	}
	if !strings.Contains(string(body), `"serverInfo"`) {
		t.Fatalf("MCP did not initialize: %s", truncate(string(body), 300))
	}

	// 8. The agent is told whose knowledge base this is, when the instance
	// says: a model connected to two CoDNA instances otherwise sees two servers with
	// the same name. The serve command once forgot to pass it on.
	var version struct {
		OrgName string `json:"org_name"`
	}
	getJSON(t, client, codna+"/version", &version)
	if version.OrgName != "" && !strings.Contains(string(body), version.OrgName+" knowledge base") {
		t.Errorf("MCP initialize does not name %q: %s", version.OrgName, truncate(string(body), 300))
	}
}

/* ------------------------------------------------------------- helpers -- */

func do(t *testing.T, c *http.Client, method, u string, body io.Reader) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, u, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func getJSON(t *testing.T, c *http.Client, u string, into any) {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		t.Fatalf("decode %s: %v", u, err)
	}
}

func postForm(t *testing.T, c *http.Client, u string, form url.Values, into any) {
	t.Helper()
	if status := postFormStatus(t, c, u, form, into); status != http.StatusOK {
		t.Fatalf("POST %s = HTTP %d", u, status)
	}
}

func postFormStatus(t *testing.T, c *http.Client, u string, form url.Values, into any) int {
	t.Helper()
	resp, err := c.PostForm(u, form)
	if err != nil {
		t.Fatalf("POST %s: %v", u, err)
	}
	defer resp.Body.Close()
	_ = json.NewDecoder(resp.Body).Decode(into)
	return resp.StatusCode
}

func resolve(t *testing.T, base, ref string) string {
	t.Helper()
	b := mustParse(t, base)
	r, err := url.Parse(ref)
	if err != nil {
		t.Fatalf("parse %q: %v", ref, err)
	}
	return b.ResolveReference(r).String()
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u
}

func randomString(t *testing.T, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
