// Package meet speaks to a meetings service: the contract in docs/meetings.md,
// version 1.
//
// CoDNA holds no calls itself. A meetings service runs them, on whatever media
// server it likes, records each person's audio on its own track, and hands the
// recording back once the call is over. CoDNA files it in raw and has it
// transcribed (internal/recording, docs/adr/0018).
package meet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Meeting statuses, as the service reports them.
const (
	// StatusScheduled: planned for a time, its room not open yet.
	StatusScheduled = "scheduled"
	// StatusWaiting: nobody has joined yet.
	StatusWaiting = "waiting"
	// StatusLive: someone is in the call.
	StatusLive = "live"
	// StatusEnded: the call is over and the recording is being put together.
	StatusEnded = "ended"
	// StatusReady: the recording can be fetched.
	StatusReady  = "ready"
	StatusFailed = "failed"
)

// Person is someone in the workspace: the core's id for them and their name.
type Person struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
}

// Meeting is a meeting as the service describes it.
type Meeting struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status"`
	// GuestURL is the link anyone can open to join, typing their own name.
	GuestURL     string        `json:"guest_url,omitempty"`
	CreatedAt    *time.Time    `json:"created_at,omitempty"`
	StartedAt    *time.Time    `json:"started_at,omitempty"`
	EndedAt      *time.Time    `json:"ended_at,omitempty"`
	Duration     float64       `json:"duration,omitempty"`
	Participants []Participant `json:"participants,omitempty"`
	// Parts are the parts someone asked for while the call was on, cut so far:
	// what had been said by then, to transcribe before the meeting ends.
	Parts []Part `json:"parts,omitempty"`
	// Recording is set once the meeting is ready, and null when it recorded
	// nothing.
	Recording *Recording `json:"recording,omitempty"`
	// Error is why it failed, in words for the person who started it.
	Error string `json:"error,omitempty"`
	// StartsAt is the time a planned meeting is for, and OpensAt when its room
	// opens, shortly before; nil for a meeting started at once.
	StartsAt *time.Time `json:"starts_at,omitempty"`
	OpensAt  *time.Time `json:"opens_at,omitempty"`
}

// Participant is someone who was in the call.
type Participant struct {
	// ID is the core's id for a member of the workspace; empty for a guest.
	ID       string     `json:"id,omitempty"`
	Name     string     `json:"name"`
	Guest    bool       `json:"guest"`
	JoinedAt *time.Time `json:"joined_at,omitempty"`
	LeftAt   *time.Time `json:"left_at,omitempty"`
}

// Part statuses, as the service reports them.
const (
	// PartCutting: the part has ended, and its tracks are being written.
	PartCutting = "cutting"
	// PartReady: its tracks can be fetched.
	PartReady  = "ready"
	PartFailed = "failed"
)

// Part is what was said in a meeting up to a moment someone chose, after the
// part before it: cut while the call goes on, so it can be transcribed then.
type Part struct {
	// N counts the parts from 1.
	N      int    `json:"n"`
	Status string `json:"status"`
	// AskedBy is the name of whoever asked for it.
	AskedBy string     `json:"asked_by,omitempty"`
	AskedAt *time.Time `json:"asked_at,omitempty"`
	// Until is where it ends, in seconds on the meeting's clock.
	Until  float64 `json:"until,omitempty"`
	Error  string  `json:"error,omitempty"`
	Tracks []Track `json:"tracks,omitempty"`
}

// Recording is what a ready meeting recorded: everyone together, for playing
// back, and each person on their own, for transcribing.
type Recording struct {
	Mix    *File   `json:"mix"`
	Tracks []Track `json:"tracks"`
}

// File is one file of a recording. Path is relative to the meeting:
// files/mix.ogg is fetched from /v1/meetings/{id}/files/mix.ogg.
type File struct {
	Path        string  `json:"path"`
	ContentType string  `json:"content_type"`
	Bytes       int64   `json:"bytes"`
	Duration    float64 `json:"duration,omitempty"`
}

// Track is one person's audio for one stretch of the call.
type Track struct {
	File
	// Speaker is the name to transcribe the track under.
	Speaker string `json:"speaker"`
	// Offset is where the track starts, in seconds from the start of the mix.
	Offset float64 `json:"offset"`
	// Part is the part it was recorded in, counting from 1; 0 from a service
	// that does not cut meetings into parts.
	Part int `json:"part,omitempty"`
}

// Ticket is a one-time link that opens the call under someone's name.
type Ticket struct {
	URL       string     `json:"url"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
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
		return fmt.Sprintf("meetings service unreachable: %v", e.err)
	case e.Message != "":
		return fmt.Sprintf("meetings service answered %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("meetings service answered %d", e.Status)
}

func (e *Error) Unwrap() error { return e.err }

// Temporary says whether trying again later may work: the service is down,
// busy, or could not be reached.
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

// Client is a meetings service.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

// New is a client for the service at base, which carries no /v1.
func New(base, token string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("meetings service URL %q is not an http(s) URL", base)
	}
	if hc == nil {
		// No overall timeout: fetching a recording of hours takes a while. The
		// caller's context bounds every call instead.
		hc = &http.Client{}
	}
	return &Client{base: u, token: token, http: hc}, nil
}

// Start asks for a meeting. Key is CoDNA's id for it: the same key answers the
// same meeting, so a start that was not heard back from can simply be sent again.
type Start struct {
	Key       string
	Title     string
	Workspace string
	Host      Person
	// Notice is words everyone joining is shown, beside the service's own.
	Notice string
	Guests bool
	// PageURL is the meeting's page in CoDNA, where members invite people
	// from the workspace; the service may link to it from the call.
	PageURL string
	// StartsAt plans the meeting for a time instead of starting it now.
	StartsAt *time.Time
}

func (c *Client) Start(ctx context.Context, s Start) (Meeting, error) {
	req := map[string]any{
		"title": s.Title, "workspace": s.Workspace, "host": s.Host,
		"notice": s.Notice, "guests": s.Guests,
	}
	if s.PageURL != "" {
		req["page_url"] = s.PageURL
	}
	if s.StartsAt != nil {
		req["starts_at"] = s.StartsAt.UTC().Format(time.RFC3339)
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Meeting{}, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("Idempotency-Key", s.Key)
	var m Meeting
	err = c.do(ctx, http.MethodPost, "/v1/meetings", h, bytes.NewReader(body), &m, http.StatusCreated, http.StatusOK)
	if err == nil && m.ID == "" {
		return Meeting{}, &Error{Status: http.StatusBadGateway, Message: "the service started a meeting without naming it"}
	}
	return m, err
}

// Join is a link that opens the call for someone in the workspace, good once
// and for a few minutes. A meeting that has ended answers 409.
func (c *Client) Join(ctx context.Context, id string, p Person) (Ticket, error) {
	body, err := json.Marshal(map[string]any{"person": p})
	if err != nil {
		return Ticket{}, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	var t Ticket
	err = c.do(ctx, http.MethodPost, c.path(id, "join"), h, bytes.NewReader(body), &t, http.StatusOK)
	if err == nil && t.URL == "" {
		return Ticket{}, &Error{Status: http.StatusBadGateway, Message: "the service answered without a link to the call"}
	}
	return t, err
}

// Move gives a planned meeting another time, before its call opens, and
// answers how it stands: planned still, or open at once if its call would be
// open by then. One whose call has opened, or is over, answers 409.
func (c *Client) Move(ctx context.Context, id string, startsAt time.Time) (Meeting, error) {
	body, err := json.Marshal(map[string]any{"starts_at": startsAt.UTC().Format(time.RFC3339)})
	if err != nil {
		return Meeting{}, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	var m Meeting
	err = c.do(ctx, http.MethodPatch, c.path(id, ""), h, bytes.NewReader(body), &m, http.StatusOK)
	return m, err
}

// Get asks how a meeting stands.
func (c *Client) Get(ctx context.Context, id string) (Meeting, error) {
	var m Meeting
	err := c.do(ctx, http.MethodGet, c.path(id, ""), nil, nil, &m, http.StatusOK)
	return m, err
}

// Download is a file of a recording, being read.
type Download struct {
	Body        io.ReadCloser
	ContentType string
	// Size is the length the service gave, or -1.
	Size int64
}

// File fetches one file of a ready meeting's recording, by the path the
// meeting gave for it. The caller closes Body.
func (c *Client) File(ctx context.Context, id, path string) (Download, error) {
	rel := strings.TrimLeft(path, "/")
	if rel == "" || strings.Contains(rel, "..") || strings.Contains(rel, "?") || strings.Contains(rel, "#") {
		return Download{}, &Error{Status: http.StatusBadGateway, Message: fmt.Sprintf("the service named a file CoDNA cannot fetch (%q)", path)}
	}
	resp, err := c.send(ctx, http.MethodGet, c.path(id, rel), nil, nil)
	if err != nil {
		return Download{}, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return Download{}, answerError(resp)
	}
	return Download{Body: resp.Body, ContentType: resp.Header.Get("Content-Type"), Size: resp.ContentLength}, nil
}

// AskPart ends the part being recorded, so that what has been said so far can
// be transcribed while the call goes on: the service answers the part, new or
// already on its way. who asked is named to the service. A meeting nobody has
// joined, or one that has ended, answers 409.
func (c *Client) AskPart(ctx context.Context, id string, who Person) (Part, error) {
	body, err := json.Marshal(map[string]any{"person": who})
	if err != nil {
		return Part{}, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	var p Part
	err = c.do(ctx, http.MethodPost, c.path(id, "parts"), h, bytes.NewReader(body), &p, http.StatusAccepted, http.StatusOK)
	if err == nil && p.N < 1 {
		return Part{}, &Error{Status: http.StatusBadGateway, Message: "the service cut the meeting without naming the part"}
	}
	return p, err
}

// End ends the call for everyone in it.
func (c *Client) End(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, c.path(id, "end"), nil, nil, nil, http.StatusAccepted, http.StatusOK, http.StatusNoContent)
}

// Release lets go of a meeting: the service deletes its recording. One it no
// longer has is let go of already.
func (c *Client) Release(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodDelete, c.path(id, ""), nil, nil, nil, http.StatusNoContent, http.StatusOK)
	if IsStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// path is a meeting's path, with rest (already a path of its own) after it.
func (c *Client) path(id, rest string) string {
	p := "/v1/meetings/" + url.PathEscape(id)
	if rest != "" {
		segs := strings.Split(rest, "/")
		for i, s := range segs {
			segs[i] = url.PathEscape(s)
		}
		p += "/" + strings.Join(segs, "/")
	}
	return p
}

func (c *Client) send(ctx context.Context, method, path string, h http.Header, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, body)
	if err != nil {
		return nil, err
	}
	for k, v := range h {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{err: err}
	}
	return resp, nil
}

func (c *Client) do(ctx context.Context, method, path string, h http.Header, body io.Reader, out any, ok ...int) error {
	resp, err := c.send(ctx, method, path, h, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	for _, code := range ok {
		if resp.StatusCode != code {
			continue
		}
		// A meeting's description is a few kilobytes; 8 MiB is far beyond one.
		data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return &Error{err: err}
		}
		if out == nil || len(data) == 0 {
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return &Error{Status: http.StatusBadGateway, Message: "the service's answer was not the JSON the contract describes", err: err}
		}
		return nil
	}
	return answerError(resp)
}

func answerError(resp *http.Response) error {
	e := &Error{Status: resp.StatusCode}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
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
