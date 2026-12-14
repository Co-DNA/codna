package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
)

// Signing in a desktop app through the browser (docs/adr/0069).
//
// A native app cannot use the web's sign-in directly: single sign-on ends in
// a session cookie in the browser, where the app cannot read it. So the app
// borrows the browser the way RFC 8252 describes for native apps:
//
//  1. The app listens on a loopback port, makes a PKCE verifier and opens
//     /auth/desktop?port=P&challenge=S256(verifier)&state=X in the browser.
//  2. Not signed in there, the browser signs in first, through the identity
//     provider or the password form, and comes back.
//  3. Signed in, the page asks once: sign in to the desktop app as you?
//     Confirming sends the browser to http://127.0.0.1:P/callback with a
//     one-minute code bound to the challenge.
//  4. The app trades the code and its verifier at /api/auth/desktop/token
//     for a session of its own, separate from the browser's.
//
// The code is useless without the verifier, which never leaves the app, and
// is good once. The browser only ever goes back to 127.0.0.1, so the page
// cannot be used to send anyone elsewhere.

const (
	desktopPath     = "/auth/desktop"
	desktopCodeTTL  = time.Minute
	desktopCodeKind = "desktop-code"
)

var (
	desktopChallenge = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	desktopState     = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
)

// desktopRequest is what the app put in the address it opened.
type desktopRequest struct {
	Port      int
	Challenge string
	State     string
}

func parseDesktopRequest(v url.Values) (desktopRequest, error) {
	port, err := strconv.Atoi(v.Get("port"))
	if err != nil || port < 1024 || port > 65535 {
		return desktopRequest{}, errors.New("port is the app's loopback port, 1024 to 65535")
	}
	req := desktopRequest{Port: port, Challenge: v.Get("challenge"), State: v.Get("state")}
	if !desktopChallenge.MatchString(req.Challenge) {
		return desktopRequest{}, errors.New("challenge is a PKCE S256 challenge, 43 base64url characters")
	}
	if !desktopState.MatchString(req.State) {
		return desktopRequest{}, errors.New("state is 8 to 128 base64url characters")
	}
	return req, nil
}

func (d desktopRequest) query() string {
	return url.Values{
		"port": {strconv.Itoa(d.Port)}, "challenge": {d.Challenge}, "state": {d.State},
	}.Encode()
}

// callback is where the browser goes back to the app: always the loopback
// address, never a host the request names.
func (d desktopRequest) callback(params url.Values) string {
	params.Set("state", d.State)
	return fmt.Sprintf("http://127.0.0.1:%d/callback?%s", d.Port, params.Encode())
}

// DesktopRoutes serves /auth/desktop: the page a desktop app opens to sign in.
func (s *Server) DesktopRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+desktopPath, s.handleDesktopAsk)
	mux.HandleFunc("POST "+desktopPath, s.handleDesktopConfirm)
	return mux
}

// browserActor is whoever the browser is signed in as, if anyone.
func (s *Server) browserActor(r *http.Request) (domain.Actor, bool) {
	cookie, err := r.Cookie(auth.CookieName(s.secureCookies))
	if err != nil || cookie.Value == "" {
		return domain.Actor{}, false
	}
	actor, err := s.auth.ResolveSession(r.Context(), cookie.Value)
	return actor, err == nil
}

// desktopPage is the page the browser shows: the question, or why the
// sign-in can't go on. Self-contained, in the web UI's look, light and dark.
//
//go:embed desktop.html
var desktopHTML string

var desktopPage = template.Must(template.New("").Parse(desktopHTML))

// desktopView is what desktop.html shows.
type desktopView struct {
	Title, Org string
	// The question, when Ask.
	Ask                  bool
	Name, Email, Initial string
	Action, Cancel       string
	// Why not, otherwise.
	Detail string
}

func (s *Server) renderDesktop(w http.ResponseWriter, status int, v desktopView) {
	v.Org = s.instance.OrgName
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = desktopPage.ExecuteTemplate(w, "desktop", v)
}

// desktopFailed is the page for a sign-in that can't go on.
func (s *Server) desktopFailed(w http.ResponseWriter, status int, title, detail string) {
	s.renderDesktop(w, status, desktopView{Title: title, Detail: detail})
}

// initial is the letter that stands for a person beside their name.
func initial(name, email string) string {
	for _, r := range strings.TrimSpace(name) + email {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "?"
}

// handleDesktopAsk signs the browser in first if it isn't, then asks.
func (s *Server) handleDesktopAsk(w http.ResponseWriter, r *http.Request) {
	req, err := parseDesktopRequest(r.URL.Query())
	if err != nil {
		s.desktopFailed(w, http.StatusBadRequest, "This sign-in link isn't valid", "The "+err.Error()+".")
		return
	}
	actor, ok := s.browserActor(r)
	if !ok {
		back := url.QueryEscape(desktopPath + "?" + req.query())
		if s.sso != nil {
			http.Redirect(w, r, "/auth/sso?return="+back, http.StatusFound)
		} else {
			http.Redirect(w, r, "/login?return="+back, http.StatusFound)
		}
		return
	}
	s.renderDesktop(w, http.StatusOK, desktopView{
		Title: "Sign in to CoDNA Desktop?", Ask: true,
		Name: actor.Name, Email: actor.Email, Initial: initial(actor.Name, actor.Email),
		Action: desktopPath + "?" + req.query(),
		Cancel: req.callback(url.Values{"error": {"denied"}}),
	})
}

// handleDesktopConfirm is the Continue button: it sends the browser back to
// the app with a code.
func (s *Server) handleDesktopConfirm(w http.ResponseWriter, r *http.Request) {
	// The session cookie is SameSite=Lax, so another site's form posting
	// here arrives without it. The fetch metadata says the same thing more
	// plainly where the browser sends it.
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		s.desktopFailed(w, http.StatusForbidden, "This didn't come from CoDNA", "This form only works from CoDNA's own page.")
		return
	}
	req, err := parseDesktopRequest(r.URL.Query())
	if err != nil {
		s.desktopFailed(w, http.StatusBadRequest, "This sign-in link isn't valid", "The "+err.Error()+".")
		return
	}
	actor, ok := s.browserActor(r)
	if !ok {
		http.Redirect(w, r, desktopPath+"?"+req.query(), http.StatusFound)
		return
	}
	code, err := s.sealDesktopCode(desktopCode{
		Kind: desktopCodeKind, User: actor.ID, Challenge: req.Challenge,
		ID: randomToken(), Expires: time.Now().Add(desktopCodeTTL),
	})
	if err != nil {
		s.desktopFailed(w, http.StatusInternalServerError, "Something went wrong", "CoDNA could not make a sign-in code.")
		return
	}
	s.log.Info("desktop sign-in confirmed in the browser", "user", actor.ID)
	http.Redirect(w, r, req.callback(url.Values{"code": {code}}), http.StatusFound)
}

// handleDesktopToken trades a code and its verifier for a session.
func (s *Server) handleDesktopToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	code, ok := s.openDesktopCode(req.Code)
	if !ok || time.Now().After(code.Expires) {
		s.fail(w, r, domain.Invalid("that sign-in code has expired or is not valid: start again from the app"))
		return
	}
	sum := sha256.Sum256([]byte(req.Verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(challenge), []byte(code.Challenge)) != 1 {
		s.fail(w, r, domain.Invalid("that sign-in code was not made for this app: start again from the app"))
		return
	}
	if !desktopCodesUsed.claim(code.ID, code.Expires) {
		s.fail(w, r, domain.Invalid("that sign-in code was used already: start again from the app"))
		return
	}
	token, expires, err := s.auth.CreateSession(r.Context(), code.User, r.UserAgent())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Resolving the new session checks the account is still active.
	actor, err := s.auth.ResolveSession(r.Context(), token)
	if err != nil {
		_ = s.auth.RevokeSession(r.Context(), token)
		s.fail(w, r, err)
		return
	}
	s.setSessionCookie(w, token, expires)
	s.usage.SignedIn(r.Context(), actor.ID)
	s.log.Info("desktop app signed in", "user", actor.ID)
	s.writeMe(w, r, actor, true)
}

// desktopCode is what a code carries, signed with the session secret.
type desktopCode struct {
	Kind      string    `json:"k"`
	User      uuid.UUID `json:"u"`
	Challenge string    `json:"c"`
	ID        string    `json:"i"`
	Expires   time.Time `json:"e"`
}

func (s *Server) sealDesktopCode(c desktopCode) (string, error) {
	if len(s.desktopKey) == 0 {
		return "", errors.New("no session secret")
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + base64.RawURLEncoding.EncodeToString(s.desktopMAC(body)), nil
}

func (s *Server) openDesktopCode(code string) (desktopCode, bool) {
	body, mac, ok := strings.Cut(code, ".")
	if !ok || len(s.desktopKey) == 0 {
		return desktopCode{}, false
	}
	got, err := base64.RawURLEncoding.DecodeString(mac)
	if err != nil || !hmac.Equal(got, s.desktopMAC(body)) {
		return desktopCode{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return desktopCode{}, false
	}
	var c desktopCode
	if json.Unmarshal(raw, &c) != nil || c.Kind != desktopCodeKind {
		return desktopCode{}, false
	}
	return c, true
}

func (s *Server) desktopMAC(body string) []byte {
	// The kind is in the key too, so no other value signed with the session
	// secret can pass for a code.
	m := hmac.New(sha256.New, append([]byte(desktopCodeKind+":"), s.desktopKey...))
	m.Write([]byte(body))
	return m.Sum(nil)
}

// usedCodes remembers spent codes until they would have expired anyway, so
// each is good once. In memory: a code lives a minute, and an app trades it
// at once with the server that made it.
type usedCodes struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

var desktopCodesUsed = &usedCodes{seen: map[string]time.Time{}}

func (u *usedCodes) claim(id string, expires time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	for k, exp := range u.seen {
		if now.After(exp) {
			delete(u.seen, k)
		}
	}
	if _, used := u.seen[id]; used {
		return false
	}
	u.seen[id] = expires
	return true
}
