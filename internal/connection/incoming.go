package connection

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Incoming connections (docs/adr/0027): another app sends to an address CoDNA
// gives, and the automations listening to it run. The address's secret part
// is the credential. It is sealed like any connection's secret, so its owner
// can be shown it again, and found by its hash.

// KindIncoming receives instead of sending.
const KindIncoming = "incoming"

// EventRequest is the event a request taken starts its runs with. Its id is
// the request's.
const EventRequest = "request.received"

// What a request may be, and how often.
const (
	// MaxRequestBytes is the most a request's body may be.
	MaxRequestBytes = 1 << 20
	// RequestsPerMinute is how many one connection takes in a minute.
	RequestsPerMinute = 60
	// RequestsKept is how long a request is kept, and a delivery id
	// remembered.
	RequestsKept = 7 * 24 * time.Hour
	// addressBytes is how random an address's secret part is: 43 characters.
	addressBytes = 32
)

// deliveryHeaders carry the id an app gives each delivery, the same on every
// retry of it, in the order they are looked for.
var deliveryHeaders = []string{"Webhook-Id", "Svix-Id", "X-Github-Delivery", "Idempotency-Key"}

// droppedHeaders never reach a script: credentials, and what the proxies in
// front of CoDNA add.
var droppedHeaders = map[string]bool{
	"authorization": true, "proxy-authorization": true, "cookie": true,
	"x-forwarded-for": true, "x-forwarded-proto": true, "x-forwarded-host": true, "x-forwarded-port": true,
	"x-real-ip": true, "forwarded": true, "via": true, "connection": true, "content-length": true,
	"accept-encoding": true,
}

// WithPublicURL is the address the instance is reached at, from which an
// incoming connection's address is made.
func WithPublicURL(u string) Option {
	return func(s *Service) { s.publicURL = strings.TrimRight(u, "/") }
}

// Request is what an app sent to an incoming connection's address.
type Request struct {
	Method      string
	ContentType string
	// Remote is where it came from, as the proxies in front of CoDNA say.
	Remote string
	Query  url.Values
	Header http.Header
	Body   []byte
	// TooLarge says the body was more than MaxRequestBytes, and Body is
	// empty.
	TooLarge bool
}

// Received is how a request was answered.
type Received struct {
	Status int
	// Reason is said to the sender, in a line.
	Reason string
	// RetryAfter is in seconds, with 429.
	RetryAfter int
	// ID is the request's, once kept.
	ID uuid.UUID
}

// ReceivedRequest is a request kept, as its connection's owner sees it.
type ReceivedRequest struct {
	ID          uuid.UUID         `json:"id"`
	At          time.Time         `json:"at"`
	Status      int               `json:"status"`
	Method      string            `json:"method"`
	ContentType string            `json:"content_type,omitempty"`
	Remote      string            `json:"remote,omitempty"`
	Query       map[string]string `json:"query"`
	Headers     map[string]string `json:"headers"`
	// Body is the JSON, or the form's fields; Text anything else.
	Body json.RawMessage `json:"body,omitempty"`
	Text string          `json:"text,omitempty"`
	// Reason is why it was refused: a signature that did not match, a body
	// too large.
	Reason string `json:"reason,omitempty"`
	// Bytes is how large it was.
	Bytes int `json:"bytes"`
	// Runs is how many automation runs it started.
	Runs int `json:"runs"`
}

/* ------------------------------------------------------------- receiving -- */

// Receive takes a request sent to an incoming connection's address: keeps it,
// and queues its runs. Whatever is wrong with the address, the answer is the
// same 404, so an address can't be probed.
func (s *Service) Receive(ctx context.Context, secret string, req Request) Received {
	notThere := Received{Status: http.StatusNotFound, Reason: "no such address"}
	if len(secret) != base64.RawURLEncoding.EncodedLen(addressBytes) {
		return notThere
	}
	sum := sha256.Sum256([]byte(secret))
	row, err := s.store.GetIncomingConnection(ctx, sum[:])
	if store.IsNotFound(err) {
		return notThere
	}
	if err != nil {
		return Received{Status: http.StatusServiceUnavailable, Reason: "try again later", RetryAfter: 60}
	}
	conn := row.Connection
	if !conn.Enabled || (conn.OwnerID != nil && (row.OwnerActive == nil || !*row.OwnerActive)) {
		return notThere
	}
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return Received{Status: http.StatusServiceUnavailable, Reason: "try again later", RetryAfter: 60}
	}
	if !caps.Connections {
		return notThere
	}
	if req.Method != http.MethodPost {
		return Received{Status: http.StatusMethodNotAllowed, Reason: "send it as a POST"}
	}
	if wait := s.limiter.take(conn.ID, s.clock()); wait > 0 {
		return Received{Status: http.StatusTooManyRequests, RetryAfter: wait,
			Reason: fmt.Sprintf("at most %d requests a minute", RequestsPerMinute)}
	}

	scheme := ""
	if conn.Signature != nil {
		scheme = *conn.Signature
	}
	kept := sqlcgen.CreateIncomingRequestParams{
		ID: domain.NewID(), ConnectionID: conn.ID, Status: http.StatusAccepted,
		Method: req.Method, ContentType: req.ContentType, Remote: req.Remote,
		Query:   jsonOf(firstValues(req.Query)),
		Headers: jsonOf(scriptHeaders(req.Header, signatureHeaders(scheme, conn.SignatureHeader)...)),
		Body:    []byte{},
	}
	refused := func(status int, reason string) Received {
		kept.Status, kept.Reason = int32(status), reason
		if err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
			_, err := q.CreateIncomingRequest(ctx, kept)
			return err
		}); err != nil {
			return Received{Status: http.StatusServiceUnavailable, Reason: "try again later", RetryAfter: 60}
		}
		return Received{Status: status, Reason: reason}
	}
	if req.TooLarge {
		return refused(http.StatusRequestEntityTooLarge, fmt.Sprintf("a request takes at most %d MB", MaxRequestBytes>>20))
	}
	if scheme != "" {
		// Checked before anything is read from the body: an unsigned one is
		// not looked at.
		secret, err := s.box.Open(conn.SignatureSealed)
		if err != nil {
			return Received{Status: http.StatusServiceUnavailable, Reason: "try again later", RetryAfter: 60}
		}
		if reason := verify(scheme, conn.SignatureHeader, string(secret), req.Header, req.Body, s.clock()); reason != "" {
			return refused(http.StatusUnauthorized, reason)
		}
	}
	switch bodyKind(req.ContentType) {
	case "json":
		if len(req.Body) > 0 && !json.Valid(req.Body) {
			return refused(http.StatusBadRequest, "its content type says JSON, and it is not")
		}
	case "form":
		if _, err := url.ParseQuery(string(req.Body)); err != nil {
			return refused(http.StatusBadRequest, "its content type says a form, and it is not one")
		}
	case "file":
		return refused(http.StatusUnsupportedMediaType, "send JSON, a form or text: files are not taken")
	default:
		if !utf8.Valid(req.Body) {
			return refused(http.StatusUnsupportedMediaType, "send JSON, a form or text")
		}
	}
	kept.Body = req.Body
	for _, h := range deliveryHeaders {
		if v := strings.TrimSpace(req.Header.Get(h)); v != "" {
			v = domain.CutText(v, 200)
			kept.DeliveryID = &v
			break
		}
	}
	if kept.DeliveryID == nil && scheme == SignatureStripe {
		// Stripe sends no delivery header; each retry carries the event's id.
		if id := stripeEventID(req.Body); id != "" {
			kept.DeliveryID = &id
		}
	}

	duplicate := false
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.CreateIncomingRequest(ctx, kept)
		if err != nil {
			return err
		}
		if n == 0 {
			duplicate = true
			return nil
		}
		payload, _ := json.Marshal(map[string]any{"connection_id": conn.ID})
		_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
			ID: kept.ID, EventType: EventRequest, SubjectType: "incoming_request", SubjectID: &kept.ID,
			Payload: payload,
		})
		return err
	})
	if err != nil {
		return Received{Status: http.StatusServiceUnavailable, Reason: "try again later", RetryAfter: 60}
	}
	if duplicate {
		return Received{Status: http.StatusOK, Reason: "already taken: that delivery came before"}
	}
	return Received{Status: http.StatusAccepted, Reason: "taken", ID: kept.ID}
}

// bodyKind is what a content type says a body is: json, form, file, or text.
func bodyKind(contentType string) string {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(contentType))
	}
	switch {
	case mt == "application/json" || strings.HasSuffix(mt, "+json"):
		return "json"
	case mt == "application/x-www-form-urlencoded":
		return "form"
	case strings.HasPrefix(mt, "multipart/"), strings.HasPrefix(mt, "image/"), strings.HasPrefix(mt, "audio/"),
		strings.HasPrefix(mt, "video/"), mt == "application/octet-stream", mt == "application/pdf", mt == "application/zip":
		return "file"
	}
	return "text"
}

// scriptHeaders are the headers a script is given: lowercased, each one line, without
// credentials, what the proxies added, or the signature (drop).
func scriptHeaders(h http.Header, drop ...string) map[string]string {
	out := make(map[string]string, len(h))
	for name, values := range h {
		lower := strings.ToLower(name)
		if droppedHeaders[lower] || slices.Contains(drop, lower) {
			continue
		}
		out[lower] = strings.Join(values, ", ")
	}
	return out
}

func firstValues(v url.Values) map[string]string {
	out := make(map[string]string, len(v))
	for k, values := range v {
		if len(values) > 0 {
			out[k] = values[0]
		}
	}
	return out
}

func jsonOf(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return raw
}

/* --------------------------------------------------------- the rate limit -- */

// limiter counts each connection's requests a minute at a time. It is held in
// the process: one instance is one process, and a limit that resets when it
// restarts is still a limit.
type limiter struct {
	mu      sync.Mutex
	windows map[uuid.UUID]*window
}

type window struct {
	start time.Time
	count int
}

// take counts one request, or answers how many seconds until the next may come.
func (l *limiter) take(id uuid.UUID, now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.windows == nil {
		l.windows = map[uuid.UUID]*window{}
	}
	w := l.windows[id]
	if w == nil || now.Sub(w.start) >= time.Minute {
		if len(l.windows) > 10000 {
			for k, old := range l.windows {
				if now.Sub(old.start) >= time.Minute {
					delete(l.windows, k)
				}
			}
		}
		l.windows[id] = &window{start: now, count: 1}
		return 0
	}
	if w.count >= RequestsPerMinute {
		wait := int((time.Minute - now.Sub(w.start)).Seconds()) + 1
		return wait
	}
	w.count++
	return 0
}

/* ------------------------------------------------------- the address itself -- */

// newAddress makes an address's secret part, and its hash.
func newAddress() (secret string, hash []byte, err error) {
	b := make([]byte, addressBytes)
	if _, err := rand.Read(b); err != nil {
		return "", nil, fmt.Errorf("make an address: %w", err)
	}
	secret = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(secret))
	return secret, sum[:], nil
}

// address is an incoming connection's whole address, opened for its owner.
func (s *Service) address(sealed []byte) string {
	secret, err := s.box.Open(sealed)
	if err != nil {
		return ""
	}
	base := s.publicURL
	if base == "" {
		base = "https://<this CoDNA>"
	}
	return base + "/in/" + string(secret)
}

// createIncoming makes an incoming connection, with a new address.
func (s *Service) createIncoming(ctx context.Context, actor domain.Actor, owner *uuid.UUID, name string, in Input) (Connection, error) {
	if strings.TrimSpace(in.URL) != "" || strings.TrimSpace(in.HeaderName) != "" || strings.TrimSpace(in.HeaderValue) != "" {
		return Connection{}, domain.Invalid("an incoming connection has no URL or header: CoDNA makes its address")
	}
	description, example, err := checkWords(in.Description, in.Example, KindIncoming)
	if err != nil {
		return Connection{}, err
	}
	var sig sqlcgen.SetConnectionSignatureParams
	if strings.TrimSpace(in.Signature) != "" {
		scheme, header, secret, err := checkSignature(in.Signature, in.SignatureHeader, in.SignatureSecret)
		if err != nil {
			return Connection{}, err
		}
		sealed, err := s.seal(secret)
		if err != nil {
			return Connection{}, err
		}
		sig = sqlcgen.SetConnectionSignatureParams{Signature: &scheme, SignatureHeader: header, SignatureSealed: sealed}
	} else if in.SignatureHeader != "" || in.SignatureSecret != "" {
		return Connection{}, domain.Invalid("say which signature it checks: github, stripe, standard-webhooks or hmac-sha256")
	}
	secret, hash, err := newAddress()
	if err != nil {
		return Connection{}, err
	}
	sealed, err := s.seal(secret)
	if err != nil {
		return Connection{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	var row sqlcgen.Connection
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.CreateConnection(ctx, sqlcgen.CreateConnectionParams{
			ID: domain.NewID(), OwnerID: owner, Name: name, Kind: KindIncoming, UrlSealed: sealed,
			Description: description, Example: example, Enabled: enabled, AddressHash: hash,
		})
		if err != nil {
			return err
		}
		if sig.Signature != nil {
			sig.ID = row.ID
			if err := q.SetConnectionSignature(ctx, sig); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "connection.create",
			Details: map[string]any{
				"name": name, "kind": KindIncoming, "enabled": enabled, "owner": owner, "signature": sig.Signature,
			},
		})
	})
	if store.IsUniqueViolation(err) {
		if owner != nil {
			return Connection{}, domain.Conflict("you already have a connection called %s", name)
		}
		return Connection{}, domain.Conflict("there is already a connection called %s", name)
	}
	if err != nil {
		return Connection{}, fmt.Errorf("make connection: %w", err)
	}
	return s.Get(ctx, actor, row.ID.String())
}

// NewAddress gives an incoming connection a new address, and the old one
// stops at once. Its owner only, or management for the instance's. Audited,
// without the address.
func (s *Service) NewAddress(ctx context.Context, actor domain.Actor, ref string) (Connection, error) {
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return Connection{}, err
	}
	row := r.Connection
	if row.Kind != KindIncoming {
		return Connection{}, domain.Invalid("%s sends; only an incoming connection has an address", row.Name)
	}
	if actor.IsManagement() && row.OwnerID != nil {
		return Connection{}, domain.Denied("give someone's connection a new address: its owner does",
			domain.Decision{Reason: domain.ReasonNotOwner})
	}
	secret, hash, err := newAddress()
	if err != nil {
		return Connection{}, err
	}
	sealed, err := s.seal(secret)
	if err != nil {
		return Connection{}, err
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetConnectionAddress(ctx, sqlcgen.SetConnectionAddressParams{
			ID: row.ID, UrlSealed: sealed, AddressHash: hash,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action:  "connection.update",
			Details: map[string]any{"name": row.Name, "owner": row.OwnerID, "changed": []string{"address"}},
		})
	})
	if err != nil {
		return Connection{}, fmt.Errorf("give %s a new address: %w", row.Name, err)
	}
	return s.Get(ctx, actor, row.ID.String())
}

/* ----------------------------------------------------- what was received -- */

// MaxRequestsShown is the most requests a connection's page lists.
const MaxRequestsShown = 20

// Requests answers the latest requests an incoming connection was sent, for
// its owner, or management for the instance's: what they need to write a
// script for what really arrives.
func (s *Service) Requests(ctx context.Context, actor domain.Actor, ref string, limit int) ([]ReceivedRequest, error) {
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return nil, err
	}
	if r.Kind != KindIncoming {
		return nil, domain.Invalid("%s sends; only an incoming connection is sent requests", r.Name)
	}
	if actor.IsManagement() && r.OwnerID != nil {
		return nil, domain.Denied("read what someone's connection was sent: its owner does",
			domain.Decision{Reason: domain.ReasonNotOwner})
	}
	if limit <= 0 || limit > MaxRequestsShown {
		limit = MaxRequestsShown
	}
	rows, err := s.store.LatestIncomingRequests(ctx, sqlcgen.LatestIncomingRequestsParams{
		ConnectionID: r.ID, Limit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("read what %s was sent: %w", r.Name, err)
	}
	out := make([]ReceivedRequest, 0, len(rows))
	for _, row := range rows {
		v := ViewRequest(row.IncomingRequest)
		v.Runs = int(row.Runs)
		out = append(out, v)
	}
	return out, nil
}

// LatestRequest answers the latest request an incoming connection took, which
// an automation listening to it is run on by hand; nil when it has taken none.
func (s *Service) LatestRequest(ctx context.Context, connectionID uuid.UUID) (*sqlcgen.IncomingRequest, error) {
	row, err := s.store.LatestTakenRequest(ctx, connectionID)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the latest request: %w", err)
	}
	return &row, nil
}

// ViewRequest is a request as its owner, or a script, reads it.
func ViewRequest(r sqlcgen.IncomingRequest) ReceivedRequest {
	v := ReceivedRequest{
		ID: r.ID, At: r.ReceivedAt, Status: int(r.Status), Method: r.Method,
		ContentType: r.ContentType, Remote: r.Remote, Bytes: len(r.Body), Reason: r.Reason,
		Query: map[string]string{}, Headers: map[string]string{},
	}
	_ = json.Unmarshal(r.Query, &v.Query)
	_ = json.Unmarshal(r.Headers, &v.Headers)
	v.Body, v.Text = Parsed(r.ContentType, r.Body)
	return v
}

// Parsed is a body as a script is given it: JSON as it is, a form as its
// fields, and anything else as text.
func Parsed(contentType string, body []byte) (json.RawMessage, string) {
	if len(body) == 0 {
		return nil, ""
	}
	switch bodyKind(contentType) {
	case "json":
		if json.Valid(body) {
			return json.RawMessage(body), ""
		}
	case "form":
		if values, err := url.ParseQuery(string(body)); err == nil {
			return jsonOf(firstValues(values)), ""
		}
	}
	return nil, string(body)
}

// ForScript is a request as a script is given it, in event.request: from is
// how the automation names the connection.
func ForScript(r sqlcgen.IncomingRequest, from string) map[string]any {
	v := ViewRequest(r)
	out := map[string]any{
		"from": from, "method": v.Method, "contentType": v.ContentType,
		"query": v.Query, "headers": v.Headers,
	}
	if v.Body != nil {
		out["body"] = v.Body
	}
	if v.Text != "" {
		out["text"] = v.Text
	}
	return out
}

/* --------------------------------------------------------- listening to one -- */

// Listenable answers the incoming connection an automation's from names,
// looked up as its owner the way a post's is, or why it may not listen to it.
func (s *Service) Listenable(ctx context.Context, owner domain.Actor, name string) (Connection, string) {
	c, reason := s.lookup(ctx, owner, name)
	if reason != "" {
		return Connection{}, reason
	}
	if c.Kind != KindIncoming {
		return Connection{}, fmt.Sprintf("%s is a %s connection: an automation listens only to an incoming one", c.Ref, c.Kind)
	}
	return c, ""
}

// Refs answers how a person names each connection they may use, by its id.
func (s *Service) Refs(ctx context.Context, person uuid.UUID) (map[uuid.UUID]string, error) {
	all, err := s.forPerson(ctx, person)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]string, len(all))
	for _, c := range all {
		out[c.ID] = c.Ref
	}
	return out, nil
}

// MayListen says why an automation's owner may no longer listen to the
// connection it was registered on, or "" when they still may.
func (s *Service) MayListen(ctx context.Context, owner domain.Actor, id uuid.UUID) (Connection, string) {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return Connection{}, "could not read what this instance allows"
	}
	if !caps.Connections {
		return Connection{}, "this instance has connections switched off"
	}
	all, err := s.forPerson(ctx, owner.ID)
	if err != nil {
		return Connection{}, "could not read the connections"
	}
	for _, c := range all {
		if c.ID != id {
			continue
		}
		if !c.Enabled {
			return Connection{}, fmt.Sprintf("the connection %s is switched off", c.Ref)
		}
		if c.Owner != nil && !c.Owner.Active {
			return Connection{}, fmt.Sprintf("the connection %s stopped when %s left", c.Ref, c.Owner.Email)
		}
		return c, ""
	}
	return Connection{}, "the connection it listens to is no longer yours or shared with you"
}
