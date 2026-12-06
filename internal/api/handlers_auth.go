package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/ratelimit"
)

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	// One address gets so many tries a minute, right or wrong, before the
	// password is even read: failed tries for one account are held back by
	// the account, and this holds back one caller trying many accounts.
	if addr := ratelimit.Address(r); addr != "" {
		if wait := s.limits.SignIn.Take(addr); wait > 0 {
			s.log.Warn("rate limited", "what", "sign-ins", "address", addr,
				"request_id", RequestIDFrom(r.Context()))
			tooMany(w, "sign-ins from this address", wait)
			return
		}
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}

	actor, err := s.auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	token, expires, err := s.auth.CreateSession(r.Context(), actor.ID, r.UserAgent())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setSessionCookie(w, token, expires)
	s.usage.SignedIn(r.Context(), actor.ID)

	s.writeMe(w, r, actor, true)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(auth.CookieName(s.secureCookies)); err == nil {
		if err := s.auth.RevokeSession(r.Context(), cookie.Value); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	actor := ActorFrom(r.Context())
	hasPassword := false
	if !actor.IsManagement() {
		var err error
		if hasPassword, err = s.auth.HasPassword(r.Context(), actor.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.writeMe(w, r, actor, hasPassword)
}

// writeMe answers with who is signed in. When their agent last called is a
// nicety: if it cannot be read, it is left out and logged, and never fails a
// sign-in.
func (s *Server) writeMe(w http.ResponseWriter, r *http.Request, actor domain.Actor, hasPassword bool) {
	me := meView{actorView: viewActor(actor), HasPassword: hasPassword}
	if !actor.IsManagement() {
		at, err := s.usage.LastAgentCall(r.Context(), actor.ID)
		if err != nil {
			s.log.Warn("last agent call not read", "error", err)
		}
		me.AgentLastCallAt = at
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": me})
}

// handleSetName is a person saying what they are called.
func (s *Server) handleSetName(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor, err := s.auth.SetOwnName(r.Context(), ActorFrom(r.Context()), req.Name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	hasPassword, err := s.auth.HasPassword(r.Context(), actor.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeMe(w, r, actor, hasPassword)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}

	actor := ActorFrom(r.Context())

	// The current password is re-checked even though the caller is already
	// authenticated: a session left open on a shared machine should not be
	// enough to lock its owner out of their own account.
	if _, err := s.auth.Login(r.Context(), actor.Email, req.CurrentPassword); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.auth.SetPassword(r.Context(), actor.ID, req.NewPassword); err != nil {
		s.fail(w, r, err)
		return
	}

	// SetPassword revokes every session including this one, so the caller is
	// now logged out. Issue a fresh session rather than making a password
	// change look like a failure.
	token, expires, err := s.auth.CreateSession(r.Context(), actor.ID, r.UserAgent())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setSessionCookie(w, token, expires)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Password string `json:"password"`
		// Role is accepted for one release, so a console from before there
		// was management keeps working: absent, empty or "member" only.
		// There is no one else to make.
		Role string `json:"role"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.Role != "" && req.Role != "member" {
		s.fail(w, r, domain.Invalid(
			"there are no roles: people are people, and running the instance is management's (docs/adr/0013)"))
		return
	}

	created, err := s.auth.CreatePerson(r.Context(), ActorFrom(r.Context()), req.Email, req.Name, req.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": viewUser(people.User{
		ID: created.ID, Email: created.Email, Name: created.Name, Active: created.IsActive,
		SSOOnly: created.PasswordHash == nil, CreatedAt: created.CreatedAt,
	})})
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName(s.secureCookies),
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true, // no JavaScript access, so XSS cannot steal the session
		Secure:   s.secureCookies,
		// Lax rather than Strict: Strict would drop the cookie when a user
		// follows a link to CoDNA from Slack or email, which is how people
		// actually arrive at a document. Neither stops a request from
		// another host on the same site; the cross-origin check in front of
		// the API does that.
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName(s.secureCookies), Value: "", Path: "/",
		Expires: time.Unix(0, 0), MaxAge: -1,
		HttpOnly: true, Secure: s.secureCookies, SameSite: http.SameSiteLaxMode,
	})
}

// intParam reads an optional integer query parameter.
func intParam(r *http.Request, name string, fallback int32) int32 {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return fallback
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		return fallback
	}
	return int32(n)
}
