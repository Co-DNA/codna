package api

import (
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/Co-DNA/codna/internal/connection"
)

// Incoming connections' addresses (docs/adr/0027): where another app sends,
// with nothing but the address to show it may. Outside /api, without a
// session or a same-origin check: the senders are other servers.

// IncomingRoutes answers the addresses of incoming connections, /in/{secret}.
func (s *Server) IncomingRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/in/{secret}", s.handleIncoming)
	return chain(mux, recoverPanic(s.log), requestID, requestLogger(s.log),
		s.limitAddress(s.limits.Open, "requests from this address"))
}

func (s *Server) handleIncoming(w http.ResponseWriter, r *http.Request) {
	if s.connections == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"message": "no such address"})
		return
	}
	req := connection.Request{
		Method: r.Method, ContentType: r.Header.Get("Content-Type"), Remote: remoteOf(r),
		Query: r.URL.Query(), Header: r.Header,
	}
	if r.Method == http.MethodPost {
		body, err := io.ReadAll(io.LimitReader(r.Body, connection.MaxRequestBytes+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"message": "the request's body could not be read"})
			return
		}
		if len(body) > connection.MaxRequestBytes {
			req.TooLarge = true
		} else {
			req.Body = body
		}
	}
	got := s.connections.Receive(r.Context(), r.PathValue("secret"), req)
	if got.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(got.RetryAfter))
	}
	if got.Status == http.StatusMethodNotAllowed {
		w.Header().Set("Allow", http.MethodPost)
	}
	answer := map[string]any{"message": got.Reason}
	if got.Status == http.StatusAccepted {
		answer["id"] = got.ID
	}
	writeJSON(w, got.Status, answer)
}

// remoteOf is where a request came from, as the proxies in front of CoDNA
// say: shown to the connection's owner, never trusted for anything.
func remoteOf(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("X-Real-Ip")); ip != "" {
		return ip
	}
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		first, _, _ := strings.Cut(fwd, ",")
		return strings.TrimSpace(first)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
