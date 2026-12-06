package api

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/export"
)

// The operator's surface: how the instance is doing, what the outbox gave up
// on, resetting a password, and a backup. All admin-only, and all reachable
// with a service token, which is the point -- these are the calls a tool
// managing several CoDNA instances makes.

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if s.status == nil {
		s.fail(w, r, domain.Invalid("status is not available on this server"))
		return
	}
	snap, err := s.status.Snapshot(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewStatus(snap))
}

func (s *Server) handleDeadEvents(w http.ResponseWriter, r *http.Request) {
	if s.status == nil {
		s.fail(w, r, domain.Invalid("status is not available on this server"))
		return
	}
	events, err := s.status.DeadLetters(r.Context(), ActorFrom(r.Context()), intParam(r, "limit", 100))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": viewDeadEvents(events)})
}

func (s *Server) handleRetryEvent(w http.ResponseWriter, r *http.Request) {
	if s.status == nil {
		s.fail(w, r, domain.Invalid("status is not available on this server"))
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("event"))
		return
	}
	if err := s.status.Retry(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetUserPassword(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("user"))
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.auth.SetPersonPassword(r.Context(), ActorFrom(r.Context()), id, req.Password); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSignOutUser ends every session a person has.
func (s *Server) handleSignOutUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("person"))
		return
	}
	ended, err := s.auth.SignOutEverywhere(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions_ended": ended})
}

// handleManagementAudit lists what management has done, newest first.
func (s *Server) handleManagementAudit(w http.ResponseWriter, r *http.Request) {
	if s.audit == nil {
		s.fail(w, r, domain.Invalid("the management audit is not available on this server"))
		return
	}
	q := r.URL.Query()
	f := audit.Filter{Action: q.Get("action"), Limit: intParam(r, "limit", 100)}
	for name, dst := range map[string]**uuid.UUID{"user": &f.User, "document": &f.Document} {
		if raw := q.Get(name); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				s.fail(w, r, domain.Invalid("%s must be an id", name))
				return
			}
			*dst = &id
		}
	}
	if raw := q.Get("before"); raw != "" {
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			s.fail(w, r, domain.Invalid("before must be an RFC 3339 time"))
			return
		}
		f.Before = &at
	}
	rows, err := s.audit.List(r.Context(), ActorFrom(r.Context()), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]auditView, 0, len(rows))
	for _, row := range rows {
		out = append(out, viewAudit(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out})
}

// handleExport streams what the caller can read as a tar.gz of markdown: the
// same tree `codna export` writes, over HTTP. It is never complete, and its
// manifest says so -- a complete export is `codna export --all` on the host,
// because nobody reaches everything through the API.
//
// Written to a temporary directory and streamed from there rather than built
// in memory: an export is the one response that can plausibly be larger than
// the process.
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	if s.exporter == nil {
		s.fail(w, r, domain.Invalid("export is not available on this server"))
		return
	}
	actor := ActorFrom(r.Context())

	opts := export.Options{
		WithHistory:    boolParam(r, "with_history"),
		IncludeDeleted: boolParam(r, "include_deleted"),
		WithOriginals:  !r.URL.Query().Has("with_originals") || boolParam(r, "with_originals"),
	}
	for _, name := range strings.Split(r.URL.Query().Get("spaces"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			space := domain.Space(name)
			if !space.Valid() {
				s.fail(w, r, domain.Invalid("unknown space %q", name))
				return
			}
			opts.Spaces = append(opts.Spaces, space)
		}
	}

	dir, err := os.MkdirTemp("", "codna-export-")
	if err != nil {
		s.fail(w, r, fmt.Errorf("create export directory: %w", err))
		return
	}
	defer os.RemoveAll(dir)

	if _, err := s.exporter.Export(r.Context(), actor, dir, opts); err != nil {
		s.fail(w, r, err)
		return
	}

	stamp := time.Now().UTC().Format("2006-01-02T150405Z")
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="codna-export-%s.tar.gz"`, stamp))
	w.WriteHeader(http.StatusOK)

	// Past this point a failure cannot change the status code; it truncates
	// the archive, which tar will report at the other end. Logged here so the
	// server side of that story is not silent.
	if err := writeTarGz(w, dir); err != nil {
		s.log.Error("export stream failed", "request_id", RequestIDFrom(r.Context()), "error", err)
	}
}

// writeTarGz archives a directory, paths relative to it, in a stable order.
func writeTarGz(w io.Writer, root string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			header.Name += "/"
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func boolParam(r *http.Request, key string) bool {
	switch strings.ToLower(r.URL.Query().Get(key)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
