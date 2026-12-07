package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/recording"
)

// Recordings: audio and video that become raw transcripts (docs/adr/0017).
// A recording is sent in pieces, each under what a proxy in front of CoDNA
// takes, so a meeting of hours arrives through one that takes 64 MB, and an
// upload cut off part-way picks up where it stopped.

type recordingView struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Filename      string     `json:"filename"`
	MIMEType      string     `json:"mime_type"`
	Source        string     `json:"source"`
	Status        string     `json:"status"`
	Pieces        int        `json:"pieces"`
	Bytes         int64      `json:"bytes"`
	ExpectedBytes *int64     `json:"expected_bytes,omitempty"`
	DocumentID    *uuid.UUID `json:"document_id,omitempty"`
	Address       string     `json:"address,omitempty"`
	// MediaURL is where the recording itself is served, once it has a page.
	MediaURL string   `json:"media_url,omitempty"`
	Progress *float64 `json:"progress,omitempty"`
	Error    string   `json:"error,omitempty"`
	Mine     bool     `json:"mine"`
	CanRetry bool     `json:"can_retry"`
	// CanNameSpeakers says the one asking may say who its speakers are.
	CanNameSpeakers bool `json:"can_name_speakers"`
	// VoicedSpeakers is the speakers whose voice naming would remember.
	VoicedSpeakers []string   `json:"voiced_speakers,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	ReceivedAt     *time.Time `json:"received_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	TranscribedAt  *time.Time `json:"transcribed_at,omitempty"`
	// Meeting is set on a recording of a meeting.
	Meeting *meetingView `json:"meeting,omitempty"`
	// CutShort is set when the file arrived cut short, a download that
	// stopped part-way: what is known of the whole file.
	CutShort *cutShortView `json:"cut_short,omitempty"`
}

// cutShortView is what is known of a file that arrived cut short: what the
// whole file comes to, how long it says it is, and how much of its sound is
// here, each left out when it cannot be told.
type cutShortView struct {
	WholeBytes    int64    `json:"whole_bytes,omitempty"`
	LengthSeconds float64  `json:"length_seconds,omitempty"`
	SoundSeconds  *float64 `json:"sound_seconds,omitempty"`
}

// meetingView is a meeting as its page shows it.
type meetingView struct {
	// Status is the meetings service's: scheduled, waiting, live, ended,
	// ready, failed.
	Status string `json:"status"`
	// StartsAt is the time a planned meeting is for, and OpensAt when its
	// call opens.
	StartsAt     *time.Time        `json:"starts_at,omitempty"`
	OpensAt      *time.Time        `json:"opens_at,omitempty"`
	GuestURL     string            `json:"guest_url,omitempty"`
	Participants []participantView `json:"participants"`
	StartedAt    *time.Time        `json:"started_at,omitempty"`
	EndedAt      *time.Time        `json:"ended_at,omitempty"`
	// On says the call can still be joined.
	On     bool `json:"on"`
	CanEnd bool `json:"can_end"`
	// CanTranscribe says what was said so far may be sent to be transcribed.
	CanTranscribe bool `json:"can_transcribe"`
	// Parts are what was asked to be transcribed while the call was on.
	Parts []partView `json:"parts"`
}

// partView is a part of a meeting: what was said up to `until`, in seconds
// on the meeting's clock, transcribed while the call went on.
type partView struct {
	N       int     `json:"n"`
	Status  string  `json:"status"`
	AskedBy string  `json:"asked_by,omitempty"`
	Until   float64 `json:"until"`
}

func viewPart(p recording.Part) partView {
	return partView{N: p.N, Status: p.Status, AskedBy: p.AskedBy, Until: p.Until}
}

type participantView struct {
	Name     string     `json:"name"`
	Guest    bool       `json:"guest"`
	JoinedAt *time.Time `json:"joined_at,omitempty"`
	LeftAt   *time.Time `json:"left_at,omitempty"`
}

func viewMeeting(m *recording.Meeting) *meetingView {
	if m == nil {
		return nil
	}
	v := &meetingView{Status: m.Status, GuestURL: m.GuestURL, StartedAt: m.StartedAt, EndedAt: m.EndedAt,
		StartsAt: m.StartsAt, OpensAt: m.OpensAt,
		On: m.On, CanEnd: m.CanEnd, CanTranscribe: m.CanTranscribe,
		Participants: make([]participantView, 0, len(m.Participants)), Parts: make([]partView, 0, len(m.Parts))}
	for _, p := range m.Parts {
		v.Parts = append(v.Parts, viewPart(p))
	}
	for _, p := range m.Participants {
		v.Participants = append(v.Participants, participantView{Name: p.Name, Guest: p.Guest, JoinedAt: p.JoinedAt, LeftAt: p.LeftAt})
	}
	return v
}

func viewRecording(r recording.Recording) recordingView {
	v := recordingView{
		ID: r.ID.String(), Title: r.Title, Filename: r.Filename, MIMEType: r.MIMEType,
		Source: r.Source, Status: r.Status, Pieces: r.Pieces, Bytes: r.Bytes,
		ExpectedBytes: r.ExpectedBytes, DocumentID: r.Document, Address: r.Address,
		Progress: r.Progress, Error: r.Error, Mine: r.Mine, CanRetry: r.CanRetry,
		CanNameSpeakers: r.CanNameSpeakers, VoicedSpeakers: r.VoicedSpeakers,
		CreatedAt: r.Created, ReceivedAt: r.Received, FinishedAt: r.Finished, TranscribedAt: r.Transcribed,
		Meeting: viewMeeting(r.Meeting),
	}
	if c := r.CutShort; c != nil {
		v.CutShort = &cutShortView{WholeBytes: c.WholeBytes, LengthSeconds: c.Length, SoundSeconds: c.Sound}
	}
	// A meeting's recording arrives once the call is over, if it does.
	held := r.Source != recording.SourceMeeting || r.Bytes > 0
	if r.Document != nil && r.Status != recording.StatusUploading && held {
		v.MediaURL = "/api/documents/" + r.Document.String() + "/recording"
	}
	return v
}

// handleNameSpeaker gives a speaker of a page's transcript a name, for a
// person who can read it: every paragraph of theirs carries it, as the
// page's next version, and their voice is remembered under it, for the one
// asking, unless the request says "remember": false (docs/adr/0067).
func (s *Server) handleNameSpeaker(w http.ResponseWriter, r *http.Request) {
	if s.recordings == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Speaker  string `json:"speaker"`
		Name     string `json:"name"`
		Remember *bool  `json:"remember"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	named, err := s.recordings.NameSpeaker(r.Context(), actor, doc.ID, req.Speaker, req.Name, req.Remember == nil || *req.Remember)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"recording": viewRecording(named.Recording), "voiced": named.Voiced, "remembered": named.Remembered,
	})
}

// handleVoices lists the people the one asking named, whose voices their
// CoDNA remembers.
func (s *Server) handleVoices(w http.ResponseWriter, r *http.Request) {
	if s.recordings == nil {
		writeJSON(w, http.StatusOK, map[string]any{"voices": []recording.Voice{}})
		return
	}
	voices, err := s.recordings.Voices(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voices": voices})
}

// handleForgetVoice deletes every voiceprint kept under a name. The name is
// in the body, not the address: addresses are logged.
func (s *Server) handleForgetVoice(w http.ResponseWriter, r *http.Request) {
	if s.recordings == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.recordings.ForgetVoice(r.Context(), ActorFrom(r.Context()), req.Name); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) recordingsOff(w http.ResponseWriter, r *http.Request) bool {
	if s.recordings == nil {
		s.fail(w, r, domain.Invalid("recordings are not configured on this server"))
		return true
	}
	return false
}

// handleTranscription is what a person is told before recording: whether
// recordings are transcribed here, and the service's notice when it keeps them.
func (s *Server) handleTranscription(w http.ResponseWriter, r *http.Request) {
	if s.recordings == nil {
		writeJSON(w, http.StatusOK, map[string]any{"recordings": false, "enabled": false, "known": true})
		return
	}
	p := s.recordings.Policy(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"recordings":  true,
		"enabled":     p.Enabled,
		"known":       p.Known,
		"retained":    p.Retained,
		"notice":      p.Notice,
		"max_bytes":   s.recordings.MaxBytes(),
		"piece_bytes": recording.MaxPieceBytes,
	})
}

func (s *Server) handleCreateRecording(w http.ResponseWriter, r *http.Request) {
	if s.recordingsOff(w, r) {
		return
	}
	var req struct {
		Title    string `json:"title"`
		Filename string `json:"filename"`
		Source   string `json:"source"`
		Size     *int64 `json:"size"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	rec, err := s.recordings.Create(r.Context(), ActorFrom(r.Context()), recording.CreateInput{
		Title: req.Title, Filename: req.Filename, Source: req.Source, Size: req.Size,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"recording": viewRecording(rec)})
}

func (s *Server) handleListRecordings(w http.ResponseWriter, r *http.Request) {
	if s.recordingsOff(w, r) {
		return
	}
	rows, err := s.recordings.List(r.Context(), ActorFrom(r.Context()),
		boolParam(r, "unfinished"), int(intParam(r, "limit", 50)))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]recordingView, 0, len(rows))
	for _, row := range rows {
		out = append(out, viewRecording(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"recordings": out})
}

func (s *Server) recordingID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("recording"))
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) handleGetRecording(w http.ResponseWriter, r *http.Request) {
	if s.recordingsOff(w, r) {
		return
	}
	id, ok := s.recordingID(w, r)
	if !ok {
		return
	}
	rec, err := s.recordings.Get(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recording": viewRecording(rec)})
}

// handlePutPiece takes piece n of a recording, as the request body. Pieces
// arrive in order from 0; one sent again is fine. One sent ahead of a missing
// one is a 409 that names the piece wanted, so a sender that lost track can
// pick up from there.
func (s *Server) handlePutPiece(w http.ResponseWriter, r *http.Request) {
	if s.recordingsOff(w, r) {
		return
	}
	id, ok := s.recordingID(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		s.fail(w, r, domain.Invalid("pieces are numbered from 0"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, recording.MaxPieceBytes+1)
	rec, err := s.recordings.AddPiece(r.Context(), ActorFrom(r.Context()), id, n, r.Body)
	var gap *recording.OutOfOrder
	if errors.As(err, &gap) {
		writeOutOfOrder(w, gap)
		return
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		s.fail(w, r, domain.Invalid("a piece holds at most %d MiB", recording.MaxPieceBytes>>20))
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recording": viewRecording(rec)})
}

func writeOutOfOrder(w http.ResponseWriter, gap *recording.OutOfOrder) {
	var body struct {
		errorBody
		Next int `json:"next"`
	}
	body.Error.Code = "out_of_order"
	body.Error.Message = gap.Error()
	body.Next = gap.Next
	writeJSON(w, http.StatusConflict, body)
}

func (s *Server) handleFinishRecording(w http.ResponseWriter, r *http.Request) {
	if s.recordingsOff(w, r) {
		return
	}
	id, ok := s.recordingID(w, r)
	if !ok {
		return
	}
	var req struct {
		Pieces int `json:"pieces"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	rec, err := s.recordings.Finish(r.Context(), ActorFrom(r.Context()), id, req.Pieces)
	var gap *recording.OutOfOrder
	if errors.As(err, &gap) {
		writeOutOfOrder(w, gap)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"recording": viewRecording(rec)})
}

func (s *Server) handleRetryRecording(w http.ResponseWriter, r *http.Request) {
	if s.recordingsOff(w, r) {
		return
	}
	id, ok := s.recordingID(w, r)
	if !ok {
		return
	}
	rec, err := s.recordings.Retry(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"recording": viewRecording(rec)})
}

func (s *Server) handleDiscardRecording(w http.ResponseWriter, r *http.Request) {
	if s.recordingsOff(w, r) {
		return
	}
	id, ok := s.recordingID(w, r)
	if !ok {
		return
	}
	if err := s.recordings.Discard(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mediaCSP keeps a recording opened on its own from running anything; audio
// and video still play.
const mediaCSP = "default-src 'none'; media-src 'self'; sandbox"

// handleRecordingMedia serves a raw page's recording to whoever can read the
// page: the page is the recording's home, and sharing it shares both.
func (s *Server) handleRecordingMedia(w http.ResponseWriter, r *http.Request) {
	if s.recordings == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	doc, err := s.documents.Get(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	media, err := s.recordings.Media(r.Context(), doc.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer media.Body.Close()

	h := w.Header()
	h.Set("Content-Type", media.MIMEType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", mediaCSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-cache")
	disposition := "inline"
	if !recording.IsMedia(media.MIMEType) {
		disposition = "attachment"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": media.Filename}))
	if seeker, ok := media.Body.(io.ReadSeeker); ok {
		// Ranges, so a player can seek an hour in without the hour before.
		http.ServeContent(w, r, "", media.Modified, seeker)
		return
	}
	h.Set("Content-Length", strconv.FormatInt(media.Size, 10))
	_, _ = io.Copy(w, media.Body)
}
