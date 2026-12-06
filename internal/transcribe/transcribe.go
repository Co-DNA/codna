// Package transcribe speaks to a transcription service: the contract in
// docs/transcription.md, version 1.
//
// CoDNA transcribes nothing itself. It sends a recording to the service at
// CODNA_TRANSCRIBE_URL and writes a raw page from the answer, as it writes one
// from a PDF's text (docs/adr/0010, docs/adr/0017). Which engine the service
// runs, and what it keeps, is the service's to say and the core's to show.
package transcribe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Job statuses, as the service reports them.
const (
	StatusQueued  = "queued"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
)

// Policy is what the service says it does with recordings, read before
// someone records.
type Policy struct {
	// Retained is whether the service keeps a copy of what it is sent.
	Retained bool `json:"retained"`
	// Notice is words for the people being recorded.
	Notice string `json:"notice"`
	// Tracks is whether the service takes a recording made of several tracks,
	// one per person, and names the speakers after them (SubmitTracks).
	Tracks bool `json:"tracks,omitempty"`

	// Speech is whether the service reads text aloud for this instance now
	// (docs/speech.md). Absent or false, nothing is read aloud.
	Speech bool `json:"speech,omitempty"`
	// SpeechEngine and SpeechVoice name what speaks. Audio is kept keyed by
	// them, so a new voice is never mixed with an old one.
	SpeechEngine string `json:"speech_engine,omitempty"`
	SpeechVoice  string `json:"speech_voice,omitempty"`
	// SpeechMaxCharacters is the longest text one Speak may carry, in
	// characters; zero means the contract's default (DefaultSpeechMax).
	SpeechMaxCharacters int `json:"speech_max_characters,omitempty"`
}

// DefaultSpeechMax is the longest text one Speak carries when the policy
// does not say.
const DefaultSpeechMax = 3000

// SpeechMax is the longest text one Speak may carry under this policy.
func (p Policy) SpeechMax() int {
	if p.SpeechMaxCharacters > 0 {
		return p.SpeechMaxCharacters
	}
	return DefaultSpeechMax
}

// Job is a transcription as the service reports it.
type Job struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// Progress is 0 to 1, when the service says.
	Progress *float64 `json:"progress,omitempty"`
	// Error is why it failed, in words for the person who uploaded it.
	Error  string  `json:"error,omitempty"`
	Result *Result `json:"result,omitempty"`
}

// Result is a finished transcript.
type Result struct {
	// Language is a BCP 47 tag: ka, en, en-GB.
	Language string `json:"language"`
	// Duration is the recording's length in seconds.
	Duration float64 `json:"duration"`
	Engine   string  `json:"engine"`
	// Speakers is every label Segments use, in the order each first speaks.
	Speakers []string  `json:"speakers"`
	Segments []Segment `json:"segments"`
	// Retained is whether a copy of this recording was kept.
	Retained bool   `json:"retained"`
	Notice   string `json:"notice,omitempty"`
	// Voiceprints is what the speakers sound like, from a service that makes
	// voiceprints: what lets a voice someone named be named again in a later
	// recording (docs/adr/0067). Most services give none.
	Voiceprints *Voiceprints `json:"voiceprints,omitempty"`
}

// Voiceprints is a voiceprint of each speaker a service could make one of.
type Voiceprints struct {
	// Model names what made them: voiceprints of two models do not compare.
	Model string `json:"model"`
	// Threshold is how close two of the model's voiceprints lie, at least,
	// when they are one person's: the cosine between them. Margin is how much
	// closer the nearest known person has to be than the next.
	Threshold float64      `json:"threshold"`
	Margin    float64      `json:"margin"`
	Prints    []Voiceprint `json:"prints"`
}

// Voiceprint is one speaker's. Speaker is one of the result's speakers;
// Print is the numbers, float32, little-endian, in base64; Seconds is how
// much of their speech it was made from.
type Voiceprint struct {
	Speaker string  `json:"speaker"`
	Print   string  `json:"print"`
	Seconds float64 `json:"seconds"`
}

// Segment is one stretch of speech. Times are seconds from the start.
type Segment struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Speaker string  `json:"speaker"`
	Text    string  `json:"text"`
}

// Error is an answer from the service that was not a success.
type Error struct {
	// Status is the HTTP status, or 0 when no answer came at all.
	Status int
	// Message is the service's error, in words for people; empty when it gave none.
	Message string
	// RetryAfter is how long the service asked to be left alone, if it did.
	RetryAfter time.Duration
	err        error
}

func (e *Error) Error() string {
	switch {
	case e.Status == 0:
		return fmt.Sprintf("transcription service unreachable: %v", e.err)
	case e.Message != "":
		return fmt.Sprintf("transcription service answered %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("transcription service answered %d", e.Status)
}

func (e *Error) Unwrap() error { return e.err }

// Temporary says whether trying again later may work: the service is down,
// busy, or could not be reached. Everything else is the service's answer about
// this recording, and asking again gets the same one.
func (e *Error) Temporary() bool {
	return e.Status == 0 || e.Status == http.StatusTooManyRequests ||
		e.Status == http.StatusRequestTimeout || e.Status >= 500
}

// IsTemporary reports whether err is a failure worth trying again.
func IsTemporary(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Temporary()
}

// IsStatus reports whether err is the service answering with status.
func IsStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}

// Client is a transcription service.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

// New is a client for the service at base, which carries no /v1: the paths
// are appended to it.
func New(base, token string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("transcription service URL %q is not an http(s) URL", base)
	}
	if hc == nil {
		// No overall timeout: a submission streams a recording of gigabytes.
		// The caller's context bounds every call instead.
		hc = &http.Client{}
	}
	return &Client{base: u, token: token, http: hc}, nil
}

// Policy reads what the service does with recordings.
func (c *Client) Policy(ctx context.Context) (Policy, error) {
	var p Policy
	err := c.do(ctx, http.MethodGet, "/v1/policy", nil, nil, http.StatusOK, &p)
	return p, err
}

// Submission is one recording handed over.
type Submission struct {
	// Key is the idempotency key: the same key answers the same job.
	Key      string
	Filename string
	MIMEType string
	Size     int64
	Body     io.Reader
}

// Submit sends a recording and returns the service's job.
func (c *Client) Submit(ctx context.Context, s Submission) (Job, error) {
	q := url.Values{}
	if s.Filename != "" {
		q.Set("filename", s.Filename)
	}
	path := "/v1/jobs"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	h := http.Header{}
	h.Set("Content-Type", s.MIMEType)
	h.Set("Idempotency-Key", s.Key)
	var j Job
	err := c.doSized(ctx, http.MethodPost, path, h, s.Body, s.Size, &j, http.StatusAccepted, http.StatusOK, http.StatusCreated)
	if err == nil && j.ID == "" {
		return Job{}, &Error{Status: http.StatusBadGateway, Message: "the service accepted the recording without naming a job"}
	}
	return j, err
}

// MaxTracks is the most tracks one job may hold.
const MaxTracks = 50

// Track is one person's audio in a recording made of several.
type Track struct {
	// Speaker is the name the track's words carry in the transcript.
	Speaker string
	// Offset is where the track starts, in seconds on the meeting's clock.
	Offset   float64
	Filename string
	MIMEType string
	Size     int64
	Body     io.Reader
}

// TrackSubmission is a recording made of several tracks, handed over as one
// job: a meeting with each person on their own.
type TrackSubmission struct {
	Key      string
	Filename string
	Tracks   []Track
}

// SubmitTracks sends a recording made of several tracks as one multipart
// form: the list of tracks first, then each track's bytes, streamed with the
// form's exact length given. Only a service whose policy says Tracks takes it.
func (c *Client) SubmitTracks(ctx context.Context, s TrackSubmission) (Job, error) {
	if len(s.Tracks) == 0 || len(s.Tracks) > MaxTracks {
		return Job{}, fmt.Errorf("a job holds 1 to %d tracks, not %d", MaxTracks, len(s.Tracks))
	}
	body, size, contentType, err := trackForm(s.Tracks)
	if err != nil {
		return Job{}, err
	}
	path := "/v1/jobs"
	if s.Filename != "" {
		path += "?" + url.Values{"filename": {s.Filename}}.Encode()
	}
	h := http.Header{}
	h.Set("Content-Type", contentType)
	h.Set("Idempotency-Key", s.Key)
	var j Job
	err = c.doSized(ctx, http.MethodPost, path, h, body, size, &j, http.StatusAccepted, http.StatusOK, http.StatusCreated)
	if err == nil && j.ID == "" {
		return Job{}, &Error{Status: http.StatusBadGateway, Message: "the service accepted the recording without naming a job"}
	}
	return j, err
}

// trackForm lays out a multipart form of tracks without reading them: the
// form's own bytes are written out here, and the tracks' bodies are read
// between them as the request is sent. Its length is known before it starts.
func trackForm(tracks []Track) (io.Reader, int64, string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	type entry struct {
		Part    string  `json:"part"`
		Speaker string  `json:"speaker"`
		Offset  float64 `json:"offset"`
	}
	list := make([]entry, len(tracks))
	for i, t := range tracks {
		list[i] = entry{Part: fmt.Sprintf("t%d", i+1), Speaker: t.Speaker, Offset: t.Offset}
	}
	manifest, err := json.Marshal(list)
	if err != nil {
		return nil, 0, "", err
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="tracks"`)
	h.Set("Content-Type", "application/json")
	w, err := mw.CreatePart(h)
	if err != nil {
		return nil, 0, "", err
	}
	if _, err := w.Write(manifest); err != nil {
		return nil, 0, "", err
	}

	var parts []io.Reader
	size := int64(0)
	flush := func() {
		b := bytes.Clone(buf.Bytes())
		buf.Reset()
		parts = append(parts, bytes.NewReader(b))
		size += int64(len(b))
	}
	for i, t := range tracks {
		name := fmt.Sprintf("t%d", i+1)
		filename := t.Filename
		if filename == "" {
			filename = name
		}
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": name, "filename": filename}))
		h.Set("Content-Type", t.MIMEType)
		if _, err := mw.CreatePart(h); err != nil {
			return nil, 0, "", err
		}
		flush()
		parts = append(parts, io.LimitReader(t.Body, t.Size))
		size += t.Size
	}
	if err := mw.Close(); err != nil {
		return nil, 0, "", err
	}
	flush()
	return io.MultiReader(parts...), size, mw.FormDataContentType(), nil
}

// Speech is text read aloud: the whole audio, and what spoke it when the
// service said.
type Speech struct {
	Audio       []byte
	ContentType string
	Engine      string
	Voice       string
}

// Speak asks the service to read text aloud (docs/speech.md). language is a
// BCP 47 hint, or empty to let the service work it out. The answer is the
// whole audio at once.
func (c *Client) Speak(ctx context.Context, text, language string) (Speech, error) {
	body, err := json.Marshal(struct {
		Text     string `json:"text"`
		Language string `json:"language,omitempty"`
	}{text, language})
	if err != nil {
		return Speech{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base.String()+"/v1/speech", bytes.NewReader(body))
	if err != nil {
		return Speech{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/mpeg")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Speech{}, ctx.Err()
		}
		return Speech{}, &Error{err: err}
	}
	defer resp.Body.Close()
	// A piece is a few minutes of speech at most: a few megabytes.
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return Speech{}, &Error{err: err}
	}
	if resp.StatusCode != http.StatusOK {
		return Speech{}, answerError(resp, data)
	}
	if len(data) == 0 {
		return Speech{}, &Error{Status: http.StatusBadGateway, Message: "The voice answered with no audio."}
	}
	ct := resp.Header.Get("Content-Type")
	if mt, _, err := mime.ParseMediaType(ct); err == nil {
		ct = mt
	}
	if ct == "" || ct == "application/octet-stream" {
		ct = "audio/mpeg"
	}
	if !strings.HasPrefix(ct, "audio/") {
		return Speech{}, &Error{Status: http.StatusBadGateway, Message: "The voice answered with something other than audio."}
	}
	return Speech{
		Audio: data, ContentType: ct,
		Engine: strings.TrimSpace(resp.Header.Get("X-Speech-Engine")),
		Voice:  strings.TrimSpace(resp.Header.Get("X-Speech-Voice")),
	}, nil
}

// Job asks how a job stands.
func (c *Client) Job(ctx context.Context, id string) (Job, error) {
	var j Job
	err := c.do(ctx, http.MethodGet, "/v1/jobs/"+url.PathEscape(id), nil, nil, http.StatusOK, &j)
	return j, err
}

// Release lets go of a job: the service may drop the recording and the
// result, unless it keeps them under its policy. A job it no longer has is
// let go of already.
func (c *Client) Release(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodDelete, "/v1/jobs/"+url.PathEscape(id), nil, nil, http.StatusNoContent, nil)
	if IsStatus(err, http.StatusNotFound) || IsStatus(err, http.StatusOK) {
		return nil
	}
	return err
}

func (c *Client) do(ctx context.Context, method, path string, h http.Header, body io.Reader, ok int, out any) error {
	return c.doSized(ctx, method, path, h, body, -1, out, ok)
}

func (c *Client) doSized(ctx context.Context, method, path string, h http.Header, body io.Reader, size int64, out any, ok ...int) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, body)
	if err != nil {
		return err
	}
	for k, v := range h {
		req.Header[k] = v
	}
	if size >= 0 && body != nil {
		req.ContentLength = size
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{err: err}
	}
	defer resp.Body.Close()
	// A result is a transcript of hours at most; 64 MiB is far beyond one.
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return &Error{err: err}
	}

	for _, code := range ok {
		if resp.StatusCode == code {
			if out == nil || len(data) == 0 {
				return nil
			}
			if err := json.Unmarshal(data, out); err != nil {
				return &Error{Status: http.StatusBadGateway, Message: "the service's answer was not the JSON the contract describes", err: err}
			}
			return nil
		}
	}

	return answerError(resp, data)
}

// answerError is a service's answer that was not a success, with its words
// and how long it asked to be left alone.
func answerError(resp *http.Response, data []byte) *Error {
	e := &Error{Status: resp.StatusCode}
	var answer struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &answer) == nil {
		e.Message = strings.TrimSpace(answer.Error)
	}
	if s := resp.Header.Get("Retry-After"); s != "" {
		if secs, err := strconv.Atoi(s); err == nil && secs > 0 {
			e.RetryAfter = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(s); err == nil {
			e.RetryAfter = time.Until(t)
		}
	}
	return e
}
