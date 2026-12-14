package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/live"
)

const (
	// liveHeartbeat keeps a quiet stream open through proxies: nginx gives
	// up on a response that has said nothing for 60 seconds.
	liveHeartbeat = 25 * time.Second
	// liveLifetime ends a stream that has run this long, and the browser
	// opens another a moment later. The stream asked who it was for when it
	// opened and never again; asking again bounds how long a session that
	// has ended -- signed out elsewhere, or by management -- goes on hearing.
	liveLifetime = 15 * time.Minute
	// liveRetry is how long the browser waits before reconnecting, in
	// milliseconds, as the stream tells it.
	liveRetry = "2000"
)

// handleLive streams, as server-sent events, that something this person can
// see or something waiting on them has changed: `event: changed` with
// {"what":"access"}, {"what":"inbox"} or {"what":"chat"} (an answer of the
// person's chat started, ended, or waits on them: docs/adr/0070). Never what changed: the page asks
// the API again, as this person, and the API decides what they may see.
//
// With ?watch=<document id>, the page it has open, the stream also says
// which version of that document is current: `event: document` with
// {"id":…,"version":N} once when it opens and again whenever that changes,
// or {"id":…,"gone":true} when this person cannot read it -- deleted, no
// longer shared with them, or never theirs to read. After gone it says
// nothing more of it, so a document nobody may read cannot be watched for
// when it changes. It also says that what the page's dashboard keeps has
// changed (docs/adr/0042): `event: state` with {"id":…}, never what changed.
// And of the data pages that dashboard draws from: `event: sources` with
// {"id":…,"what":"document"} for a new version of one, or "state" for what
// one keeps. And that its comments changed (docs/adr/0048): `event:
// comments` with {"id":…}.
//
// Server-sent events rather than a WebSocket because nothing goes the other
// way, and the browser's EventSource reconnects by itself. The stream holds
// no database connection: the hub (internal/live) listens once for the whole
// process.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	if s.live == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	ctx := r.Context()
	var watch uuid.UUID
	if raw := r.URL.Query().Get("watch"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			s.fail(w, r, domain.Invalid("watch is a document id"))
			return
		}
		watch = id
	}
	// Subscribed before the stream opens, so nothing said after the browser
	// sees it open is missed; watching before the document is first looked
	// up, so no version saved in between is.
	sub := s.live.Subscribe(ActorFrom(ctx).ID)
	defer sub.Close()
	sub.Watch(watch)
	s.watchSources(ctx, sub)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	// nginx buffers a proxied response unless told not to, and a buffered
	// stream arrives all at once, when it ends. Caddy passes event streams
	// straight through by itself.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}

	// Through the controller, so the flush reaches the connection past any
	// middleware that wraps the writer and unwraps to it.
	rc := http.NewResponseController(w)
	send := func(chunk string) bool {
		if _, err := io.WriteString(w, chunk); err != nil {
			return false
		}
		if err := rc.Flush(); err != nil {
			if errors.Is(err, http.ErrNotSupported) {
				s.log.Error("live updates cannot be flushed: a middleware hides the connection",
					"request_id", RequestIDFrom(ctx))
			}
			return false
		}
		return true
	}

	// Something at once, so every proxy on the way passes the stream on now
	// rather than when it first has news.
	if !send("retry: " + liveRetry + "\n: open\n\n") {
		return
	}
	if watch != uuid.Nil && !send(s.watchedVersion(ctx, sub)) {
		return
	}

	heartbeat := time.NewTicker(liveHeartbeat)
	defer heartbeat.Stop()
	lifetime := time.NewTimer(liveLifetime)
	defer lifetime.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.live.Done():
			return
		case <-lifetime.C:
			return
		case <-heartbeat.C:
			if !send(":\n\n") {
				return
			}
		case <-sub.Changed():
			var b strings.Builder
			for _, what := range sub.Take() {
				if what == live.Document {
					b.WriteString(s.watchedVersion(ctx, sub))
					continue
				}
				if what == live.Sources || what == live.SourceState {
					// A data page of the dashboard being watched: a new
					// version of one, or what one keeps.
					if id := sub.Watching(); id != uuid.Nil {
						about := "document"
						if what == live.SourceState {
							about = "state"
						}
						b.WriteString("event: sources\ndata: {\"id\":\"" + id.String() + "\",\"what\":\"" + about + "\"}\n\n")
					}
					continue
				}
				if what == live.Comments {
					// Its comments changed (docs/adr/0048): only that, and
					// the page asks for them again, as its person.
					if id := sub.Watching(); id != uuid.Nil {
						b.WriteString("event: comments\ndata: {\"id\":\"" + id.String() + "\"}\n\n")
					}
					continue
				}
				if what == live.State {
					// Only that it changed: the page asks for the state
					// again, as its person.
					if id := sub.Watching(); id != uuid.Nil {
						b.WriteString("event: state\ndata: {\"id\":\"" + id.String() + "\"}\n\n")
					}
					continue
				}
				b.WriteString("event: changed\ndata: {\"what\":\"" + what + "\"}\n\n")
			}
			if b.Len() > 0 && !send(b.String()) {
				return
			}
		}
	}
}

// watchSources makes sub hear of the data pages the document it watches
// draws from (docs/adr/0042): those its person can read. A lookup that
// fails leaves it hearing of none, which costs a reload to see new numbers.
func (s *Server) watchSources(ctx context.Context, sub *live.Subscription) {
	id := sub.Watching()
	if id == uuid.Nil || s.dashboards == nil {
		return
	}
	ids, err := s.dashboards.SourceIDs(ctx, ActorFrom(ctx), id.String())
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("live updates: could not look up a dashboard's data pages",
				"document", id, "error", err, "request_id", RequestIDFrom(ctx))
		}
		return
	}
	sub.WatchWith(ids)
}

// watchedVersion looks up the document sub watches, as the stream's person,
// and says which version is current, or that it is gone for them -- and then
// stops watching it. A lookup that fails for any other reason says nothing:
// the page looks again when the stream reconnects.
func (s *Server) watchedVersion(ctx context.Context, sub *live.Subscription) string {
	id := sub.Watching()
	if id == uuid.Nil {
		return ""
	}
	event := struct {
		ID      uuid.UUID `json:"id"`
		Version int32     `json:"version,omitempty"`
		Gone    bool      `json:"gone,omitempty"`
	}{ID: id}
	doc, err := s.documents.Get(ctx, ActorFrom(ctx), id.String())
	switch {
	case errors.Is(err, domain.ErrNotFound):
		event.Gone = true
		sub.Watch(uuid.Nil)
	case err != nil:
		if ctx.Err() == nil {
			s.log.Warn("live updates: could not look up a watched document",
				"document", id, "error", err, "request_id", RequestIDFrom(ctx))
		}
		return ""
	default:
		event.Version = doc.Version
		// A new version may name other data pages.
		s.watchSources(ctx, sub)
	}
	data, _ := json.Marshal(event)
	return "event: document\ndata: " + string(data) + "\n\n"
}
