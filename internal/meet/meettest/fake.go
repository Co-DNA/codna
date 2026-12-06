// Package meettest is a meetings service for tests: the contract in
// docs/meetings.md, kept in memory, with the meetings' course in the test's
// hands. Nobody is ever in a call: the test says who was, and what was recorded.
package meettest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/Co-DNA/codna/internal/meet"
)

// Service is a fake meetings service.
type Service struct {
	Token string
	// Unavailable answers 503 to everything while it is above zero, counting
	// down one per request.
	Unavailable int
	// ReadyOnEnd makes a meeting ended from the workspace ready at once, with
	// what SetRecording gave it.
	ReadyOnEnd bool

	mu       sync.Mutex
	meetings map[string]*meeting
	byKey    map[string]string
	order    []string
	joins    []Joined
	asked    []string
	ended    []string
	released []string
	fetched  []string
	server   *httptest.Server
}

// Started is a meeting as CoDNA asked for it.
type Started struct {
	ID, Key, Title, Workspace, Notice, PageURL string
	Host                                       meet.Person
	Guests                                     bool
	// StartsAt is the time it was planned for; nil for one started at once.
	StartsAt *time.Time
}

// OpensBefore is how long before a planned meeting's time the fake opens its
// room, as the hosted service does.
const OpensBefore = 10 * time.Minute

// Open opens a planned meeting's room, as the service does at its time:
// scheduled becomes waiting.
func (s *Service) Open(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.meetings[id]; ok && m.Status == meet.StatusScheduled {
		m.Status = meet.StatusWaiting
	}
}

// Joined is someone CoDNA asked to let into a call.
type Joined struct {
	Meeting string
	Person  meet.Person
	URL     string
}

// Track is one person's audio, for SetRecording and Cut.
type Track struct {
	Speaker     string
	Offset      float64
	ContentType string
	Body        []byte
	// Part is the part it was recorded in; 0 says nothing of parts.
	Part int
}

type meeting struct {
	meet.Meeting
	start Started
	files map[string]file
	// pending is the recording a meeting gets when it is ended, with ReadyOnEnd.
	pending *meet.Recording
}

type file struct {
	contentType string
	body        []byte
}

func New() *Service {
	return &Service{Token: "meet-test-token", meetings: map[string]*meeting{}, byKey: map[string]string{}}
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

// URL is where the fake is served.
func (s *Service) URL() string { return s.server.URL }

// Meetings is every meeting started, in order.
func (s *Service) Meetings() []Started {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Started, 0, len(s.order))
	for _, id := range s.order {
		if m, ok := s.meetings[id]; ok {
			out = append(out, m.start)
		}
	}
	return out
}

// Status is how a meeting stands; empty for one the fake does not have.
func (s *Service) Status(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.meetings[id]; ok {
		return m.Status
	}
	return ""
}

// Live puts people in the call.
func (s *Service) Live(id string, people ...meet.Participant) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.meetings[id]
	if !ok {
		return
	}
	now := time.Now().UTC()
	if m.StartedAt == nil {
		m.StartedAt = &now
	}
	for _, p := range people {
		if p.JoinedAt == nil {
			p.JoinedAt = &now
		}
		m.Participants = append(m.Participants, p)
	}
	m.Status = meet.StatusLive
}

// SetRecording is what the meeting recorded, given once it is ready (or ended
// from the workspace, with ReadyOnEnd). A nil mix records nothing.
func (s *Service) SetRecording(id string, mix []byte, mixType string, tracks ...Track) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.meetings[id]
	if !ok {
		return
	}
	if mix == nil {
		m.pending = nil
		return
	}
	ext := extension(mixType)
	m.files["files/mix"+ext] = file{mixType, mix}
	rec := &meet.Recording{Mix: &meet.File{Path: "files/mix" + ext, ContentType: mixType, Bytes: int64(len(mix)), Duration: 60}}
	for i, t := range tracks {
		path := fmt.Sprintf("files/t%d%s", i+1, extension(t.ContentType))
		m.files[path] = file{t.ContentType, t.Body}
		rec.Tracks = append(rec.Tracks, meet.Track{
			File:    meet.File{Path: path, ContentType: t.ContentType, Bytes: int64(len(t.Body)), Duration: 30},
			Speaker: t.Speaker, Offset: t.Offset, Part: t.Part,
		})
	}
	m.pending = rec
}

// Cut makes part n of a meeting ready with these tracks, ending where until
// says: what a service that cut the recording there hands over. A part
// asked for and not yet cut is cutting until then.
func (s *Service) Cut(id string, n int, until float64, tracks ...Track) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.meetings[id]
	if !ok {
		return
	}
	p := s.part(m, n)
	p.Status, p.Until, p.Tracks = meet.PartReady, until, nil
	for i, t := range tracks {
		path := fmt.Sprintf("files/p%d-t%d%s", n, i+1, extension(t.ContentType))
		m.files[path] = file{t.ContentType, t.Body}
		p.Tracks = append(p.Tracks, meet.Track{
			File:    meet.File{Path: path, ContentType: t.ContentType, Bytes: int64(len(t.Body)), Duration: 30},
			Speaker: t.Speaker, Offset: t.Offset, Part: n,
		})
	}
}

// part is part n of a meeting, made cutting if it was not asked for yet.
func (s *Service) part(m *meeting, n int) *meet.Part {
	for i := range m.Parts {
		if m.Parts[i].N == n {
			return &m.Parts[i]
		}
	}
	now := time.Now().UTC()
	m.Parts = append(m.Parts, meet.Part{N: n, Status: meet.PartCutting, AskedAt: &now})
	return &m.Parts[len(m.Parts)-1]
}

// Asked is every meeting CoDNA asked for a part of, as meeting/asker.
func (s *Service) Asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.asked...)
}

// Ready ends a meeting with what SetRecording gave it.
func (s *Service) Ready(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.meetings[id]; ok {
		s.ready(m)
	}
}

func (s *Service) ready(m *meeting) {
	now := time.Now().UTC()
	if m.StartedAt == nil {
		m.StartedAt = &now
	}
	m.EndedAt = &now
	for i := range m.Participants {
		if m.Participants[i].LeftAt == nil {
			m.Participants[i].LeftAt = &now
		}
	}
	m.Duration = now.Sub(*m.StartedAt).Seconds()
	m.Status, m.Recording = meet.StatusReady, m.pending
}

// Fail ends a meeting as failed.
func (s *Service) Fail(id, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.meetings[id]; ok {
		m.Status, m.Error = meet.StatusFailed, reason
	}
}

// Forget drops a meeting, as a service that lost it would.
func (s *Service) Forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.meetings, id)
}

// Joins is everyone CoDNA asked to let in.
func (s *Service) Joins() []Joined {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Joined(nil), s.joins...)
}

// Ended is the meetings CoDNA ended for everyone.
func (s *Service) Ended() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ended...)
}

// Released is the meetings CoDNA let go of.
func (s *Service) Released() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.released...)
}

// Fetched is every file CoDNA fetched, as meeting/path.
func (s *Service) Fetched() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.fetched...)
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Unavailable > 0 {
		s.Unavailable--
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "busy"})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+s.Token {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unknown token"})
		return
	}
	path := r.URL.Path
	if r.Method == http.MethodPost && path == "/v1/meetings" {
		s.start(w, r)
		return
	}
	rest, ok := strings.CutPrefix(path, "/v1/meetings/")
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	id, sub, _ := strings.Cut(rest, "/")
	m, ok := s.meetings[id]
	if r.Method == http.MethodDelete && sub == "" {
		s.released = append(s.released, id)
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(s.meetings, id)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such meeting"})
		return
	}
	switch {
	case r.Method == http.MethodGet && sub == "":
		writeJSON(w, http.StatusOK, m.Meeting)
	case r.Method == http.MethodPatch && sub == "":
		var req struct {
			StartsAt *time.Time `json:"starts_at"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.StartsAt == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "starts_at is the meeting's new time"})
			return
		}
		if m.Status != meet.StatusScheduled {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "this meeting's call has opened already"})
			return
		}
		starts, opens := req.StartsAt.UTC().Truncate(time.Second), req.StartsAt.UTC().Truncate(time.Second).Add(-OpensBefore)
		m.StartsAt, m.OpensAt = &starts, &opens
		if !opens.After(time.Now()) {
			m.Status = meet.StatusWaiting
		}
		writeJSON(w, http.StatusOK, m.Meeting)
	case r.Method == http.MethodPost && sub == "join":
		var req struct {
			Person meet.Person `json:"person"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Person.Name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a person to let in, with a name"})
			return
		}
		if m.Status == meet.StatusEnded || m.Status == meet.StatusReady || m.Status == meet.StatusFailed {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "this meeting has ended"})
			return
		}
		if m.Status == meet.StatusScheduled {
			writeJSON(w, http.StatusTooEarly, map[string]any{"error": "this meeting has not opened yet", "opens_at": m.OpensAt})
			return
		}
		ticket := fmt.Sprintf("%s/j/ticket-%d", s.base(r), len(s.joins)+1)
		s.joins = append(s.joins, Joined{Meeting: id, Person: req.Person, URL: ticket})
		exp := time.Now().Add(10 * time.Minute).UTC()
		writeJSON(w, http.StatusOK, meet.Ticket{URL: ticket, ExpiresAt: &exp})
	case r.Method == http.MethodPost && sub == "parts":
		var req struct {
			Person meet.Person `json:"person"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if m.Status != meet.StatusLive {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "nothing is being recorded in this meeting"})
			return
		}
		s.asked = append(s.asked, id+"/"+req.Person.Name)
		var p *meet.Part
		if len(m.Parts) > 0 && m.Parts[len(m.Parts)-1].Status == meet.PartCutting {
			p = &m.Parts[len(m.Parts)-1]
		} else {
			p = s.part(m, len(m.Parts)+1)
			p.AskedBy = req.Person.Name
		}
		writeJSON(w, http.StatusAccepted, p)
	case r.Method == http.MethodPost && sub == "end":
		s.ended = append(s.ended, id)
		if m.Status != meet.StatusReady && m.Status != meet.StatusFailed {
			if s.ReadyOnEnd {
				s.ready(m)
			} else {
				m.Status = meet.StatusEnded
			}
		}
		w.WriteHeader(http.StatusAccepted)
	case r.Method == http.MethodGet && strings.HasPrefix(sub, "files/"):
		f, ok := m.files[sub]
		if !ok || (m.Status != meet.StatusReady && !strings.HasPrefix(sub, "files/p")) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such file"})
			return
		}
		s.fetched = append(s.fetched, id+"/"+sub)
		w.Header().Set("Content-Type", f.contentType)
		w.Header().Set("Content-Length", fmt.Sprint(len(f.body)))
		_, _ = w.Write(f.body)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

func (s *Service) start(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title     string      `json:"title"`
		Workspace string      `json:"workspace"`
		Host      meet.Person `json:"host"`
		Notice    string      `json:"notice"`
		Guests    bool        `json:"guests"`
		PageURL   string      `json:"page_url"`
		StartsAt  *time.Time  `json:"starts_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Host.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a meeting needs a host with a name"})
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if id, ok := s.byKey[key]; ok && key != "" {
		if m, ok := s.meetings[id]; ok {
			writeJSON(w, http.StatusCreated, m.Meeting)
			return
		}
	}
	id := fmt.Sprintf("m-%d", len(s.order)+1)
	now := time.Now().UTC()
	m := &meeting{
		Meeting: meet.Meeting{ID: id, Title: req.Title, Status: meet.StatusWaiting, CreatedAt: &now},
		start: Started{ID: id, Key: key, Title: req.Title, Workspace: req.Workspace, Notice: req.Notice,
			Host: req.Host, Guests: req.Guests, PageURL: req.PageURL, StartsAt: req.StartsAt},
		files: map[string]file{},
	}
	if req.StartsAt != nil {
		starts, opens := req.StartsAt.UTC(), req.StartsAt.UTC().Add(-OpensBefore)
		m.StartsAt, m.OpensAt = &starts, &opens
		if opens.After(now) {
			m.Status = meet.StatusScheduled
		}
	}
	if req.Guests {
		m.GuestURL = fmt.Sprintf("%s/j/guest-%s", s.base(r), id)
	}
	s.meetings[id] = m
	s.order = append(s.order, id)
	if key != "" {
		s.byKey[key] = id
	}
	writeJSON(w, http.StatusCreated, m.Meeting)
}

func (s *Service) base(r *http.Request) string {
	return "http://" + r.Host
}

func extension(contentType string) string {
	switch {
	case strings.Contains(contentType, "ogg"):
		return ".ogg"
	case strings.Contains(contentType, "wav"):
		return ".wav"
	case strings.Contains(contentType, "webm"):
		return ".webm"
	}
	return ".bin"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
