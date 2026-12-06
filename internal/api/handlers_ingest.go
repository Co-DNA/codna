package api

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/recording"
)

// maxUploadMemory is how much of a multipart body is buffered in RAM before it
// spills to a temp file. The ingest service enforces the real size limit.
const maxUploadMemory = 8 << 20

// uploadBatch is how many documents of the largest size one upload may carry.
// The web app sends a drop of several files as one request.
const uploadBatch = 16

// maxUploadBody is the most one upload's body may hold: a batch of documents,
// or one recording, whichever is larger, and a little for the multipart
// framing. Without it the whole body is spilled to temporary files before any
// file's own limit is looked at, so one request could fill the disk.
func (s *Server) maxUploadBody() int64 {
	limit := uploadBatch * s.ingest.MaxBytes()
	if s.recordings != nil && s.recordings.MaxBytes() > limit {
		limit = s.recordings.MaxBytes()
	}
	return limit + 1<<20
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if s.ingest == nil {
		s.fail(w, r, domain.Invalid("ingestion is not configured on this server"))
		return
	}

	limit := s.maxUploadBody()
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(maxUploadMemory); err != nil {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.fail(w, r, domain.Invalid("an upload holds at most %d MB in all: send fewer files at once", limit>>20))
			return
		}
		s.fail(w, r, domain.Invalid("expected a multipart upload: %v", err))
		return
	}
	defer r.MultipartForm.RemoveAll()

	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		s.fail(w, r, domain.Invalid("no file in the request (field name: file)"))
		return
	}

	actor := ActorFrom(r.Context())
	results := make([]ingestView, 0, len(files))
	failures := make([]uploadFailure, 0)

	// Each file is ingested independently. One unreadable PDF in a batch of
	// twenty should not discard the nineteen that converted.
	for _, header := range files {
		f, err := header.Open()
		if err != nil {
			failures = append(failures, uploadFailure{
				Filename: header.Filename, Error: "could not read the uploaded file"})
			continue
		}
		// Audio and video become recordings: kept, filed, and transcribed in
		// the background, rather than converted here.
		if s.recordings != nil && isMedia(f) {
			rec, err := s.recordings.Upload(r.Context(), actor, header.Filename, "", f)
			f.Close()
			if err != nil {
				failures = append(failures, uploadFailure{
					Filename: header.Filename, Error: userFacing(err)})
				continue
			}
			results = append(results, viewRecordingIngestion(rec))
			continue
		}
		res, err := s.ingest.File(r.Context(), actor, header.Filename, f)
		f.Close()
		if err != nil {
			failures = append(failures, uploadFailure{
				Filename: header.Filename, Error: userFacing(err)})
			continue
		}
		results = append(results, viewIngestion(res))
	}

	// Reported as a 201 even when every file failed. The response is a report
	// on a batch, and "none of them converted" is a report -- flattening it
	// into one error would drop the per-file reasons, which is precisely what
	// the uploader needs to know. A malformed request is a 400, above.
	writeJSON(w, http.StatusCreated, map[string]any{
		"ingested": results,
		"failed":   failures,
	})
}

func (s *Server) handleIngestText(w http.ResponseWriter, r *http.Request) {
	if s.ingest == nil {
		s.fail(w, r, domain.Invalid("ingestion is not configured on this server"))
		return
	}

	var req struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Source  string `json:"source"`
		Format  string `json:"format"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}

	res, err := s.ingest.Text(r.Context(), ActorFrom(r.Context()), ingest.TextInput{
		Title: strings.TrimSpace(req.Title), Content: req.Content,
		Source: strings.TrimSpace(req.Source), Format: req.Format,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, viewIngestion(res))
}

// handleListIngestions answers "did that upload actually land?" -- including
// for the ones that failed, which have no document to look for.
func (s *Server) handleListIngestions(w http.ResponseWriter, r *http.Request) {
	if s.ingest == nil {
		s.fail(w, r, domain.Invalid("ingestion is not configured on this server"))
		return
	}
	limit := int(intParam(r, "limit", 50))
	rows, err := s.ingest.Recent(r.Context(), ActorFrom(r.Context()), limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := viewIngestionRows(rows)
	if s.recordings != nil {
		unfiled, err := s.recordings.Unfiled(r.Context(), ActorFrom(r.Context()), limit)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		out = append(unfiledRows(unfiled), out...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ingestions": out})
}

// userFacing renders a per-file failure for a batch upload, where the response
// is a 201 and the error has nowhere else to go.
//
// Only ErrInvalid carries a message meant for a person. Anything else is an
// internal fault, and repeating it into the response would leak internals to
// every user who uploads a file at the wrong moment.
func userFacing(err error) string {
	if errors.Is(err, domain.ErrInvalid) {
		return domain.Message(err)
	}
	return "could not be ingested: an internal error occurred"
}

// isMedia sniffs an uploaded file for audio or video, and leaves it read from
// the start again.
func isMedia(f multipart.File) bool {
	head := make([]byte, 3072)
	n, _ := io.ReadFull(f, head)
	_, err := f.Seek(0, io.SeekStart)
	if err != nil || n == 0 {
		return false
	}
	_, err = recording.Sniff(head[:n])
	return err == nil
}

// viewRecordingIngestion reports a recording among a batch of uploads: filed,
// and on its way to being transcribed.
func viewRecordingIngestion(r recording.Recording) ingestView {
	v := ingestView{Address: r.Address, Title: r.Title, Converter: "transcription"}
	if r.Document != nil {
		v.DocumentID = *r.Document
	}
	if r.Ingestion != nil {
		v.IngestionID = *r.Ingestion
	}
	switch r.Status {
	case recording.StatusUntranscribed:
		v.Warning = "Kept, but not transcribed: this CoDNA has no transcription service."
	case recording.StatusQueued:
		v.Warning = "Being transcribed. The transcript will be the next version of its page."
	}
	return v
}
