package connection

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Signing in with OAuth (docs/adr/0032). Management registers the instance's
// OAuth apps, each internal to the company's own Google Cloud project or
// Microsoft tenant, or any OAuth 2.0 provider by its addresses, with the
// scopes people may ask for. A person signs in for an http connection of
// their own, in CoDNA's pages; CoDNA keeps the tokens sealed and refreshes
// the access token before a read or a call needs it.

// The providers.
const (
	ProviderGoogle    = "google"
	ProviderMicrosoft = "microsoft"
	ProviderOAuth2    = "oauth2"
)

// NotifySigninNeeded tells a connection's owner it needs signing in again.
const NotifySigninNeeded = "connection.signin_needed"

const (
	// refreshAhead is how long before it expires an access token is
	// refreshed.
	refreshAhead = time.Minute
	// CallbackPath is where a provider sends a person back, on the
	// instance's own address.
	CallbackPath = "/connections/oauth/callback"
	// notSignedIn is what a connection made to sign in says until it has.
	notSignedIn = "it is not signed in yet"
)

// App is an OAuth app, as management sees it; never its secret.
type App struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Provider     string    `json:"provider"`
	ClientID     string    `json:"client_id,omitempty"`
	Tenant       string    `json:"tenant,omitempty"`
	AuthorizeURL string    `json:"authorize_url,omitempty"`
	TokenURL     string    `json:"token_url,omitempty"`
	RevokeURL    string    `json:"revoke_url,omitempty"`
	Scopes       []string  `json:"scopes"`
	// Uses is how many connections sign in through it, for management.
	Uses      int       `json:"uses,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// AppInput is an app to register.
type AppInput struct {
	Name, Provider, ClientID, Secret, Tenant string
	AuthorizeURL, TokenURL, RevokeURL        string
	Scopes                                   []string
}

// AppChange is what to change about one; nil leaves it.
type AppChange struct {
	ClientID, Secret, Tenant, AuthorizeURL, TokenURL, RevokeURL *string
	Scopes                                                      *[]string
}

// WithOAuthClient sends sign-ins' and refreshes' requests through c. Tests
// only, to reach a provider on this machine.
func WithOAuthClient(c *http.Client) Option { return func(s *Service) { s.oauth = c } }

// RedirectURL is the address to register with a provider.
func (s *Service) RedirectURL() string {
	base := s.publicURL
	if base == "" {
		base = "https://<this CoDNA>"
	}
	return base + CallbackPath
}

/* ------------------------------------------------------------ the apps -- */

// Apps answers the instance's OAuth apps. Management sees each in full, with
// how many connections use it; a person, the name, provider and scopes they
// may sign in with.
func (s *Service) Apps(ctx context.Context, actor domain.Actor) ([]App, error) {
	rows, err := s.store.ListOAuthApps(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the sign-in apps: %w", err)
	}
	out := make([]App, 0, len(rows))
	for _, r := range rows {
		a := viewApp(r)
		if actor.IsManagement() {
			n, err := s.store.OAuthAppUses(ctx, &r.ID)
			if err != nil {
				return nil, err
			}
			a.Uses = int(n)
		} else {
			a.ClientID, a.Tenant, a.AuthorizeURL, a.TokenURL, a.RevokeURL = "", "", "", "", ""
		}
		out = append(out, a)
	}
	return out, nil
}

// CreateApp registers an OAuth app. Management only, and audited without its
// secret.
func (s *Service) CreateApp(ctx context.Context, actor domain.Actor, in AppInput) (App, error) {
	if err := managementOnly(actor, "register a sign-in app"); err != nil {
		return App{}, err
	}
	name := strings.ToLower(strings.TrimSpace(in.Name))
	if !nameRe.MatchString(name) {
		return App{}, domain.Invalid("an app's name is lowercase letters, digits and hyphens, such as google")
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	urls, err := appURLs(provider, strings.TrimSpace(in.Tenant), in.AuthorizeURL, in.TokenURL, in.RevokeURL)
	if err != nil {
		return App{}, err
	}
	clientID, secret := strings.TrimSpace(in.ClientID), strings.TrimSpace(in.Secret)
	if clientID == "" || secret == "" {
		return App{}, domain.Invalid("an app needs the client id and secret its provider gave it")
	}
	scopes, err := checkScopes(in.Scopes)
	if err != nil {
		return App{}, err
	}
	sealed, err := s.seal(secret)
	if err != nil {
		return App{}, err
	}
	var row sqlcgen.OauthApp
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.CreateOAuthApp(ctx, sqlcgen.CreateOAuthAppParams{
			ID: domain.NewID(), Name: name, Provider: provider, ClientID: clientID, SecretSealed: sealed,
			Tenant: optional(urls.tenant), AuthorizeUrl: urls.authorize, TokenUrl: urls.token,
			RevokeUrl: optional(urls.revoke), Scopes: scopes,
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "oauth.app.create",
			Details: map[string]any{"name": name, "provider": provider, "scopes": scopes}})
	})
	if store.IsUniqueViolation(err) {
		return App{}, domain.Conflict("there is already a sign-in app called %s", name)
	}
	if err != nil {
		return App{}, fmt.Errorf("register the app: %w", err)
	}
	return viewApp(row), nil
}

// UpdateApp changes one. Management only, and audited by what changed.
func (s *Service) UpdateApp(ctx context.Context, actor domain.Actor, name string, ch AppChange) (App, error) {
	if err := managementOnly(actor, "change a sign-in app"); err != nil {
		return App{}, err
	}
	row, err := s.store.GetOAuthAppByName(ctx, strings.ToLower(strings.TrimSpace(name)))
	if store.IsNotFound(err) {
		return App{}, domain.DeniedRead("sign-in app " + name)
	}
	if err != nil {
		return App{}, err
	}
	pick := func(now string, given *string) string {
		if given != nil {
			return strings.TrimSpace(*given)
		}
		return now
	}
	var changed []string
	for field, given := range map[string]*string{"client_id": ch.ClientID, "secret": ch.Secret, "tenant": ch.Tenant,
		"authorize_url": ch.AuthorizeURL, "token_url": ch.TokenURL, "revoke_url": ch.RevokeURL} {
		if given != nil {
			changed = append(changed, field)
		}
	}
	tenant := pick(deref(row.Tenant), ch.Tenant)
	authorize, token, revoke := pick(row.AuthorizeUrl, ch.AuthorizeURL), pick(row.TokenUrl, ch.TokenURL), pick(deref(row.RevokeUrl), ch.RevokeURL)
	if row.Provider != ProviderOAuth2 && ch.Tenant != nil {
		authorize, token, revoke = "", "", "" // the provider's own, for the new tenant
	}
	urls, err := appURLs(row.Provider, tenant, authorize, token, revoke)
	if err != nil {
		return App{}, err
	}
	scopes := row.Scopes
	if ch.Scopes != nil {
		if scopes, err = checkScopes(*ch.Scopes); err != nil {
			return App{}, err
		}
		changed = append(changed, "scopes")
	}
	sealed := row.SecretSealed
	if ch.Secret != nil {
		if sealed, err = s.seal(strings.TrimSpace(*ch.Secret)); err != nil {
			return App{}, err
		}
	}
	if len(changed) == 0 {
		return App{}, domain.Invalid("nothing to change")
	}
	slices.Sort(changed)
	// Where refresh tokens are posted. Moved to another host, the next
	// refresh would hand every connection's token to whoever is there, and
	// management, which may not read what people connect to, could name a
	// host of its own. So the connections are signed out with the change:
	// their people sign in again, at the new place, and see where.
	moved := hostOf(urls.token) != hostOf(row.TokenUrl)
	var signedOut int64
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		id, name := row.ID, row.Name
		row, err = q.UpdateOAuthApp(ctx, sqlcgen.UpdateOAuthAppParams{
			ID: row.ID, ClientID: pick(row.ClientID, ch.ClientID), SecretSealed: sealed, Tenant: optional(urls.tenant),
			AuthorizeUrl: urls.authorize, TokenUrl: urls.token, RevokeUrl: optional(urls.revoke), Scopes: scopes,
		})
		if err != nil {
			return err
		}
		details := map[string]any{"name": name, "changed": changed}
		if moved {
			if signedOut, err = q.AppMovedFromConnections(ctx, &id); err != nil {
				return err
			}
			details["token_host"] = hostOf(urls.token)
			details["signed_out"] = signedOut
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "oauth.app.update", Details: details})
	})
	if err != nil {
		return App{}, fmt.Errorf("change the app: %w", err)
	}
	return viewApp(row), nil
}

// DeleteApp removes one. The connections that signed in through it need
// signing in again, through another. Management only, and audited.
func (s *Service) DeleteApp(ctx context.Context, actor domain.Actor, name string) error {
	if err := managementOnly(actor, "remove a sign-in app"); err != nil {
		return err
	}
	row, err := s.store.GetOAuthAppByName(ctx, strings.ToLower(strings.TrimSpace(name)))
	if store.IsNotFound(err) {
		return domain.DeniedRead("sign-in app " + name)
	}
	if err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.AppRemovedFromConnections(ctx, &row.ID); err != nil {
			return err
		}
		if err := q.DeleteOAuthApp(ctx, row.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "oauth.app.delete", Details: map[string]any{"name": row.Name}})
	})
}

type appAddresses struct{ tenant, authorize, token, revoke string }

// appURLs answers an app's addresses: Google's and Microsoft's own, for a
// tenant, or those given for any other provider, which must be https.
func appURLs(provider, tenant, authorize, token, revoke string) (appAddresses, error) {
	switch provider {
	case ProviderGoogle:
		return appAddresses{
			authorize: "https://accounts.google.com/o/oauth2/v2/auth", token: "https://oauth2.googleapis.com/token",
			revoke: "https://oauth2.googleapis.com/revoke",
		}, nil
	case ProviderMicrosoft:
		if tenant == "" || strings.ContainsAny(tenant, "/?# ") {
			return appAddresses{}, domain.Invalid("a Microsoft app needs its tenant: its id, or a domain such as acme.ge")
		}
		base := "https://login.microsoftonline.com/" + url.PathEscape(tenant) + "/oauth2/v2.0/"
		return appAddresses{tenant: tenant, authorize: base + "authorize", token: base + "token"}, nil
	case ProviderOAuth2:
		out := appAddresses{tenant: tenant}
		for _, u := range []struct {
			into     *string
			value    string
			required bool
		}{{&out.authorize, authorize, true}, {&out.token, token, true}, {&out.revoke, revoke, false}} {
			v := strings.TrimSpace(u.value)
			if v == "" && !u.required {
				continue
			}
			if !providerAddress(v) {
				return appAddresses{}, domain.Invalid("an OAuth 2.0 app needs its authorize and token addresses, over https")
			}
			*u.into = v
		}
		return out, nil
	}
	return appAddresses{}, domain.Invalid("%q is not a provider: google, microsoft or oauth2", provider)
}

// providerAddress says whether an address is one a provider may be at: https,
// or this machine, for a provider a test runs.
func providerAddress(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || (u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1"))
}

func checkScopes(in []string) ([]string, error) {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || slices.Contains(out, s) {
			continue
		}
		if strings.ContainsAny(s, " \t\r\n") || len(s) > 512 {
			return nil, domain.Invalid("%q is not a scope", s)
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, domain.Invalid("an app needs the scopes people may ask for, such as https://www.googleapis.com/auth/spreadsheets.readonly")
	}
	return out, nil
}

func viewApp(r sqlcgen.OauthApp) App {
	return App{ID: r.ID, Name: r.Name, Provider: r.Provider, ClientID: r.ClientID, Tenant: deref(r.Tenant),
		AuthorizeURL: r.AuthorizeUrl, TokenURL: r.TokenUrl, RevokeURL: deref(r.RevokeUrl), Scopes: r.Scopes, CreatedAt: r.CreatedAt}
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

/* ------------------------------------------------------------ signing in -- */

// signsIn sets a connection, in its making transaction, to sign in through
// the app named, asking for scopes the app allows.
func (s *Service) signsIn(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, appName string, scopes []string) error {
	app, err := q.GetOAuthAppByName(ctx, strings.ToLower(strings.TrimSpace(appName)))
	if store.IsNotFound(err) {
		return domain.Invalid("this CoDNA has no sign-in app called %s", appName)
	}
	if err != nil {
		return err
	}
	asked, err := askedScopes(app, scopes)
	if err != nil {
		return err
	}
	reason := notSignedIn
	return q.SetConnectionOAuth(ctx, sqlcgen.SetConnectionOAuthParams{ID: id, OauthAppID: &app.ID, OauthScopes: asked, NeedsSignin: &reason})
}

func askedScopes(app sqlcgen.OauthApp, scopes []string) ([]string, error) {
	var asked []string
	for _, sc := range scopes {
		sc = strings.TrimSpace(sc)
		if sc == "" || slices.Contains(asked, sc) {
			continue
		}
		if !slices.Contains(app.Scopes, sc) {
			return nil, domain.Invalid("%s lets people ask for %s; not %s", app.Name, strings.Join(app.Scopes, ", "), sc)
		}
		asked = append(asked, sc)
	}
	if len(asked) == 0 {
		return nil, domain.Invalid("say which of %s's scopes it asks for: %s", app.Name, strings.Join(app.Scopes, ", "))
	}
	return asked, nil
}

// StartSignIn answers the provider's address a person is sent to, to sign
// in for a connection of their own: with PKCE, and a state kept ten minutes.
func (s *Service) StartSignIn(ctx context.Context, actor domain.Actor, ref string) (string, error) {
	if actor.IsManagement() || actor.IsAgent() {
		return "", domain.Invalid("a person signs in, for a connection of their own")
	}
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return "", err
	}
	if r.OauthAppID == nil {
		return "", domain.Invalid("%s takes a pasted token; it doesn't sign in", r.Name)
	}
	app, err := s.store.GetOAuthApp(ctx, *r.OauthAppID)
	if err != nil {
		return "", fmt.Errorf("read its app: %w", err)
	}
	verifier, state := randomText(48), randomText(32)
	sealed, err := s.seal(verifier)
	if err != nil {
		return "", err
	}
	_, _ = s.store.PruneOAuthSignins(ctx)
	if err := s.store.CreateOAuthSignin(ctx, sqlcgen.CreateOAuthSigninParams{
		State: state, ConnectionID: r.ID, PersonID: actor.ID, VerifierSealed: sealed,
	}); err != nil {
		return "", fmt.Errorf("start signing in: %w", err)
	}
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {app.ClientID}, "redirect_uri": {s.RedirectURL()},
		"scope": {strings.Join(withIdentity(app.Provider, r.OauthScopes), " ")}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}
	switch app.Provider {
	case ProviderGoogle:
		// A refresh token is given only with offline access, and again only
		// when consent is asked for.
		q.Set("access_type", "offline")
		q.Set("prompt", "consent")
	case ProviderMicrosoft:
		q.Set("prompt", "select_account")
	}
	sep := "?"
	if strings.Contains(app.AuthorizeUrl, "?") {
		sep = "&"
	}
	return app.AuthorizeUrl + sep + q.Encode(), nil
}

// withIdentity adds what a provider needs to say whose account it is, and to
// give a refresh token.
func withIdentity(provider string, scopes []string) []string {
	out := slices.Clone(scopes)
	add := func(more ...string) {
		for _, m := range more {
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	switch provider {
	case ProviderGoogle:
		add("openid", "email")
	case ProviderMicrosoft:
		add("openid", "email", "offline_access")
	}
	return out
}

// FinishSignIn takes the code a provider sent the person back with, for the
// sign-in its state names, and keeps the tokens it is exchanged for.
func (s *Service) FinishSignIn(ctx context.Context, actor domain.Actor, state, code string) (Connection, error) {
	signin, err := s.store.TakeOAuthSignin(ctx, state)
	if store.IsNotFound(err) {
		return Connection{}, domain.Invalid("this sign-in has expired or was used already: start it again from the Connections page")
	}
	if err != nil {
		return Connection{}, err
	}
	if signin.PersonID != actor.ID {
		return Connection{}, domain.Invalid("this sign-in was started by someone else")
	}
	row, err := s.store.GetConnection(ctx, signin.ConnectionID)
	if err != nil || row.OauthAppID == nil {
		return Connection{}, domain.Invalid("the connection it was for is gone, or no longer signs in")
	}
	app, err := s.store.GetOAuthApp(ctx, *row.OauthAppID)
	if err != nil {
		return Connection{}, fmt.Errorf("read its app: %w", err)
	}
	verifier, err := s.box.Open(signin.VerifierSealed)
	if err != nil {
		return Connection{}, domain.Invalid("this sign-in's secrets did not open")
	}
	got, err := s.exchange(ctx, app, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.RedirectURL()},
		"code_verifier": {string(verifier)},
	})
	if err != nil {
		return Connection{}, domain.Invalid("%s did not sign it in: %s", app.Name, err.Error())
	}
	if got.RefreshToken == "" {
		return Connection{}, domain.Invalid("%s gave no refresh token, so CoDNA could not keep it signed in: sign in again, and allow it to stay signed in", app.Name)
	}
	account := accountOf(got.IDToken)
	if err := s.keepTokens(ctx, s.store.Queries, row.ID, got, account); err != nil {
		return Connection{}, err
	}
	if err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		return audit.Record(ctx, q, actor, audit.Entry{Action: "connection.signin",
			Details: map[string]any{"name": row.Name, "owner": row.OwnerID, "app": app.Name, "account": account}})
	}); err != nil {
		return Connection{}, err
	}
	return s.Get(ctx, actor, row.ID.String())
}

// tokens is what a provider's token address answers.
type tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	IDToken      string `json:"id_token"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

// refused is a provider refusing a refresh token for good: revoked, expired,
// or the app gone.
type refused struct{ reason string }

func (r refused) Error() string { return r.reason }

// exchange asks an app's token address for tokens.
func (s *Service) exchange(ctx context.Context, app sqlcgen.OauthApp, form url.Values) (tokens, error) {
	secret, err := s.box.Open(app.SecretSealed)
	if err != nil {
		return tokens{}, errors.New("its app's secret did not open")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	got, status, err := s.tokenRequest(ctx, app, form, string(secret), false)
	// The client's id and secret go in the body, as Google, Microsoft and
	// most take them. A provider that takes them only as HTTP Basic, as
	// Zoom does, refuses that as an unknown client: then once more so.
	if err == nil && (status == http.StatusUnauthorized || got.Error == "invalid_client") {
		got, status, err = s.tokenRequest(ctx, app, form, string(secret), true)
	}
	if err != nil {
		return tokens{}, err
	}
	switch {
	case status >= 400 && status < 500:
		why := strings.TrimSpace(got.Error + ": " + got.Description)
		why = strings.Trim(why, ": ")
		if why == "" {
			why = fmt.Sprintf("it answered %d", status)
		}
		return tokens{}, refused{why}
	case status != http.StatusOK:
		return tokens{}, fmt.Errorf("it answered %d", status)
	case got.AccessToken == "":
		return tokens{}, errors.New("it answered with no access token")
	}
	return got, nil
}

// tokenRequest posts form to the app's token address, with the client's id
// and secret in the body, or as HTTP Basic.
func (s *Service) tokenRequest(ctx context.Context, app sqlcgen.OauthApp, form url.Values, secret string, basic bool) (tokens, int, error) {
	body := url.Values{}
	for k, v := range form {
		body[k] = v
	}
	if !basic {
		body.Set("client_id", app.ClientID)
		body.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, app.TokenUrl, strings.NewReader(body.Encode()))
	if err != nil {
		return tokens{}, 0, errors.New("its app's token address is not one CoDNA can use")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		req.SetBasicAuth(url.QueryEscape(app.ClientID), url.QueryEscape(secret))
	}
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return tokens{}, 0, fmt.Errorf("%s could not be reached", req.URL.Hostname())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var got tokens
	_ = json.Unmarshal(raw, &got)
	return got, resp.StatusCode, nil
}

// oauthClient sends a sign-in's, a refresh's and a revoke's request, through
// the same guard as every other way out: no proxy, no redirects, and only a
// public address unless the instance allows private ones, checked on the
// address dialled once the name resolved. An app's addresses are whatever
// management typed, and a refresh carries a person's token.
func (s *Service) oauthClient() *http.Client {
	if s.oauth != nil {
		return s.oauth
	}
	s.oauthOnce.Do(func() {
		s.oauthGuarded = newClient(s.privateSources)
		s.oauthGuarded.Timeout = 15 * time.Second
	})
	return s.oauthGuarded
}

// hostOf is an address's host, lowercase, or "" for one that does not parse.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// keepTokens seals what signing in or refreshing gave a connection.
func (s *Service) keepTokens(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, got tokens, account string) error {
	access, err := s.seal("Bearer " + got.AccessToken)
	if err != nil {
		return err
	}
	var refresh []byte
	if got.RefreshToken != "" {
		if refresh, err = s.seal(got.RefreshToken); err != nil {
			return err
		}
	}
	expires := got.ExpiresIn
	if expires <= 0 {
		expires = 3600
	}
	at := s.clock().Add(time.Duration(expires) * time.Second)
	return q.SetConnectionTokens(ctx, sqlcgen.SetConnectionTokensParams{
		ID: id, HeaderSealed: access, RefreshSealed: refresh, AccessExpiresAt: &at, OauthAccount: optional(account),
	})
}

// accountOf is whose account an ID token says it is, for showing: its email,
// or Microsoft's name for it. It is not trusted for anything else.
func accountOf(idToken string) string {
	parts := strings.Split(idToken, ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email             string `json:"email"`
		PreferredUsername string `json:"preferred_username"`
		UPN               string `json:"upn"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	for _, v := range []string{claims.Email, claims.PreferredUsername, claims.UPN} {
		if v != "" {
			return v
		}
	}
	return ""
}

func randomText(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

/* ----------------------------------------------------------- refreshing -- */

// NeedsSignIn is a connection that can't be used until its owner signs in
// again, and why.
type NeedsSignIn struct{ Reason string }

func (n NeedsSignIn) Error() string { return "it needs signing in again: " + n.Reason }

// fresh answers a signed-in connection's row with an access token that won't
// expire within refreshAhead, refreshing it first, under a lock so runs at
// once refresh once. A refresh the provider refuses for good stops the
// connection and tells its owner once; one that fails for now is an error.
func (s *Service) fresh(ctx context.Context, row sqlcgen.Connection) (sqlcgen.Connection, error) {
	if row.NeedsSignin != nil {
		return row, NeedsSignIn{*row.NeedsSignin}
	}
	if row.OauthAppID == nil || (row.AccessExpiresAt != nil && row.AccessExpiresAt.After(s.clock().Add(refreshAhead))) {
		return row, nil
	}
	var stopped error
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		locked, err := q.LockConnection(ctx, row.ID)
		if err != nil {
			return err
		}
		row = locked
		switch {
		case row.NeedsSignin != nil:
			stopped = NeedsSignIn{*row.NeedsSignin}
			return nil
		case row.AccessExpiresAt != nil && row.AccessExpiresAt.After(s.clock().Add(refreshAhead)):
			return nil // refreshed by a run before this one
		case row.OauthAppID == nil:
			return nil
		}
		app, err := q.GetOAuthApp(ctx, *row.OauthAppID)
		if err != nil {
			return err
		}
		refresh, err := s.box.Open(row.RefreshSealed)
		if err != nil {
			return fmt.Errorf("its refresh token did not open")
		}
		got, err := s.exchange(ctx, app, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {string(refresh)}})
		var no refused
		if errors.As(err, &no) {
			reason := fmt.Sprintf("%s refused to refresh its sign-in (%s)", app.Name, no.reason)
			stopped = NeedsSignIn{reason}
			if err := q.SetNeedsSignin(ctx, sqlcgen.SetNeedsSigninParams{ID: row.ID, NeedsSignin: &reason}); err != nil {
				return err
			}
			return s.tellSignin(ctx, q, row, reason)
		}
		if err != nil {
			return fmt.Errorf("could not refresh its sign-in: %w", err)
		}
		if err := s.keepTokens(ctx, q, row.ID, got, ""); err != nil {
			return err
		}
		row, err = q.GetConnection(ctx, row.ID)
		return err
	})
	if err != nil {
		return row, err
	}
	return row, stopped
}

// tellSignin tells a connection's owner, once, that it needs signing in again.
func (s *Service) tellSignin(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Connection, reason string) error {
	if row.OwnerID == nil {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"connection": map[string]any{"id": row.ID, "name": row.Name, "kind": row.Kind, "host": row.Host},
		"reason":     reason,
	})
	if err != nil {
		return err
	}
	_, err = q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: *row.OwnerID, Type: NotifySigninNeeded,
		SubjectType: "connection", SubjectID: &row.ID, Payload: payload,
	})
	return err
}

// revoke asks the provider to forget a connection's sign-in, where it has an
// address for that, as the connection is removed. Best effort.
func (s *Service) revoke(ctx context.Context, row sqlcgen.Connection) {
	if row.OauthAppID == nil || len(row.RefreshSealed) == 0 {
		return
	}
	app, err := s.store.GetOAuthApp(ctx, *row.OauthAppID)
	if err != nil || app.RevokeUrl == nil {
		return
	}
	refresh, err := s.box.Open(row.RefreshSealed)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, *app.RevokeUrl,
		bytes.NewReader([]byte(url.Values{"token": {string(refresh)}}.Encode())))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, err := s.oauthClient().Do(req); err == nil {
		resp.Body.Close()
	}
}

// openFailed is why a connection's secrets would not do, in words a run's
// record keeps: it needs signing in again, or they did not open.
func openFailed(err error) string {
	var needs NeedsSignIn
	if errors.As(err, &needs) {
		return needs.Error()
	}
	if strings.HasPrefix(err.Error(), "could not refresh") {
		return err.Error()
	}
	return "its secrets did not open"
}

// withAppNames says which app each signed-in connection signs in through.
func (s *Service) withAppNames(ctx context.Context, list []Connection) {
	var signsIn bool
	for _, c := range list {
		signsIn = signsIn || c.OAuthAppID != nil
	}
	if !signsIn {
		return
	}
	rows, err := s.store.ListOAuthApps(ctx)
	if err != nil {
		return
	}
	names := map[uuid.UUID]string{}
	for _, r := range rows {
		names[r.ID] = r.Name
	}
	for i := range list {
		if id := list[i].OAuthAppID; id != nil {
			list[i].OAuthApp = names[*id]
		}
	}
}
