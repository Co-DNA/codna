package api

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/domain"
)

// A page's files: images and PDFs that belong to it and have its permission.
// See docs/adr/0015.

type fileView struct {
	Name string `json:"name"`
	// Href is how the page refers to it: onboarding.files/diagram.png.
	Href string `json:"href"`
	// Path is its place in an export; URL is where it is served.
	Path      string    `json:"path"`
	URL       string    `json:"url"`
	MIMEType  string    `json:"mime_type"`
	Size      int64     `json:"size"`
	Image     bool      `json:"image"`
	CreatedAt time.Time `json:"created_at"`
}

func viewFile(a attachment.Attachment) fileView {
	return fileView{
		Name: a.Name, Href: a.Href(), Path: a.Path(), URL: fileURL(a),
		MIMEType: a.MIMEType, Size: a.Size, Image: a.IsImage(), CreatedAt: a.CreatedAt,
	}
}

// fileURL is where a file is served, each segment escaped: a page's slug and
// a file's name may be in any script.
func fileURL(a attachment.Attachment) string {
	return (&url.URL{Path: "/api/files/" + a.Path()}).EscapedPath()
}

// handleUploadFile adds one file to a page: the multipart field "file".
func (s *Server) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	if s.files == nil {
		s.fail(w, r, domain.Invalid("files are not configured on this server"))
		return
	}
	// The limit is enforced again by the service; this one keeps a body that
	// is far too large from being read at all. A megabyte over, for the
	// multipart framing around the file.
	r.Body = http.MaxBytesReader(w, r.Body, attachment.MaxBytes+(1<<20))
	if err := r.ParseMultipartForm(maxUploadMemory); err != nil {
		s.fail(w, r, domain.Invalid("expected a multipart upload of at most %d MB: %v", attachment.MaxBytes>>20, err))
		return
	}
	defer r.MultipartForm.RemoveAll()

	headers := r.MultipartForm.File["file"]
	if len(headers) != 1 {
		s.fail(w, r, domain.Invalid("send one file, in the field named file"))
		return
	}
	f, err := headers[0].Open()
	if err != nil {
		s.fail(w, r, domain.Invalid("could not read the uploaded file"))
		return
	}
	defer f.Close()

	a, err := s.files.Upload(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), headers[0].Filename, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, viewFile(a))
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	if s.files == nil {
		writeJSON(w, http.StatusOK, map[string]any{"files": []fileView{}})
		return
	}
	files, err := s.files.List(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]fileView, 0, len(files))
	for _, a := range files {
		out = append(out, viewFile(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": out})
}

// fileCSP is how GitHub serves raw user content: an image opened on its own
// still displays, and nothing in any file can run.
const fileCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// handleServeFile serves a page's file by its place in an export:
// /api/files/wiki/engineering/onboarding.files/diagram.png. The bytes are
// assumed hostile; the headers are what make them safe to show.
func (s *Server) handleServeFile(w http.ResponseWriter, r *http.Request) {
	if s.files == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	a, err := s.files.Find(r.Context(), ActorFrom(r.Context()), r.PathValue("path"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	body, err := s.files.Open(r.Context(), a)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer body.Close()

	h := w.Header()
	// The type sniffed at upload, and the browser told not to sniff again.
	h.Set("Content-Type", a.MIMEType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", fileCSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	// Kept, and asked about again each time: a share taken away holds from
	// the next view, and the answer is a 304 when nothing changed.
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+a.ETag()+`"`)
	// PDFs download: browsers' viewers do not run under a sandboxing policy,
	// and an inline PDF on this origin is not worth the exposure.
	disposition := "inline"
	if !a.IsImage() {
		disposition = "attachment"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": a.Name}))

	if seeker, ok := body.(io.ReadSeeker); ok {
		// Ranges, HEAD and If-None-Match, against the ETag set above.
		http.ServeContent(w, r, "", a.CreatedAt, seeker)
		return
	}
	if match := r.Header.Get("If-None-Match"); match == `"`+a.ETag()+`"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = io.Copy(w, body)
}
