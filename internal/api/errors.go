// Package api serves CoDNA's HTTP surface: the REST API for the web UI, and
// later the MCP endpoint.
//
// It is transport, not policy. Every handler resolves an Actor and calls a
// service; the permission rules live in internal/domain and are the same ones
// the MCP server will use.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
)

// errorBody is the single error shape every failure takes.
type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// writeError maps a domain error onto a status code and a safe message.
//
// Note what does not appear: a distinct status for "exists but forbidden" on a
// read. Denied reads are reported as 404 so a caller cannot use the API to
// discover which documents exist. 403 is reserved for actions the caller
// provably already knows about -- a read-only grantee attempting a write.
func writeError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	status, code, message := classify(err)

	if status >= 500 {
		// Internal failures are logged in full and reported as a generic
		// message: the detail is usually a database error, and repeating it to
		// the caller leaks schema.
		log.Error("request failed",
			"method", r.Method, "path", r.URL.Path,
			"request_id", RequestIDFrom(r.Context()), "error", err)
		message = "Something went wrong. The failure has been logged."
	}

	var wait *auth.TooManyAttempts
	if errors.As(err, &wait) {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.RetryAfter.Seconds())+1))
	}

	var body errorBody
	body.Error.Code = code
	body.Error.Message = message
	writeJSON(w, status, body)
}

func tooManyAttemptsMessage(err error) string {
	minutes := 1
	var wait *auth.TooManyAttempts
	if errors.As(err, &wait) {
		minutes = max(1, int(math.Ceil(wait.RetryAfter.Minutes())))
	}
	if minutes == 1 {
		return "Too many failed sign-ins for this account. Try again in a minute."
	}
	return fmt.Sprintf("Too many failed sign-ins for this account. Try again in %d minutes.", minutes)
}

func classify(err error) (status int, code, message string) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "not_found", "Not found."
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden, "forbidden", domain.Message(err)
	case errors.Is(err, domain.ErrVersionConflict):
		return http.StatusConflict, "version_conflict", domain.Message(err)
	case errors.Is(err, domain.ErrConflict):
		return http.StatusConflict, "conflict", domain.Message(err)
	case errors.Is(err, domain.ErrInvalid):
		return http.StatusBadRequest, "invalid", domain.Message(err)
	case errors.Is(err, auth.ErrInvalidCredentials):
		return http.StatusUnauthorized, "invalid_credentials", "Incorrect email or password."
	case errors.Is(err, auth.ErrTooManyAttempts):
		return http.StatusTooManyRequests, "too_many_attempts", tooManyAttemptsMessage(err)
	case errors.Is(err, auth.ErrUnauthenticated):
		return http.StatusUnauthorized, "unauthenticated", "Authentication required."
	case errors.Is(err, auth.ErrOIDCNotConfigured):
		return http.StatusServiceUnavailable, "oidc_not_configured",
			"No identity provider is configured, so token authentication is unavailable."
	default:
		return http.StatusInternalServerError, "internal", err.Error()
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// What the API answers is one person's view of the knowledge base, and
	// is not kept by the browser or anything between: a shared computer's
	// cache, or a proxy, would otherwise hold pages its next user may not
	// read.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

// decodeJSON reads a request body into v.
//
// The body is size-limited and unknown fields are rejected: a typo in a field
// name should be an error the caller sees, not a silently ignored update that
// looks like it worked.
//
// The body is one JSON value and nothing after it. A decoder stops at the end
// of the first value, so a body that only began with JSON was read as if it
// were JSON: a form's field named {"folder":…} arrives as {"folder":…}= and
// was taken for the object. notFromAForm refuses the form; this refuses the
// shape, whoever sends it.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	const maxBody = 8 << 20 // 8 MiB, comfortably above any realistic document
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return domain.Invalid("malformed request body: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return domain.Invalid("malformed request body: something follows the JSON")
	}
	return nil
}
