package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Co-DNA/codna/internal/auth"
)

// Sign-in through the identity provider, for the web UI.
//
// An OAuth 2.0 authorization-code flow with PKCE (RFC 7636), a state and a
// nonce, ending in the same session cookie a password sign-in sets. For MCP
// CoDNA stays a resource server that only verifies tokens (docs/adr/0012);
// here it is an ordinary OpenID Connect client of the same provider, with its
// own client id, so an ID token minted for the web cannot be replayed at /mcp
// or the other way round.

// SSOConfig turns the web sign-in on. ClientSecret is empty for a public
// client, which is the preferred setup: PKCE proves the code's redeemer
// started the flow, and CoDNA then holds no secret at all.
type SSOConfig struct {
	ClientID     string
	ClientSecret string
	// PublicURL is where the provider sends the browser back: PublicURL +
	// "/auth/callback" must be registered with the provider.
	PublicURL string
	// Key signs the short-lived cookie that carries the flow's state, nonce
	// and PKCE verifier between the two halves (CODNA_SESSION_SECRET).
	Key []byte
}

const (
	// The flow's cookie is named as the session's is: over HTTPS the __Host-
	// prefix has the browser take it only Secure, for this host, with no
	// Domain, so a page on another host under the same parent domain cannot
	// put a flow of its own choosing in its place.
	ssoCookieName       = "codna_sso"
	secureSSOCookieName = "__Host-codna_sso"
	ssoCookiePath       = "/"
	ssoFlowTTL          = 10 * time.Minute
	ssoExchange         = 15 * time.Second
)

// ssoFlow is what one browser's sign-in has to remember between leaving for
// the provider and coming back.
type ssoFlow struct {
	State    string    `json:"s"`
	Nonce    string    `json:"n"`
	Verifier string    `json:"v"`
	Return   string    `json:"r"`
	Expires  time.Time `json:"e"`
}

// SSORoutes serves /auth/sso and /auth/callback. Nil when the web sign-in is
// not configured, so the caller mounts nothing and both paths stay the SPA's.
func (s *Server) SSORoutes() http.Handler {
	if s.sso == nil {
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/sso", s.handleSSOStart)
	mux.HandleFunc("GET /auth/callback", s.handleSSOCallback)
	return chain(mux, recoverPanic(s.log), requestID, requestLogger(s.log),
		s.limitAddress(s.limits.Open, "requests from this address"))
}

func (s *Server) oauthConfig(endpoint oauth2.Endpoint) *oauth2.Config {
	if s.sso.ClientSecret == "" {
		// A public client authenticates with its id in the form body and
		// nothing else; an empty Basic password confuses some providers.
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	}
	return &oauth2.Config{
		ClientID:     s.sso.ClientID,
		ClientSecret: s.sso.ClientSecret,
		Endpoint:     endpoint,
		RedirectURL:  strings.TrimRight(s.sso.PublicURL, "/") + "/auth/callback",
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
}

func (s *Server) handleSSOStart(w http.ResponseWriter, r *http.Request) {
	back := localPath(r.URL.Query().Get("return"))
	endpoint, err := s.auth.OIDCEndpoint(r.Context())
	if err != nil {
		s.ssoFail(w, r, "unavailable", err, back)
		return
	}

	flow := ssoFlow{
		State:    randomToken(),
		Nonce:    randomToken(),
		Verifier: oauth2.GenerateVerifier(),
		Return:   back,
		Expires:  time.Now().Add(ssoFlowTTL),
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.ssoCookie(), Value: s.sealFlow(flow), Path: ssoCookiePath,
		Expires: flow.Expires, HttpOnly: true, Secure: s.secureCookies,
		// Lax is what lets the cookie come back on the provider's top-level
		// redirect to /auth/callback; Strict would drop it there.
		SameSite: http.SameSiteLaxMode,
	})

	target := s.oauthConfig(endpoint).AuthCodeURL(flow.State,
		oauth2.S256ChallengeOption(flow.Verifier), oidc.Nonce(flow.Nonce))
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) handleSSOCallback(w http.ResponseWriter, r *http.Request) {
	flow, ok := s.openFlow(r)
	// One attempt per flow, whatever happens next.
	http.SetCookie(w, &http.Cookie{
		Name: s.ssoCookie(), Value: "", Path: ssoCookiePath, Expires: time.Unix(0, 0), MaxAge: -1,
		HttpOnly: true, Secure: s.secureCookies, SameSite: http.SameSiteLaxMode,
	})
	if !ok {
		s.ssoFail(w, r, "expired", errors.New("no valid sign-in cookie: expired, tampered with, or opened in another browser"), flow.Return)
		return
	}

	query := r.URL.Query()
	if reason := query.Get("error"); reason != "" {
		code := "failed"
		if reason == "access_denied" {
			code = "denied"
		}
		s.ssoFail(w, r, code, errors.New("the identity provider answered "+reason), flow.Return)
		return
	}
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(flow.State)) != 1 {
		s.ssoFail(w, r, "expired", errors.New("state does not match this browser's sign-in"), flow.Return)
		return
	}

	endpoint, err := s.auth.OIDCEndpoint(r.Context())
	if err != nil {
		s.ssoFail(w, r, "unavailable", err, flow.Return)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), ssoExchange)
	defer cancel()
	token, err := s.oauthConfig(endpoint).Exchange(ctx, query.Get("code"), oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		s.ssoFail(w, r, "failed", errors.New("redeem the authorization code: "+oauthErrorSummary(err)), flow.Return)
		return
	}
	rawIDToken, _ := token.Extra("id_token").(string)
	if rawIDToken == "" {
		s.ssoFail(w, r, "failed", errors.New("the token response carried no id_token"), flow.Return)
		return
	}

	actor, err := s.auth.SignInWithIDToken(r.Context(), rawIDToken, s.sso.ClientID, flow.Nonce)
	switch {
	case errors.Is(err, auth.ErrNoAccount):
		s.ssoFail(w, r, "no_account", err, flow.Return)
		return
	case errors.Is(err, auth.ErrInactive):
		s.ssoFail(w, r, "inactive", err, flow.Return)
		return
	case err != nil:
		s.ssoFail(w, r, "failed", err, flow.Return)
		return
	}

	session, expires, err := s.auth.CreateSession(r.Context(), actor.ID, r.UserAgent())
	if err != nil {
		s.ssoFail(w, r, "failed", err, flow.Return)
		return
	}
	s.setSessionCookie(w, session, expires)
	s.usage.SignedIn(r.Context(), actor.ID)
	s.log.Info("signed in through the identity provider", "user", actor.ID)
	http.Redirect(w, r, flow.Return, http.StatusFound)
}

// ssoFail sends the browser back to the login page with a reason it can show.
// The detail goes to the log only: it may name an email address or describe
// the provider's configuration, neither of which belongs in a URL. back is
// where the person was going, so trying again still ends there.
func (s *Server) ssoFail(w http.ResponseWriter, r *http.Request, code string, err error, back string) {
	s.log.Warn("sign-in through the identity provider failed", "reason", code, "error", err)
	target := "/login?sso_error=" + code
	if back = localPath(back); back != "/" {
		target += "&return=" + url.QueryEscape(back)
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// oauthErrorSummary keeps a token-endpoint failure readable without echoing
// a response body that could, from a misbehaving provider, contain a token.
func oauthErrorSummary(err error) string {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		if re.ErrorCode != "" {
			return re.ErrorCode + " " + re.ErrorDescription
		}
		if re.Response != nil {
			return re.Response.Status
		}
	}
	return err.Error()
}

// localPath accepts only a path on this site, so the sign-in cannot be used to
// bounce someone to another origin afterwards.
func localPath(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\\\r\n") {
		return "/"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	// The fragment stays: a link to a heading comes back to that heading.
	if fragment := u.EscapedFragment(); fragment != "" {
		return u.RequestURI() + "#" + fragment
	}
	return u.RequestURI()
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// ssoCookie is the flow cookie's name over HTTPS or plain HTTP, where
// browsers refuse a __Host- cookie.
func (s *Server) ssoCookie() string {
	if s.secureCookies {
		return secureSSOCookieName
	}
	return ssoCookieName
}

// sealFlow and openFlow keep the flow in a cookie, signed so a browser cannot
// choose its own state or verifier. Nothing in it is secret from the browser
// that started the flow; the signature is what matters.
func (s *Server) sealFlow(f ssoFlow) string {
	payload, _ := json.Marshal(f)
	body := base64.RawURLEncoding.EncodeToString(payload)
	return body + "." + base64.RawURLEncoding.EncodeToString(s.flowMAC(body))
}

func (s *Server) openFlow(r *http.Request) (ssoFlow, bool) {
	cookie, err := r.Cookie(s.ssoCookie())
	if err != nil {
		return ssoFlow{}, false
	}
	body, sig, found := strings.Cut(cookie.Value, ".")
	if !found {
		return ssoFlow{}, false
	}
	mac, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(mac, s.flowMAC(body)) {
		return ssoFlow{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return ssoFlow{}, false
	}
	var f ssoFlow
	if json.Unmarshal(payload, &f) != nil || time.Now().After(f.Expires) || f.State == "" || f.Verifier == "" {
		return ssoFlow{}, false
	}
	f.Return = localPath(f.Return)
	return f, true
}

func (s *Server) flowMAC(body string) []byte {
	m := hmac.New(sha256.New, s.sso.Key)
	m.Write([]byte("codna sso flow v1\n"))
	m.Write([]byte(body))
	return m.Sum(nil)
}
