// Package testidp is a minimal OIDC provider for tests: discovery, a JWKS, the
// ability to mint arbitrary tokens, and just enough of an authorization server
// (/auth and /token, with PKCE) to drive the web sign-in end to end.
//
// Tests sign their own tokens rather than driving a real provider, because the
// cases worth covering are ones a working identity provider will not produce
// on demand: an expired token, one from the wrong issuer, one for a different
// audience, one signed by a key the provider never published.
package testidp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

type IdP struct {
	server *httptest.Server
	Key    *rsa.PrivateKey
	keyID  string

	mu         sync.Mutex
	user       User
	deny       bool
	wrongNonce bool
	codes      map[string]grant

	// OnMint, when set, is called with each token Mint makes before it is
	// handed back. A bearer token makes nobody (internal/auth), so a harness
	// adds the person a token is for here, as management does before they
	// connect an AI tool.
	OnMint func(TokenOpts)
}

// SignInAs sets who /auth signs in, without asking, as a provider would after
// its own login page.
func (i *IdP) SignInAs(u User) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.user, i.deny = u, false
}

// Refuse makes /auth answer access_denied, as when a person presses cancel.
func (i *IdP) Refuse() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.deny = true
}

// SendWrongNonce makes /token put a nonce in the ID token other than the one
// the client sent.
func (i *IdP) SendWrongNonce() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.wrongNonce = true
}

// User is a person at the provider.
type User struct {
	Subject string
	Email   string
	Name    string
}

type grant struct {
	clientID, redirectURI, nonce, challenge string
	user                                    User
}

func New(t *testing.T) *IdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	idp := &IdP{Key: key, keyID: "test-key-1", codes: map[string]grant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth", idp.handleAuth)
	mux.HandleFunc("POST /token", idp.handleToken)

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                idp.Issuer(),
			"authorization_endpoint":                idp.Issuer() + "/auth",
			"token_endpoint":                        idp.Issuer() + "/token",
			"jwks_uri":                              idp.Issuer() + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})

	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
			Key: &key.PublicKey, KeyID: idp.keyID, Algorithm: "RS256", Use: "sig",
		}}})
	})

	idp.server = httptest.NewServer(mux)
	t.Cleanup(idp.server.Close)
	return idp
}

func (i *IdP) Issuer() string {
	if i.server == nil {
		return ""
	}
	return i.server.URL
}

type TokenOpts struct {
	Subject string
	Email   string
	// EmailUnverified sends email_verified: false with the address, as a
	// provider does for one nobody confirmed. By default it is verified.
	EmailUnverified bool
	Name            string
	Audience        string
	Issuer          string
	Nonce           string
	// Azp is the OAuth client the token was issued to, as a provider puts
	// it in a token for one connection (docs/adr/0033).
	Azp      string
	Expires  time.Time
	SignWith *rsa.PrivateKey
}

func (i *IdP) Mint(t *testing.T, o TokenOpts) string {
	t.Helper()
	raw, err := i.mint(o)
	if err != nil {
		t.Fatal(err)
	}
	if i.OnMint != nil {
		i.OnMint(o)
	}
	return raw
}

func (i *IdP) mint(o TokenOpts) (string, error) {
	if o.Issuer == "" {
		o.Issuer = i.Issuer()
	}
	if o.Expires.IsZero() {
		o.Expires = time.Now().Add(time.Hour)
	}
	signingKey := o.SignWith
	if signingKey == nil {
		signingKey = i.Key
	}

	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: signingKey},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", i.keyID),
	)
	if err != nil {
		return "", err
	}

	claims := map[string]any{
		"iss": o.Issuer,
		"sub": o.Subject,
		"aud": o.Audience,
		"exp": o.Expires.Unix(),
		"iat": time.Now().Add(-time.Minute).Unix(),
	}
	if o.Email != "" {
		claims["email"] = o.Email
		claims["email_verified"] = !o.EmailUnverified
	}
	if o.Name != "" {
		claims["name"] = o.Name
	}
	if o.Nonce != "" {
		claims["nonce"] = o.Nonce
	}
	if o.Azp != "" {
		claims["azp"] = o.Azp
	}

	return jwt.Signed(signer).Claims(claims).Serialize()
}

// handleAuth signs in i.User at once and sends the browser back with a code,
// the way a provider does after its own login page.
func (i *IdP) handleAuth(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || back.Scheme == "" {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	reply := back.Query()
	reply.Set("state", q.Get("state"))

	i.mu.Lock()
	deny, user := i.deny, i.user
	if !deny {
		code := randomString()
		i.codes[code] = grant{
			clientID: q.Get("client_id"), redirectURI: q.Get("redirect_uri"),
			nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), user: user,
		}
		reply.Set("code", code)
	}
	i.mu.Unlock()

	if deny {
		reply.Set("error", "access_denied")
	} else if q.Get("code_challenge_method") != "S256" {
		http.Error(w, "PKCE with S256 is required", http.StatusBadRequest)
		return
	}
	back.RawQuery = reply.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

// handleToken redeems a code once, checking the PKCE verifier against the
// challenge the flow started with.
func (i *IdP) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		tokenError(w, "invalid_request")
		return
	}
	i.mu.Lock()
	g, ok := i.codes[r.PostForm.Get("code")]
	delete(i.codes, r.PostForm.Get("code"))
	wrongNonce := i.wrongNonce
	i.mu.Unlock()

	clientID := r.PostForm.Get("client_id")
	if id, _, hasBasic := r.BasicAuth(); hasBasic {
		clientID = id
	}
	switch {
	case !ok:
		tokenError(w, "invalid_grant")
		return
	case clientID != g.clientID, r.PostForm.Get("redirect_uri") != g.redirectURI:
		tokenError(w, "invalid_grant")
		return
	case s256(r.PostForm.Get("code_verifier")) != g.challenge:
		tokenError(w, "invalid_grant")
		return
	}

	nonce := g.nonce
	if wrongNonce {
		nonce = "not-the-nonce-the-client-sent"
	}
	idToken, err := i.mint(TokenOpts{
		Subject: g.user.Subject, Email: g.user.Email, Name: g.user.Name,
		Audience: g.clientID, Nonce: nonce,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": randomString(), "token_type": "Bearer", "expires_in": 3600,
		"id_token": idToken,
	})
}

func tokenError(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomString() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(errors.New("crypto/rand: " + err.Error()))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
