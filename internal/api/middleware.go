package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/reqid"
)

type ctxKey int

const (
	ctxActor ctxKey = iota
)

// sameOrigin refuses a write a browser sends from any other origin.
//
// SameSite keeps the session cookie off requests from other sites, but not
// from other hosts on the same site: where instances share a parent domain
// (a.example.com, b.example.com), a script on one could otherwise make
// another write with whoever is signed in there. The browser says where a
// request came from (Sec-Fetch-Site, or Origin), and only this origin may
// write. Reads pass, and so do clients that are not browsers -- agents,
// tooling with a token -- which carry no session cookie to abuse.
func (s *Server) sameOrigin(next http.Handler) http.Handler {
	protect := http.NewCrossOriginProtection()
	protect.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, fmt.Errorf("requests here must come from this site's own pages: %w", domain.ErrForbidden))
	}))
	return protect.Handler(next)
}

// takesUploads is the routes that take a multipart body: the three the web app
// sends files to.
var takesUploads = map[string]bool{
	"POST /api/documents/{id}/files": true,
	"POST /api/ingest/upload":        true,
	"POST /api/imports":              true,
}

// takesBytes is the route that takes its body as bytes: a recording's pieces,
// which the web app sends as application/octet-stream.
var takesBytes = map[string]bool{
	"PUT /api/recordings/{id}/pieces/{n}": true,
}

// notFromAForm refuses a write from a signed-in browser whose body is not one
// the web app sends.
//
// sameOrigin stops another site's page. It cannot stop this site's own: a page
// someone wrote is drawn at this origin, and until its HTML was held to what a
// page needs, a <form> in it posted here as whoever clicked. A form's fields
// can spell out JSON, and a handler that reads none takes any body at all.
//
// The web app sends JSON as application/json, files as multipart to the routes
// in takesUploads, a recording's pieces as bytes to takesBytes, and a write
// with nothing to say with no body and no type. Everything else is refused:
// the three types a form can send, and any other a browser might send without
// a script, such as a link's ping. A request with an Authorization header is
// no browser's and passes: tooling with a token has no session for a page to
// borrow.
func (s *Server) notFromAForm(pattern string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Authorization") == "" {
			switch t := formType(r.Header.Get("Content-Type")); {
			case t == "application/json":
			case t == "multipart/form-data":
				if !takesUploads[pattern] {
					s.fail(w, r, domain.Invalid("send the request body as application/json: only an upload is sent as a form"))
					return
				}
			case t == "application/octet-stream" && takesBytes[pattern]:
			case t == "" && r.ContentLength == 0 && len(r.TransferEncoding) == 0:
				// Nothing sent at all: a write that needs no body.
			case t == "application/x-www-form-urlencoded", t == "text/plain":
				s.fail(w, r, domain.Invalid("send the request body as application/json: a form's content type is refused here"))
				return
			default:
				s.fail(w, r, domain.Invalid("send the request body as application/json, or send none: other content types are refused here"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// loadedInAPage is the reads the web app itself has the browser load as a
// picture, a sound or a frame: a page's files, a dashboard's drawing, a
// recording, and the pieces of a page or an answer read aloud.
var loadedInAPage = map[string]bool{
	"GET /api/files/{path...}":               true,
	"GET /api/dashboards/{path...}":          true,
	"GET /api/documents/{id}/recording":      true,
	"GET /api/documents/{id}/speech/{n}":     true,
	"GET /api/chat/messages/{id}/speech/{n}": true,
}

// notLoadedInAPage refuses a read the browser makes to draw something, a
// picture, a sound, a frame or a stylesheet, unless the web app loads that
// route so itself. A page is drawn at this origin, so an image in one that
// points at the API has each reader's browser call it, signed in, on opening
// the page. The renderer takes such images out of pages; this holds the API
// to it whatever drew the request. A browser says what a request is for in
// Sec-Fetch-Dest: "empty" for the app's own fetches, "document" for a link
// followed. A request that does not say is let through, as a browser's from
// before the header, or a tool's.
func (s *Server) notLoadedInAPage(pattern string, next http.Handler) http.Handler {
	if loadedInAPage[pattern] {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			switch r.Header.Get("Sec-Fetch-Dest") {
			case "", "empty", "document":
			default:
				s.fail(w, r, fmt.Errorf("this address is not loaded as a picture, a sound or a frame: %w", domain.ErrForbidden))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// formType is a Content-Type header's media type, lower-cased, read the
// lenient way a browser's own would never need: whatever stands before the
// first ";".
func formType(header string) string {
	if t, _, err := mime.ParseMediaType(header); err == nil {
		return t
	}
	t, _, _ := strings.Cut(header, ";")
	return strings.ToLower(strings.TrimSpace(t))
}

// ActorFrom returns the authenticated actor. Handlers behind requireAuth can
// rely on it being present.
func ActorFrom(ctx context.Context) domain.Actor {
	actor, _ := ctx.Value(ctxActor).(domain.Actor)
	return actor
}

func RequestIDFrom(ctx context.Context) string { return reqid.From(ctx) }

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 64 {
			buf := make([]byte, 8)
			_, _ = rand.Read(buf)
			id = hex.EncodeToString(buf)
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(reqid.With(r.Context(), id)))
	})
}

// recoverPanic turns a panic into a 500 rather than killing the process.
//
// Without it a nil dereference in one handler takes down the outbox worker and
// the scheduler too, since they share this process.
func recoverPanic(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					log.Error("panic in handler",
						"method", r.Method, "path", loggedPath(r.URL.Path),
						"request_id", RequestIDFrom(r.Context()),
						"panic", rec, "stack", string(debug.Stack()))
					var body errorBody
					body.Error.Code = "internal"
					body.Error.Message = "Something went wrong. The failure has been logged."
					writeJSON(w, http.StatusInternalServerError, body)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

func requestLogger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Probes fire every few seconds and would bury everything else.
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				next.ServeHTTP(w, r)
				return
			}
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)

			actor := ActorFrom(r.Context())
			attrs := []any{
				"method", r.Method, "path", loggedPath(r.URL.Path), "status", rec.status,
				"duration", time.Since(start), "request_id", RequestIDFrom(r.Context()),
			}
			if actor.ID != (domain.Actor{}).ID {
				attrs = append(attrs, "actor", actor.Email, "via", actor.Via)
			}
			log.Info("request", attrs...)
		})
	}
}

// loggedPath is a request's path as the log keeps it: an incoming
// connection's address (adr/0027) and a media link (adr/0055) are their own
// credentials, so their secret part is left out.
func loggedPath(p string) string {
	if strings.HasPrefix(p, "/in/") {
		return "/in/…"
	}
	if strings.HasPrefix(p, "/media/") {
		return "/media/…"
	}
	return p
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.NewResponseController reach the connection underneath.
// Embedding the writer passes on only its own three methods, so without this
// the live stream (handlers_live.go) could not flush, and its events would
// wait in a buffer until the stream ended.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// authenticate resolves a credential without requiring one, so a handler can
// behave differently for anonymous callers.
//
// Two credentials are taken: a session cookie from the web UI, and a service
// token, management's. The identity provider's bearer token is an AI tool's
// sign-in and belongs to MCP: presented here it is checked, so a bad one is
// still told why, and then refused.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		if header := r.Header.Get("Authorization"); header != "" {
			token, ok := strings.CutPrefix(header, "Bearer ")
			if !ok {
				token, ok = strings.CutPrefix(header, "bearer ")
			}
			if ok && token != "" {
				token = strings.TrimSpace(token)

				// A service token is told apart by its prefix rather than by
				// trying it as a JWT first: a JWT never starts with "codna_",
				// and a failed JWT parse would be logged as a rejected token.
				var (
					actor domain.Actor
					err   error
				)
				if strings.HasPrefix(token, auth.ServiceTokenPrefix) {
					actor, err = s.auth.ResolveToken(ctx, token)
				} else if _, err = s.auth.ResolveBearer(ctx, token); err == nil {
					// The identity provider's token is an AI tool's sign-in,
					// a person's or an agent's. It works over MCP, where
					// the tools are cut to what the caller may do and a run
					// nobody watches is held to its own pages (adr/0021,
					// adr/0060); here it would be the whole API behind one
					// token, so a good one is refused as plainly as a bad
					// one is rejected.
					s.fail(w, r, domain.Denied("use the REST API with an AI tool's sign-in: it works over MCP, at /mcp, and the REST API takes the web app's session or a service token",
						domain.Decision{Reason: domain.ReasonSignInToken}))
					return
				}
				if err == nil {
					s.counted(ctx, actor)
					next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, ctxActor, actor)))
					return
				}
				// A rejected token is logged with its reason. This is the
				// single most asked question when running a resource server --
				// "why is my token not working" -- and without it the answer
				// is a bare 401 with nothing behind it. The token itself is
				// never logged.
				s.log.Warn("bearer token rejected",
					"path", r.URL.Path, "request_id", RequestIDFrom(ctx),
					"reason", err)

				// A presented-but-invalid token is an error, not a fallthrough
				// to anonymous: silently downgrading would turn an expired
				// token into a confusing 404 instead of a clear 401.
				s.fail(w, r, err)
				return
			}
		}

		// An Authorization header that is present but not a bearer token is
		// worth saying so: a client sending Basic auth, or "Bearer" with an
		// empty value, otherwise gets an unexplained 401.
		if header := r.Header.Get("Authorization"); header != "" {
			s.log.Warn("unusable Authorization header",
				"path", r.URL.Path, "request_id", RequestIDFrom(ctx),
				"scheme", schemeOf(header))
		}

		if cookie, err := r.Cookie(auth.CookieName(s.secureCookies)); err == nil && cookie.Value != "" {
			actor, err := s.auth.ResolveSession(ctx, cookie.Value)
			if err == nil {
				s.counted(ctx, actor)
				next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, ctxActor, actor)))
				return
			}
			if !errors.Is(err, auth.ErrUnauthenticated) {
				s.fail(w, r, err)
				return
			}
			// An expired session falls through to anonymous so the UI can
			// redirect to login rather than showing an error page.
		}

		next.ServeHTTP(w, r)
	})
}

// counted notes that a person used the web app or the API, for the usage
// counts: at most once an hour each, and never management, whose use is the
// management audit's to record.
func (s *Server) counted(ctx context.Context, actor domain.Actor) {
	if actor.Kind == domain.KindPerson {
		s.usage.UsedWeb(ctx, actor.ID)
	}
}

// content rejects management.
//
// Management runs the instance and may not reach what it holds -- not to read,
// not to write. That line is drawn per route rather than per method, because
// "the knowledge base" is a set of routes, not a set of verbs. The message
// says "management token": a console checks for it to prove a token it holds
// cannot read.
func (s *Server) content(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ActorFrom(r.Context()).IsManagement() {
			s.fail(w, r, domain.Denied("reach the knowledge base with a management token",
				domain.Decision{Reason: domain.ReasonManageToken}))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireAuth rejects anonymous callers.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ActorFrom(r.Context()).ID == (domain.Actor{}).ID {
			s.fail(w, r, auth.ErrUnauthenticated)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireManagement turns away everyone but management. Running the instance
// is not something a person does from inside it, however they signed in.
func (s *Server) requireManagement(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ActorFrom(r.Context()).IsManagement() {
			s.fail(w, r, domain.Denied("run the instance; that takes a management token",
				domain.Decision{Reason: domain.ReasonManagementOnly}))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// notWatching turns a watch token away from every route but the ones that
// say how the instance is doing (the watch class): it adds no one, issues
// nothing and moves nothing, whatever the handler behind would allow
// management.
func (s *Server) notWatching(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ActorFrom(r.Context()).Watching {
			s.fail(w, r, domain.Denied("do that with a watch token: it reads the instance's status and usage, and nothing else",
				domain.Decision{Reason: domain.ReasonWatchToken}))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// schemeOf reports the auth scheme without ever including the credential.
func schemeOf(header string) string {
	if scheme, _, found := strings.Cut(header, " "); found {
		return scheme
	}
	return "malformed"
}

func chain(h http.Handler, middleware ...func(http.Handler) http.Handler) http.Handler {
	for i := len(middleware) - 1; i >= 0; i-- {
		h = middleware[i](h)
	}
	return h
}
