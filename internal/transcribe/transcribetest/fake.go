// Package transcribetest is a transcription service for tests: the contract in
// docs/transcription.md, kept in memory, with its answers in the test's hands.
package transcribetest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"

	"github.com/Co-DNA/codna/internal/transcribe"
)

// Service is a fake transcription service. Jobs finish when the test says, or
// at once when AutoFinish is set.
type Service struct {
	Token  string
	Policy transcribe.Policy
	// Result is what a finished job answers. Retained in it is overridden by
	// Policy.Retained unless RetainedOverride is set.
	Result transcribe.Result
	// AutoFinish answers done on the first look at a job.
	AutoFinish bool
	// FailWith fails every new job with this error, when set.
	FailWith string
	// Unavailable answers 503 to everything while it is above zero, counting
	// down one per request.
	Unavailable int
	// SpeechStatus, when set, is how /v1/speech answers instead of with
	// audio, with SpeechError as its words: 409 for speech switched off, 503
	// for a voice not ready, 502 for an engine that refused.
	SpeechStatus int
	SpeechError  string

	mu       sync.Mutex
	jobs     map[string]*job
	byKey    map[string]string
	released []string
	sent     []Received
	submits  int
	spoken   []Spoken
	server   *httptest.Server
}

// Spoken is a text the fake was asked to read aloud.
type Spoken struct {
	Text, Language string
}

type job struct {
	transcribe.Job
	filename, mime string
	size           int
	sum            string
	tracks         []ReceivedTrack
}

// Received is a recording the fake was sent.
type Received struct {
	ID, Filename, MIMEType string
	Size                   int
	SHA256                 string
	Status                 string
	// Tracks is set for a recording sent as several tracks.
	Tracks []ReceivedTrack
}

// ReceivedTrack is one track of a recording sent as several.
type ReceivedTrack struct {
	Part, Speaker, Filename, MIMEType string
	Offset                            float64
	Size                              int
	SHA256                            string
}

func New() *Service {
	return &Service{
		Token:  "test-token",
		Policy: transcribe.Policy{},
		Result: transcribe.Result{
			Language: "en", Duration: 75.5, Engine: "fake-whisper",
			Speakers: []string{"Speaker 1", "Speaker 2"},
			Segments: []transcribe.Segment{
				{Start: 0, End: 4.2, Speaker: "Speaker 1", Text: "Let's start with the budget."},
				{Start: 4.5, End: 9, Speaker: "Speaker 1", Text: "It is over by a tenth."},
				{Start: 9.4, End: 15, Speaker: "Speaker 2", Text: "I sent the numbers on Friday."},
				{Start: 70, End: 75.5, Speaker: "Speaker 1", Text: "Then we are agreed."},
			},
		},
		jobs:  map[string]*job{},
		byKey: map[string]string{},
	}
}

// Start serves the fake on a local port; Close stops it.
func (s *Service) Start() string {
	s.server = httptest.NewServer(s)
	return s.server.URL
}

func (s *Service) Close() {
	if s.server != nil {
		s.server.Close()
	}
}

// Finish ends a job as done with the fake's Result.
func (s *Service) Finish(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j, ok := s.jobs[id]; ok {
		s.finish(j)
	}
}

// Fail ends a job as failed.
func (s *Service) Fail(id, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j, ok := s.jobs[id]; ok {
		j.Status, j.Error, j.Result = transcribe.StatusFailed, reason, nil
	}
}

// Forget drops a job, as a service that lost it would.
func (s *Service) Forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.jobs, id)
}

// Jobs is what the fake was sent, in no particular order.
func (s *Service) Jobs() []Received {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Received, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, Received{ID: j.ID, Filename: j.filename, MIMEType: j.mime,
			Size: j.size, SHA256: j.sum, Status: j.Status, Tracks: j.tracks})
	}
	return out
}

// Sent is every recording that made a new job, in order, as it arrived:
// still listed once the job is let go of.
func (s *Service) Sent() []Received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Received(nil), s.sent...)
}

// Submits counts POSTs that made a new job (not those answered from an
// idempotency key).
func (s *Service) Submits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.submits
}

// Spoken is every text the fake read aloud, in order: a test counts them to
// see what CoDNA kept and what it asked for again.
func (s *Service) Spoken() []Spoken {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Spoken(nil), s.spoken...)
}

// MP3 is the audio the fake answers for a text: MPEG-1 Layer III frames,
// silent but for the text's hash in the first, so two texts never sound
// alike to a test.
func MP3(text string) []byte {
	const frame = 417 // 128 kbit/s at 44.1 kHz
	out := make([]byte, 0, frame*4)
	sum := sha256.Sum256([]byte(text))
	for i := 0; i < 4; i++ {
		f := make([]byte, frame)
		copy(f, []byte{0xFF, 0xFB, 0x90, 0x64})
		if i == 0 {
			copy(f[36:], sum[:])
		}
		out = append(out, f...)
	}
	return out
}

// Released is the jobs CoDNA let go of.
func (s *Service) Released() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.released...)
}

func (s *Service) finish(j *job) {
	r := s.Result
	if len(j.tracks) > 0 {
		r = tracksResult(r, j.tracks)
	}
	r.Retained = s.Policy.Retained
	if r.Retained && r.Notice == "" {
		r.Notice = s.Policy.Notice
	}
	j.Status, j.Progress, j.Result = transcribe.StatusDone, nil, &r
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.Unavailable > 0 {
		s.Unavailable--
		s.mu.Unlock()
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "busy"})
		return
	}
	s.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+s.Token {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unknown token"})
		return
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/v1/policy":
		s.mu.Lock()
		p := s.Policy
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, p)

	case r.Method == http.MethodPost && path == "/v1/speech":
		s.speak(w, r)

	case r.Method == http.MethodPost && path == "/v1/jobs" &&
		strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data"):
		s.submitTracks(w, r)

	case r.Method == http.MethodPost && path == "/v1/jobs":
		data, err := io.ReadAll(r.Body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the recording did not arrive whole"})
			return
		}
		if r.ContentLength >= 0 && int64(len(data)) != r.ContentLength {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "length mismatch"})
			return
		}
		ct := r.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "audio/") && !strings.HasPrefix(ct, "video/") {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "not audio or video: " + ct})
			return
		}
		key := r.Header.Get("Idempotency-Key")
		s.mu.Lock()
		if id, ok := s.byKey[key]; ok && key != "" {
			if j, ok := s.jobs[id]; ok {
				s.mu.Unlock()
				writeJSON(w, http.StatusAccepted, j.Job)
				return
			}
		}
		s.submits++
		sum := sha256.Sum256(data)
		j := &job{Job: transcribe.Job{ID: fmt.Sprintf("job-%d", s.submits), Status: transcribe.StatusQueued},
			filename: r.URL.Query().Get("filename"), mime: ct, size: len(data), sum: hex.EncodeToString(sum[:])}
		if s.FailWith != "" {
			j.Status, j.Error = transcribe.StatusFailed, s.FailWith
		}
		s.jobs[j.ID] = j
		if key != "" {
			s.byKey[key] = j.ID
		}
		s.sent = append(s.sent, Received{ID: j.ID, Filename: j.filename, MIMEType: j.mime, Size: j.size, SHA256: j.sum})
		out := j.Job
		s.mu.Unlock()
		writeJSON(w, http.StatusAccepted, out)

	case strings.HasPrefix(path, "/v1/jobs/"):
		id := strings.TrimPrefix(path, "/v1/jobs/")
		s.mu.Lock()
		defer s.mu.Unlock()
		j, ok := s.jobs[id]
		if r.Method == http.MethodDelete {
			s.released = append(s.released, id)
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(s.jobs, id)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such job"})
			return
		}
		if s.AutoFinish && j.Status != transcribe.StatusFailed && j.Status != transcribe.StatusDone {
			s.finish(j)
		} else if j.Status == transcribe.StatusQueued {
			half := 0.5
			j.Status, j.Progress = transcribe.StatusRunning, &half
		}
		writeJSON(w, http.StatusOK, j.Job)

	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

// speak reads a text aloud, as docs/speech.md lays it out.
func (s *Service) speak(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text     string `json:"text"`
		Language string `json:"language"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "not the JSON the contract describes"})
		return
	}
	s.mu.Lock()
	p, status, words := s.Policy, s.SpeechStatus, s.SpeechError
	s.mu.Unlock()
	switch {
	case status != 0:
		writeJSON(w, status, map[string]string{"error": words})
		return
	case !p.Speech:
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Read aloud is off for this workspace."})
		return
	case strings.TrimSpace(in.Text) == "" || len([]rune(in.Text)) > p.SpeechMax():
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("The text must be 1 to %d characters.", p.SpeechMax())})
		return
	}
	s.mu.Lock()
	s.spoken = append(s.spoken, Spoken{Text: in.Text, Language: in.Language})
	s.mu.Unlock()
	audio := MP3(in.Text)
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Content-Length", fmt.Sprint(len(audio)))
	if p.SpeechEngine != "" {
		w.Header().Set("X-Speech-Engine", p.SpeechEngine)
	}
	if p.SpeechVoice != "" {
		w.Header().Set("X-Speech-Voice", p.SpeechVoice)
	}
	_, _ = w.Write(audio)
}

// submitTracks takes a recording sent as several tracks, as the contract
// lays it out: the list of tracks, then each one's bytes.
func (s *Service) submitTracks(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	takes := s.Policy.Tracks
	s.mu.Unlock()
	if !takes {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "this service takes one recording at a time"})
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "not a multipart form"})
		return
	}
	var list []struct {
		Part    string  `json:"part"`
		Speaker string  `json:"speaker"`
		Offset  float64 `json:"offset"`
	}
	got := map[string]ReceivedTrack{}
	total, first := 0, true
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the form did not arrive whole"})
			return
		}
		data, err := io.ReadAll(p)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the form did not arrive whole"})
			return
		}
		if first {
			first = false
			if p.FormName() != "tracks" || json.Unmarshal(data, &list) != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the list of tracks comes first"})
				return
			}
			continue
		}
		sum := sha256.Sum256(data)
		got[p.FormName()] = ReceivedTrack{Part: p.FormName(), Filename: p.FileName(),
			MIMEType: p.Header.Get("Content-Type"), Size: len(data), SHA256: hex.EncodeToString(sum[:])}
		total += len(data)
	}
	if r.ContentLength >= 0 && r.ContentLength < int64(total) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "length mismatch"})
		return
	}
	tracks := make([]ReceivedTrack, 0, len(list))
	for _, e := range list {
		t, ok := got[e.Part]
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no part " + e.Part})
			return
		}
		t.Speaker, t.Offset = e.Speaker, e.Offset
		tracks = append(tracks, t)
	}
	if len(tracks) == 0 || len(tracks) != len(got) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "every track is listed once"})
		return
	}

	key := r.Header.Get("Idempotency-Key")
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.byKey[key]; ok && key != "" {
		if j, ok := s.jobs[id]; ok {
			writeJSON(w, http.StatusAccepted, j.Job)
			return
		}
	}
	s.submits++
	j := &job{Job: transcribe.Job{ID: fmt.Sprintf("job-%d", s.submits), Status: transcribe.StatusQueued},
		filename: r.URL.Query().Get("filename"), mime: "multipart/form-data", size: total, tracks: tracks}
	if s.FailWith != "" {
		j.Status, j.Error = transcribe.StatusFailed, s.FailWith
	}
	s.jobs[j.ID] = j
	if key != "" {
		s.byKey[key] = j.ID
	}
	s.sent = append(s.sent, Received{ID: j.ID, Filename: j.filename, MIMEType: j.mime, Size: j.size, Tracks: tracks})
	writeJSON(w, http.StatusAccepted, j.Job)
}

// tracksResult is what a recording sent as tracks answers: a line from each
// track at its offset, under its speaker's name, so a test can see who said
// what and when.
func tracksResult(r transcribe.Result, tracks []ReceivedTrack) transcribe.Result {
	sorted := append([]ReceivedTrack(nil), tracks...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Offset < sorted[j].Offset })
	r.Speakers, r.Segments, r.Duration = nil, nil, 0
	seen := map[string]bool{}
	for _, t := range sorted {
		if !seen[t.Speaker] {
			seen[t.Speaker] = true
			r.Speakers = append(r.Speakers, t.Speaker)
		}
		r.Segments = append(r.Segments, transcribe.Segment{
			Start: t.Offset, End: t.Offset + 3, Speaker: t.Speaker, Text: "This is " + t.Speaker + " speaking.",
		})
		r.Duration = max(r.Duration, t.Offset+3)
	}
	return r
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// SetPolicy changes the policy while the fake is serving.
func (s *Service) SetPolicy(p transcribe.Policy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Policy = p
}

// SetSpeechAnswer makes /v1/speech answer status with words instead of
// audio, while the fake is serving; status 0 answers audio again.
func (s *Service) SetSpeechAnswer(status int, words string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.SpeechStatus, s.SpeechError = status, words
}

// SetUnavailable answers 503 to the next n requests, while the fake is
// serving.
func (s *Service) SetUnavailable(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Unavailable = n
}
