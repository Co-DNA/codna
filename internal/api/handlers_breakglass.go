package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/breakglass"
	"github.com/Co-DNA/codna/internal/domain"
)

// Break-glass without reading. Every response here is metadata: who owns a
// document, where, when, who it is shared with, whether it is held -- never
// what it is called or what it says.

func (s *Server) handleFindDocuments(w http.ResponseWriter, r *http.Request) {
	if s.breakglass == nil {
		s.fail(w, r, domain.Invalid("break-glass is not available on this server"))
		return
	}
	q := r.URL.Query()
	f := breakglass.Filter{
		Owner: q.Get("owner"), Space: domain.Space(q.Get("space")),
		Status: domain.DocumentStatus(q.Get("status")), SharedWith: q.Get("shared_with"),
		Limit: intParam(r, "limit", 50),
	}
	for name, dst := range map[string]**bool{"deleted": &f.Deleted, "quarantined": &f.Quarantined} {
		if raw := q.Get(name); raw != "" {
			v, err := strconv.ParseBool(raw)
			if err != nil {
				s.fail(w, r, domain.Invalid("%s must be true or false", name))
				return
			}
			*dst = &v
		}
	}
	for name, dst := range map[string]**time.Time{
		"created_after": &f.CreatedAfter, "created_before": &f.CreatedBefore,
		"updated_after": &f.UpdatedAfter, "updated_before": &f.UpdatedBefore,
	} {
		if raw := q.Get(name); raw != "" {
			at, err := parseWhen(raw)
			if err != nil {
				s.fail(w, r, domain.Invalid("%s must be a date or an RFC 3339 time", name))
				return
			}
			*dst = &at
		}
	}
	if raw := q.Get("after"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			s.fail(w, r, domain.Invalid("after must be a document id"))
			return
		}
		f.After = id
	}

	docs, next, err := s.breakglass.Find(r.Context(), ActorFrom(r.Context()), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]docMetaView, 0, len(docs))
	for _, d := range docs {
		out = append(out, viewDocMeta(d))
	}
	var cursor *uuid.UUID
	if next != uuid.Nil {
		cursor = &next
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": out, "next": cursor})
}

func (s *Server) handleDocumentMetadata(w http.ResponseWriter, r *http.Request) {
	id, ok := s.docID(w, r)
	if !ok {
		return
	}
	d, err := s.breakglass.Get(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": viewDocDetail(d)})
}

func (s *Server) handleUnshare(w http.ResponseWriter, r *http.Request) {
	id, ok := s.docID(w, r)
	if !ok {
		return
	}
	n, err := s.breakglass.Unshare(r.Context(), ActorFrom(r.Context()), id, r.URL.Query().Get("principal"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": n})
}

func (s *Server) handleQuarantine(w http.ResponseWriter, r *http.Request) {
	id, ok := s.docID(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.breakglass.Quarantine(r.Context(), ActorFrom(r.Context()), id, req.Reason)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": viewDocDetail(d)})
}

func (s *Server) handleRelease(w http.ResponseWriter, r *http.Request) {
	id, ok := s.docID(w, r)
	if !ok {
		return
	}
	var req struct {
		// RestoreSharing gives back the shares the quarantine moved aside.
		RestoreSharing bool `json:"restore_sharing"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	d, restored, skipped, err := s.breakglass.Release(r.Context(), ActorFrom(r.Context()), id, req.RestoreSharing)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]map[string]string, 0, len(skipped))
	for _, sk := range skipped {
		out = append(out, map[string]string{"principal": sk.Label, "reason": sk.Reason})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"document": viewDocDetail(d), "restored": restored, "skipped": out,
	})
}

func (s *Server) docID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	if s.breakglass == nil {
		s.fail(w, r, domain.Invalid("break-glass is not available on this server"))
		return uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("document"))
		return uuid.Nil, false
	}
	return id, true
}

// parseWhen takes a date or a full time.
func parseWhen(raw string) (time.Time, error) {
	if at, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return at, nil
	}
	return time.Parse(time.DateOnly, raw)
}
