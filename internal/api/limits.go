package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Co-DNA/codna/internal/ratelimit"
)

// Limits are how often one caller may come through a door, each so many a
// minute; a nil limiter limits nothing.
type Limits struct {
	// SignIn is password sign-in attempts from one address.
	SignIn *ratelimit.Limiter
	// Open is requests from one address to the doors with no sign-in of
	// their own: the sign-in through the identity provider, incoming
	// connections' addresses and media links.
	Open *ratelimit.Limiter
	// Costly is one person's uploads and calls that reach a model. The MCP
	// server counts the tools that do the same against the same limiter.
	Costly *ratelimit.Limiter
	// Proxies are the proxies in front of CoDNA, whose X-Forwarded-For says
	// who a caller is (CODNA_TRUSTED_PROXIES).
	Proxies ratelimit.Proxies
}

// costly is the routes that take an upload or reach a model: one person's
// calls to all of them are counted together.
//
// A recording's pieces are not here: one recording sends many, and what a
// recording may hold is capped where it is kept.
var costly = map[string]bool{
	"POST /api/documents/{id}/files":              true,
	"POST /api/ingest/upload":                     true,
	"POST /api/ingest/text":                       true,
	"POST /api/imports":                           true,
	"POST /api/recordings":                        true,
	"POST /api/recordings/{id}/transcribe":        true,
	"POST /api/documents/{id}/meeting/transcribe": true,
	"POST /api/automations/{id}/run":              true,
	"POST /api/chat/messages":                     true,
	"POST /api/chat/decide":                       true,
	"POST /api/chat/conversations/{id}/sessions":  true,
	"POST /api/agents/{id}/improve":               true,
	"POST /api/automations/{id}/improve":          true,
}

// CostlyRoutes is the route patterns counted against a person's limit, for
// the test that checks each is a route.
func CostlyRoutes() []string {
	out := make([]string, 0, len(costly))
	for p := range costly {
		out = append(out, p)
	}
	return out
}

// tooMany answers 429: what there were too many of, and when to come back.
func tooMany(w http.ResponseWriter, what string, wait time.Duration) {
	seconds := ratelimit.Seconds(wait)
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	var body errorBody
	body.Error.Code = "rate_limited"
	body.Error.Message = fmt.Sprintf("Too many %s in a minute. Try again in %d seconds.", what, seconds)
	writeJSON(w, http.StatusTooManyRequests, body)
}

// limitAddress holds one address to l at the doors behind next.
func (s *Server) limitAddress(l *ratelimit.Limiter, what string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if l == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			addr := s.limits.Proxies.Address(r)
			if addr == "" {
				// Nobody to tell apart: see ratelimit.Address.
				next.ServeHTTP(w, r)
				return
			}
			if wait := l.Take(addr); wait > 0 {
				s.log.Warn("rate limited", "what", what, "address", addr, "path", loggedPath(r.URL.Path),
					"request_id", RequestIDFrom(r.Context()))
				tooMany(w, what, wait)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// limitPerson holds the signed-in person to the costly limit. It runs
// inside the route's guard, so the caller is known.
func (s *Server) limitPerson(next http.HandlerFunc) http.HandlerFunc {
	if s.limits.Costly == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor := ActorFrom(r.Context())
		if wait := s.limits.Costly.Take(actor.ID.String()); wait > 0 {
			s.log.Warn("rate limited", "what", "uploads and model calls", "actor", actor.Email,
				"path", loggedPath(r.URL.Path), "request_id", RequestIDFrom(r.Context()))
			tooMany(w, "uploads and requests to a model", wait)
			return
		}
		next(w, r)
	}
}
