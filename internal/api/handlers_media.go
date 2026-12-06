package api

import (
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/Co-DNA/codna/internal/connection"
)

// MediaRoutes answer media links (docs/adr/0055): a recording, for a while,
// to whoever holds the link a script sent a connection. Outside /api, as an
// incoming connection's address is: the link is its own credential, and is
// left out of the request log.
func (s *Server) MediaRoutes() http.Handler {
	mux := http.NewServeMux()
	// GET answers HEAD too.
	mux.HandleFunc("GET "+connection.MediaPath+"{token}", s.handleMediaLink)
	return chain(mux, recoverPanic(s.log), requestID, requestLogger(s.log),
		s.limitAddress(s.limits.Open, "requests from this address"))
}

// handleMediaLink answers a media link with its recording, in ranges, while
// the link lasts, its page is there, the owner of the automation that sent it
// can still read the page, and connections are on. Anything else is "no such
// link", whatever the reason, and every use is kept for the run's record.
func (s *Server) handleMediaLink(w http.ResponseWriter, r *http.Request) {
	notFound := func() { http.Error(w, "no such link", http.StatusNotFound) }
	if s.connections == nil || s.recordings == nil {
		notFound()
		return
	}
	link, err := s.connections.MediaLinkFor(r.Context(), r.PathValue("token"))
	if err != nil {
		notFound()
		return
	}
	// Kept as it arrives, and its answer once given, whether or not the
	// client stays to the end.
	kept := context.WithoutCancel(r.Context())
	use, err := s.connections.UsedMediaLink(kept, link.ID, r.Header.Get("Range"), s.remoteOf(r))
	if err != nil {
		s.log.Error("a media link's use was not kept", "link", link.ID, "error", err)
		http.Error(w, "this link cannot be answered now", http.StatusServiceUnavailable)
		return
	}
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	defer func() {
		if err := s.connections.AnsweredMediaLink(kept, use, rec.status); err != nil {
			s.log.Warn("a media link's answer was not kept", "link", link.ID, "error", err)
		}
	}()
	w = rec
	if !link.Usable {
		notFound()
		return
	}
	owner, err := s.auth.ActorByID(r.Context(), link.Owner)
	if err != nil {
		notFound()
		return
	}
	doc, err := s.documents.Get(r.Context(), owner, link.Document.String())
	if err != nil {
		notFound()
		return
	}
	media, err := s.recordings.Media(r.Context(), doc.ID)
	if err != nil {
		notFound()
		return
	}
	defer media.Body.Close()

	h := w.Header()
	h.Set("Content-Type", media.MIMEType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", mediaCSP)
	h.Set("Cache-Control", "private, no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": media.Filename}))
	if seeker, ok := media.Body.(io.ReadSeeker); ok {
		// Ranges, so a service reads what it needs, or picks up where it was.
		http.ServeContent(w, r, "", media.Modified, seeker)
		return
	}
	h.Set("Content-Length", strconv.FormatInt(media.Size, 10))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, media.Body)
}
