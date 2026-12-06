package api

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/importer"
)

// handleStartImport takes an export archive and queues its import.
//
// The body is read as a stream rather than parsed into memory or a temporary
// file first: an archive can be hundreds of megabytes, and the importer spools
// it once, itself. So the folder field, when there is one, has to come before
// the file.
func (s *Server) handleStartImport(w http.ResponseWriter, r *http.Request) {
	if s.imports == nil {
		s.fail(w, r, domain.Invalid("imports are not configured on this server"))
		return
	}
	// A little over the archive limit, for the multipart framing and the
	// folder field. The importer enforces the archive's own size.
	r.Body = http.MaxBytesReader(w, r.Body, s.imports.MaxArchiveBytes()+1<<20)

	parts, err := r.MultipartReader()
	if err != nil {
		s.fail(w, r, domain.Invalid("expected a multipart upload with the archive in a field named file"))
		return
	}

	var (
		folder  string
		started *importer.Import
	)
	for {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.fail(w, r, domain.Invalid("the upload did not arrive whole"))
			return
		}
		switch part.FormName() {
		case "folder":
			if started != nil {
				s.fail(w, r, domain.Invalid("send the folder field before the file"))
				return
			}
			value, err := io.ReadAll(io.LimitReader(part, 1024))
			if err != nil {
				s.fail(w, r, domain.Invalid("the upload did not arrive whole"))
				return
			}
			folder = string(value)
		case "file":
			if started != nil {
				s.fail(w, r, domain.Invalid("one archive per import"))
				return
			}
			imp, err := s.imports.Start(r.Context(), ActorFrom(r.Context()), importer.StartInput{
				Filename: part.FileName(), Archive: part, Folder: folder,
			})
			if err != nil {
				s.fail(w, r, err)
				return
			}
			started = &imp
		}
		part.Close()
	}
	if started == nil {
		s.fail(w, r, domain.Invalid("no archive in the request (field name: file)"))
		return
	}
	// Accepted, not created: the pages are written in the background, and
	// the import's own address says how far it has got.
	writeJSON(w, http.StatusAccepted, map[string]any{"import": viewImport(*started, true)})
}

func (s *Server) handleListImports(w http.ResponseWriter, r *http.Request) {
	if s.imports == nil {
		s.fail(w, r, domain.Invalid("imports are not configured on this server"))
		return
	}
	rows, err := s.imports.List(r.Context(), ActorFrom(r.Context()), int(intParam(r, "limit", 50)))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]importView, 0, len(rows))
	for _, row := range rows {
		out = append(out, viewImport(row, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"imports": out})
}

func (s *Server) handleGetImport(w http.ResponseWriter, r *http.Request) {
	if s.imports == nil {
		s.fail(w, r, domain.Invalid("imports are not configured on this server"))
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("import"))
		return
	}
	imp, err := s.imports.Get(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"import": viewImport(imp, true)})
}

type importView struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Format  string `json:"format"`
	Archive string `json:"archive"`
	// Folder is the folder's address, "raw:imports/acme"; Space and Path
	// are its parts, for building a link to it.
	Folder string `json:"folder"`
	Space  string `json:"space"`
	Path   string `json:"path"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
	// Summary counts what the report lists, for a listing that leaves the
	// lists out.
	Summary    *importSummary   `json:"summary,omitempty"`
	Report     *importer.Report `json:"report,omitempty"`
	Error      string           `json:"error,omitempty"`
	CreatedAt  time.Time        `json:"created_at"`
	StartedAt  *time.Time       `json:"started_at,omitempty"`
	FinishedAt *time.Time       `json:"finished_at,omitempty"`
}

type importSummary struct {
	Created    int `json:"created"`
	Updated    int `json:"updated"`
	Unchanged  int `json:"unchanged"`
	Failed     int `json:"failed"`
	Skipped    int `json:"skipped"`
	Unresolved int `json:"unresolved"`
}

func viewImport(i importer.Import, withReport bool) importView {
	v := importView{
		ID: i.ID.String(), Status: i.Status, Format: i.Format, Archive: i.Archive,
		Folder: i.FolderAddress(), Space: string(i.Folder.Space), Path: i.Folder.Path,
		Done: i.Done, Total: i.Total, Error: i.Error,
		CreatedAt: i.Created, StartedAt: i.Started, FinishedAt: i.Finished,
	}
	if r := i.Report; r != nil {
		v.Summary = &importSummary{
			Created: r.Created, Updated: r.Updated, Unchanged: r.Unchanged,
			Failed: len(r.Failed) + r.More["failed"], Skipped: len(r.Skipped) + r.More["skipped"],
			Unresolved: len(r.Unresolved) + r.More["unresolved"],
		}
		if withReport {
			v.Report = r
		}
	}
	return v
}
