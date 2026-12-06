package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/speech"
)

// Reading aloud (docs/adr/0054, docs/speech.md). A page or a chat answer is
// asked about first -- how many pieces it reads in -- and then each piece's
// audio, one at a time, while the one before plays. The pieces are worked
// out again on each request from what is read now, so nothing is held
// between them; a page's version in the request is what says the pieces
// still mean what they meant.

// speechView is what reading something aloud takes.
type speechView struct {
	// Version is the page's, for a page; a piece asked for with another
	// is refused, so a player restarts rather than mix two versions.
	Version    int32  `json:"version,omitempty"`
	Pieces     int    `json:"pieces"`
	Characters int    `json:"characters"`
	Language   string `json:"language,omitempty"`
}

// speaker is the person asking, when they may have things read aloud:
// people only, not agents, as with the chat.
func (s *Server) speaker(r *http.Request) (domain.Actor, error) {
	actor := ActorFrom(r.Context())
	if actor.IsAgent() {
		return actor, domain.Denied("read aloud", domain.Decision{Reason: domain.ReasonAgent})
	}
	if s.speech == nil {
		return actor, speech.Off
	}
	return actor, nil
}

// pageReading is the page and its words laid out in pieces.
func (s *Server) pageReading(r *http.Request) (int32, speech.Reading, error) {
	actor, err := s.speaker(r)
	if err != nil {
		return 0, speech.Reading{}, err
	}
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		return 0, speech.Reading{}, err
	}
	reading, err := s.speech.Read(r.Context(), speech.PageText(doc.Title, doc.Content))
	return doc.Version, reading, err
}

func (s *Server) handleDocumentSpeech(w http.ResponseWriter, r *http.Request) {
	version, reading, err := s.pageReading(r)
	if err != nil {
		s.failSpeech(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, speechView{Version: version, Pieces: len(reading.Pieces),
		Characters: reading.Characters, Language: reading.Language})
}

func (s *Server) handleDocumentSpeechPiece(w http.ResponseWriter, r *http.Request) {
	version, reading, err := s.pageReading(r)
	if err != nil {
		s.failSpeech(w, r, err)
		return
	}
	v := r.URL.Query().Get("version")
	if v != "" {
		if want, err := strconv.Atoi(v); err != nil || int32(want) != version {
			s.fail(w, r, errPageChanged)
			return
		}
	}
	// Without a version, the address means whatever the page says now, so
	// the browser asks again each time rather than keep it.
	s.servePiece(w, r, reading, v != "")
}

// errPageChanged refuses a piece of a version that is no longer the page's.
var errPageChanged = fmt.Errorf("%s: %w", "The page changed since it started playing; start again.", domain.ErrVersionConflict)

// answerReading is one of the person's chat answers laid out in pieces.
func (s *Server) answerReading(r *http.Request) (speech.Reading, error) {
	actor, err := s.speaker(r)
	if err != nil {
		return speech.Reading{}, err
	}
	if s.chat == nil {
		return speech.Reading{}, domain.ErrNotFound
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return speech.Reading{}, domain.DeniedRead("answer")
	}
	text, err := s.chat.AnswerText(r.Context(), actor, id)
	if err != nil {
		return speech.Reading{}, err
	}
	return s.speech.Read(r.Context(), speech.AnswerText(text))
}

func (s *Server) handleAnswerSpeech(w http.ResponseWriter, r *http.Request) {
	reading, err := s.answerReading(r)
	if err != nil {
		s.failSpeech(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, speechView{Pieces: len(reading.Pieces),
		Characters: reading.Characters, Language: reading.Language})
}

func (s *Server) handleAnswerSpeechPiece(w http.ResponseWriter, r *http.Request) {
	reading, err := s.answerReading(r)
	if err != nil {
		s.failSpeech(w, r, err)
		return
	}
	// An answer never changes once written.
	s.servePiece(w, r, reading, true)
}

// servePiece answers piece {n} of a reading as audio. lasting is whether its
// address names what it says for good, so the browser may keep it.
func (s *Server) servePiece(w http.ResponseWriter, r *http.Request, reading speech.Reading, lasting bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(reading.Pieces) {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	audio, err := s.speech.Audio(r.Context(), reading.Pieces[n], reading.Language)
	if err != nil {
		s.failSpeech(w, r, err)
		return
	}
	defer audio.Body.Close()

	h := w.Header()
	h.Set("Content-Type", audio.ContentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", mediaCSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	// A piece of an answer, or of a page's version, says the same for good,
	// so what was fetched once holds for the day.
	if lasting {
		h.Set("Cache-Control", "private, max-age=86400")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	h.Set("ETag", `"`+audio.Key[:32]+`"`)
	if seeker, ok := audio.Body.(io.ReadSeeker); ok {
		http.ServeContent(w, r, "", audio.Made, seeker)
		return
	}
	h.Set("Content-Length", strconv.FormatInt(audio.Size, 10))
	_, _ = io.Copy(w, audio.Body)
}

// failSpeech answers a refusal from the voice with its own status and
// words, and anything else as any failure is.
func (s *Server) failSpeech(w http.ResponseWriter, r *http.Request, err error) {
	var refusal *speech.Refusal
	if !errors.As(err, &refusal) {
		s.fail(w, r, err)
		return
	}
	if refusal.Status >= 500 {
		s.log.Warn("reading aloud failed", "path", r.URL.Path, "request_id", RequestIDFrom(r.Context()), "error", err)
	}
	if refusal.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(refusal.RetryAfter.Seconds())+1))
	}
	var body errorBody
	body.Error.Code = refusal.Code
	body.Error.Message = refusal.Message
	writeJSON(w, refusal.Status, body)
}
