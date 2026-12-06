// Package speech reads pages and chat answers aloud (docs/adr/0054,
// docs/speech.md).
//
// CoDNA makes no voice itself. It turns a page into words, splits them into
// pieces, and asks the transcription service for each piece's audio, which
// it keeps: a page is read out once per version and voice, however many
// people listen. Audio nobody played for 30 days is deleted.
package speech

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// Kept is how long audio nobody played is kept.
const Kept = 30 * 24 * time.Hour

// Voice is the service that reads aloud: a *transcribe.Client.
type Voice interface {
	Policy(ctx context.Context) (transcribe.Policy, error)
	Speak(ctx context.Context, text, language string) (transcribe.Speech, error)
}

// Refusal is why something cannot be read aloud now, in words for the
// person listening, with the HTTP status to answer.
type Refusal struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
	err        error
}

func (r *Refusal) Error() string {
	if r.err != nil {
		return r.Message + ": " + r.err.Error()
	}
	return r.Message
}

func (r *Refusal) Unwrap() error { return r.err }

// Off is the refusal when the service does not read aloud for this instance.
var Off = &Refusal{Status: http.StatusNotFound, Code: "speech_off", Message: "Read aloud is off for this workspace."}

// Service reads aloud through a Voice and keeps what it said.
type Service struct {
	store *store.Store
	blobs storage.Store
	voice Voice
	log   *slog.Logger

	// mu guards the policy as last read, and is held while it is asked for.
	mu        sync.Mutex
	policy    *transcribe.Policy
	at, tried time.Time

	flightMu sync.Mutex
	flights  map[string]*flight
}

type flight struct {
	done  chan struct{}
	audio []byte
	ct    string
	err   error
}

// Option configures a Service.
type Option func(*Service)

// WithLogger sets where the service logs.
func WithLogger(l *slog.Logger) Option { return func(s *Service) { s.log = l } }

// New is a service that reads aloud through voice and keeps its audio in
// blobs.
func New(st *store.Store, blobs storage.Store, voice Voice, opts ...Option) *Service {
	s := &Service{store: st, blobs: blobs, voice: voice, log: slog.Default(), flights: map[string]*flight{}}
	for _, o := range opts {
		o(s)
	}
	return s
}

const policyFresh = time.Minute

// readPolicy is the service's policy as last read, asking again once it is
// a minute old, and not more than every 15 seconds while the service does
// not answer. wait bounds how long it waits for an answer.
func (s *Service) readPolicy(ctx context.Context, wait time.Duration) *transcribe.Policy {
	s.mu.Lock()
	defer s.mu.Unlock()
	fresh := s.policy != nil && time.Since(s.at) <= policyFresh
	if !fresh && time.Since(s.tried) > 15*time.Second {
		s.tried = time.Now()
		ctx, cancel := context.WithTimeout(ctx, wait)
		p, err := s.voice.Policy(ctx)
		cancel()
		if err != nil {
			s.log.Warn("could not read the speech policy", "error", err)
		} else {
			s.policy, s.at = &p, time.Now()
		}
	}
	return s.policy
}

// forget drops the policy, so the next question asks the service again.
func (s *Service) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policy, s.at, s.tried = nil, time.Time{}, time.Time{}
}

// On says whether pages can be read aloud now, as far as is known. It waits
// at most two seconds for the service, so a slow one does not hold up
// whoever asks.
func (s *Service) On(ctx context.Context) bool {
	if s == nil {
		return false
	}
	p := s.readPolicy(ctx, 2*time.Second)
	return p != nil && p.Speech
}

// current is the policy, when the service reads aloud now.
func (s *Service) current(ctx context.Context) (transcribe.Policy, error) {
	p := s.readPolicy(ctx, 5*time.Second)
	if p == nil {
		return transcribe.Policy{}, &Refusal{Status: http.StatusServiceUnavailable, Code: "speech_unavailable",
			Message: "The voice could not be reached; try again in a minute."}
	}
	if !p.Speech {
		return transcribe.Policy{}, Off
	}
	return *p, nil
}

// Reading is a text laid out for reading aloud.
type Reading struct {
	Pieces     []string
	Characters int
	Language   string
}

// Read lays text out in pieces under the service's limit.
func (s *Service) Read(ctx context.Context, text string) (Reading, error) {
	p, err := s.current(ctx)
	if err != nil {
		return Reading{}, err
	}
	return Reading{
		Pieces:     Pieces(text, p.SpeechMax()),
		Characters: utf8.RuneCountInString(text),
		Language:   Language(text),
	}, nil
}

// Audio is one piece read aloud.
type Audio struct {
	// Key names the audio by what it says and who said it.
	Key         string
	ContentType string
	Size        int64
	Made        time.Time
	Body        io.ReadCloser
}

// Key is the audio's name: the engine, voice, language and words that make
// it, so a new voice is never mixed with an old one.
func Key(engine, voice, language, text string) string {
	sum := sha256.Sum256([]byte(engine + "|" + voice + "|" + language + "|" + text))
	return hex.EncodeToString(sum[:])
}

// Audio is a piece read aloud: kept from before when it was, asked of the
// service and kept when it was not. Two people asking for the same piece at
// once ask the service once.
func (s *Service) Audio(ctx context.Context, text, language string) (Audio, error) {
	p, err := s.current(ctx)
	if err != nil {
		return Audio{}, err
	}
	key := Key(p.SpeechEngine, p.SpeechVoice, language, text)
	if a, err := s.kept(ctx, key); err == nil {
		return a, nil
	} else if !errors.Is(err, pgx.ErrNoRows) && !errors.Is(err, storage.ErrNotFound) {
		return Audio{}, err
	}

	s.flightMu.Lock()
	f, ok := s.flights[key]
	if !ok {
		// A flight that finished since the look above has kept its audio.
		if a, err := s.kept(ctx, key); err == nil {
			s.flightMu.Unlock()
			return a, nil
		}
		f = &flight{done: make(chan struct{})}
		s.flights[key] = f
		// Asked apart from the request, so a listener who goes away before
		// the voice answers still leaves the audio kept for the next.
		go s.make(context.WithoutCancel(ctx), f, key, p, text, language)
	}
	s.flightMu.Unlock()

	select {
	case <-f.done:
	case <-ctx.Done():
		return Audio{}, ctx.Err()
	}
	if f.err != nil {
		return Audio{}, f.err
	}
	return Audio{Key: key, ContentType: f.ct, Size: int64(len(f.audio)), Made: time.Now(),
		Body: readSeekNopCloser{bytes.NewReader(f.audio)}}, nil
}

// kept is audio kept from before, marked as played.
func (s *Service) kept(ctx context.Context, key string) (Audio, error) {
	row, err := s.store.GetSpeechAudio(ctx, key)
	if err != nil {
		return Audio{}, err
	}
	body, err := s.blobs.Get(ctx, row.StorageKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			s.log.Warn("kept speech audio is missing its bytes; asking again", "key", key)
			if derr := s.store.DeleteSpeechAudio(ctx, key); derr != nil {
				return Audio{}, derr
			}
		}
		return Audio{}, err
	}
	if err := s.store.TouchSpeechAudio(ctx, key); err != nil {
		s.log.Warn("could not mark speech audio played", "error", err)
	}
	return Audio{Key: key, ContentType: row.ContentType, Size: row.Bytes, Made: row.CreatedAt, Body: body}, nil
}

// make asks the service for a piece's audio and keeps it.
func (s *Service) make(ctx context.Context, f *flight, key string, p transcribe.Policy, text, language string) {
	defer func() {
		s.flightMu.Lock()
		delete(s.flights, key)
		s.flightMu.Unlock()
		close(f.done)
	}()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	said, err := s.voice.Speak(ctx, text, language)
	if err != nil {
		f.err = s.refusal(err)
		return
	}
	f.audio, f.ct = said.Audio, said.ContentType
	if err := s.keep(ctx, key, p, said, text, language); err != nil {
		// The listener still hears it; the next one asks again.
		s.log.Warn("could not keep speech audio", "error", err)
	}
}

// keep stores the audio and records it under its key. When someone else
// kept the same piece first, theirs stands and these bytes go.
func (s *Service) keep(ctx context.Context, key string, p transcribe.Policy, said transcribe.Speech, text, language string) error {
	stored, err := s.blobs.PutIn(ctx, storage.AreaSpeech, key[:16]+".mp3", bytes.NewReader(said.Audio))
	if err != nil {
		return err
	}
	engine, voice := said.Engine, said.Voice
	if engine == "" {
		engine = p.SpeechEngine
	}
	if voice == "" {
		voice = p.SpeechVoice
	}
	got, err := s.store.PutSpeechAudio(ctx, sqlcgen.PutSpeechAudioParams{
		Key: key, StorageKey: stored, ContentType: said.ContentType, Bytes: int64(len(said.Audio)),
		Characters: int32(utf8.RuneCountInString(text)), Engine: engine, Voice: voice, Language: language,
	})
	if err != nil || got != stored {
		_ = s.blobs.Delete(ctx, stored)
	}
	return err
}

// refusal turns the service's answer into words for the listener.
func (s *Service) refusal(err error) error {
	var e *transcribe.Error
	if !errors.As(err, &e) {
		return fmt.Errorf("read aloud: %w", err)
	}
	switch {
	case e.Status == http.StatusConflict:
		s.forget()
		return &Refusal{Status: Off.Status, Code: Off.Code, Message: Off.Message, err: err}
	case e.Status == 0 || e.Status == http.StatusTooManyRequests || e.Status == http.StatusServiceUnavailable ||
		e.Status == http.StatusRequestTimeout || e.Status == http.StatusGatewayTimeout:
		return &Refusal{Status: http.StatusServiceUnavailable, Code: "speech_busy",
			Message: "The voice is busy or not ready; try again in a minute.", RetryAfter: e.RetryAfter, err: err}
	case e.Status == http.StatusUnauthorized:
		return &Refusal{Status: http.StatusBadGateway, Code: "speech_refused",
			Message: "The speech service did not accept this workspace's token.", err: err}
	}
	words := strings.TrimSpace(e.Message)
	if words == "" {
		words = "The voice could not read this aloud."
	}
	return &Refusal{Status: http.StatusBadGateway, Code: "speech_refused", Message: words, err: err}
}

type readSeekNopCloser struct{ *bytes.Reader }

func (readSeekNopCloser) Close() error { return nil }
