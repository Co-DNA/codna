package connection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/version"
)

// EventDelivery carries one post out, after the run that made it commits. Its
// subject is the delivery.
const EventDelivery = "automation.delivery"

// The statuses of a delivery.
const (
	StatusQueued    = "queued"
	StatusDelivered = "delivered"
	StatusFailed    = "failed"
)

// Timeout is how long a destination has to answer a post.
const Timeout = 10 * time.Second

// Queue records a post a run made and the event that will carry it out, both
// in the run's transaction (q), so a run that rolls back posts nothing.
func Queue(ctx context.Context, q *sqlcgen.Queries, automationID, runID uuid.UUID, index int, conn Connection, body json.RawMessage) error {
	id := domain.NewID()
	connID := conn.ID
	if err := q.CreateDelivery(ctx, sqlcgen.CreateDeliveryParams{
		ID: id, AutomationID: automationID, RunID: runID, ActionIndex: int32(index),
		ConnectionID: &connID, Connection: conn.Label(), Payload: body,
	}); err != nil {
		return fmt.Errorf("queue the post: %w", err)
	}
	_, err := q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventDelivery, SubjectType: "delivery", SubjectID: &id,
		Payload: outboxPayload(ctx),
	})
	return err
}

func outboxPayload(ctx context.Context) json.RawMessage {
	raw, err := json.Marshal(outbox.StampChainDepth(ctx, map[string]any{}))
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return raw
}

// Deliverer is the outbox consumer that posts. A post that fails in a way
// worth retrying is tried again with the outbox's backoff; one refused, or
// still failing on the last attempt, is recorded as failed with why.
type Deliverer struct {
	store       *store.Store
	svc         *Service
	client      *http.Client
	log         *slog.Logger
	maxAttempts int32
}

// DelivererOption configures a Deliverer.
type DelivererOption func(*Deliverer)

// WithLogger logs deliveries that fail.
func WithLogger(l *slog.Logger) DelivererOption { return func(d *Deliverer) { d.log = l } }

// WithMaxAttempts matches the outbox worker's, so the last attempt is known.
func WithMaxAttempts(n int32) DelivererOption { return func(d *Deliverer) { d.maxAttempts = n } }

// WithPrivateAddresses lets posts reach loopback and private addresses. Tests
// only: their destination is a server on this machine.
func WithPrivateAddresses() DelivererOption {
	return func(d *Deliverer) { d.client = newClient(true) }
}

func NewDeliverer(st *store.Store, svc *Service, opts ...DelivererOption) *Deliverer {
	d := &Deliverer{
		store: st, svc: svc, client: newClient(false), log: slog.Default(),
		maxAttempts: outbox.MaxAttempts,
	}
	for _, o := range opts {
		o(d)
	}
	return d
}

func (d *Deliverer) Name() string { return "deliveries" }

func (d *Deliverer) Handles(eventType string) bool {
	return eventType == EventDelivery || eventType == EventCall || eventType == EventQuestionDelivery
}

// Handle posts one delivery, or makes a run's calls to one connection
// (calls.go). Idempotent: a delivery already finished is left.
func (d *Deliverer) Handle(ctx context.Context, ev outbox.Event) error {
	if ev.Type == EventCall {
		return d.calls(ctx, ev)
	}
	if ev.Type == EventQuestionDelivery {
		return d.question(ctx, ev)
	}
	if ev.SubjectID == nil {
		return nil
	}
	row, err := d.store.GetDelivery(ctx, *ev.SubjectID)
	if store.IsNotFound(err) {
		// Its automation was deleted, and the delivery with it.
		return nil
	}
	if err != nil {
		return fmt.Errorf("read delivery: %w", err)
	}
	if row.Status != StatusQueued {
		return nil
	}
	if row.ConnectionID != nil {
		why, err := d.svc.stillUsable(ctx, row.AutomationID, *row.ConnectionID)
		if err != nil {
			return err
		}
		if why != "" {
			reason := "not sent: " + why
			return d.store.FinishDelivery(ctx, sqlcgen.FinishDeliveryParams{
				ID: row.ID, Status: StatusFailed, Attempts: ev.Attempts, LastError: &reason,
			})
		}
	}
	return d.post(ctx, ev, row.ConnectionID, row.Payload, sink{
		finish: func(status string, reason, link *string) error {
			return d.store.FinishDelivery(ctx, sqlcgen.FinishDeliveryParams{
				ID: row.ID, Status: status, Attempts: ev.Attempts, LastError: reason, Link: link,
			})
		},
		retry: func(reason string) error {
			return d.store.DeliveryAttemptFailed(ctx, sqlcgen.DeliveryAttemptFailedParams{
				ID: row.ID, Attempts: ev.Attempts, LastError: &reason,
			})
		},
		what: "automation post", id: row.ID,
	})
}

// sink is where one post's outcome is recorded: finished, delivered or
// failed, or failed this time and to be tried again.
type sink struct {
	finish func(status string, reason, link *string) error
	retry  func(reason string) error
	what   string
	id     uuid.UUID
}

// post sends payload to a connection once and records how it went. A
// failure worth retrying returns an error, so the outbox tries again with
// its backoff; on the last attempt it is recorded as failed.
func (d *Deliverer) post(ctx context.Context, ev outbox.Event, connID *uuid.UUID, payload json.RawMessage, out sink) error {
	fail := func(reason string) error { return out.finish(StatusFailed, &reason, nil) }

	caps, err := d.svc.Capabilities(ctx)
	if err != nil {
		return err
	}
	if !caps.Connections {
		return fail("connections were switched off before it was sent")
	}
	if connID == nil {
		return fail("its connection was removed before it was sent")
	}
	t, conn, err := d.svc.open(ctx, *connID)
	if store.IsNotFound(err) {
		return fail("its connection was removed before it was sent")
	}
	if err != nil {
		return fail("the connection's secrets did not open: " + err.Error())
	}
	if !conn.Enabled {
		return fail("its connection was switched off before it was sent")
	}

	link, outcome := send(ctx, d.client, t, payload)
	switch {
	case outcome == nil:
		var landed *string
		if link != "" {
			landed = &link
		}
		return out.finish(StatusDelivered, nil, landed)
	case !outcome.retry || ev.Attempts >= d.maxAttempts:
		d.log.Warn(out.what+" failed", "delivery", out.id, "connection", t.name, "reason", outcome.reason)
		return fail(outcome.reason)
	default:
		if err := out.retry(outcome.reason); err != nil {
			return err
		}
		// The outbox tries again later. The error says why without the URL,
		// which for some destinations is the secret.
		return fmt.Errorf("post to %s: %s", t.name, outcome.reason)
	}
}

// question posts an answer to an agent's connection (answers.go).
func (d *Deliverer) question(ctx context.Context, ev outbox.Event) error {
	if ev.SubjectID == nil {
		return nil
	}
	row, err := d.store.GetQuestionDelivery(ctx, *ev.SubjectID)
	if store.IsNotFound(err) {
		return nil // its question or agent is gone, and the post with it
	}
	if err != nil {
		return fmt.Errorf("read the answer's post: %w", err)
	}
	if row.Status != StatusQueued {
		return nil
	}
	why, err := d.answerStopped(ctx, row)
	if err != nil {
		return err
	}
	if why != "" {
		reason := "not sent: " + why
		return d.store.FinishQuestionDelivery(ctx, sqlcgen.FinishQuestionDeliveryParams{
			ID: row.ID, Status: StatusFailed, Attempts: ev.Attempts, LastError: &reason,
		})
	}
	return d.post(ctx, ev, row.ConnectionID, row.Payload, sink{
		finish: func(status string, reason, _ *string) error {
			return d.store.FinishQuestionDelivery(ctx, sqlcgen.FinishQuestionDeliveryParams{
				ID: row.ID, Status: status, Attempts: ev.Attempts, LastError: reason,
			})
		},
		retry: func(reason string) error {
			return d.store.QuestionDeliveryAttemptFailed(ctx, sqlcgen.QuestionDeliveryAttemptFailedParams{
				ID: row.ID, Attempts: ev.Attempts, LastError: &reason,
			})
		},
		what: "an agent's answer post", id: row.ID,
	})
}

// failure is why a post did not land, in words that never carry its URL, and
// whether trying again could help.
type failure struct {
	reason string
	retry  bool
	// reached says the post may have got to its destination: it answered
	// (status), or a connection was made before it went wrong.
	reached bool
	status  int
}

// send posts body to t, through client, and answers where the post led, when
// its destination says, or why it did not land. A delivery and a test post
// both go through here.
func send(ctx context.Context, client *http.Client, t target, body json.RawMessage) (string, *failure) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(body))
	if err != nil {
		return "", &failure{reason: "its URL is not one CoDNA can post to"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "CoDNA/"+version.Version)
	if t.headerName != "" {
		req.Header.Set(t.headerName, t.headerValue)
	}
	if t.kind == KindClaudeRoutine {
		req.Header.Set("anthropic-version", routineVersion)
		req.Header.Set("anthropic-beta", routineBeta)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", startsOnce(t.kind, describe(err, req.URL.Hostname()))
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 512))

	code := resp.StatusCode
	var f *failure
	switch {
	case code >= 200 && code < 300:
		if t.kind == KindClaudeRoutine {
			return sessionLink(answer), nil
		}
		return "", nil
	case code >= 300 && code < 400:
		f = &failure{reason: fmt.Sprintf("it answered %d, a redirect, and CoDNA follows none", code)}
	case code == http.StatusRequestTimeout || code == http.StatusTooEarly || code == http.StatusTooManyRequests:
		f = &failure{reason: fmt.Sprintf("it answered %d; trying again later", code), retry: true}
	case code >= 400 && code < 500:
		f = &failure{reason: fmt.Sprintf("%s%d%s", refusedPrefix, code, said(answer))}
	default:
		f = &failure{reason: fmt.Sprintf("it answered %d; trying again later", code), retry: true}
	}
	f.reached, f.status = true, code
	return "", startsOnce(t.kind, f)
}

// startsOnce is a failure as a Claude routine takes it. Every post that gets
// to its fire endpoint may start a run, and the endpoint takes no key that
// would let it tell a post sent twice, so a post is sent again only when it
// cannot have started one: no connection was made, or the endpoint answered
// that it started nothing and to try later (429, 500 and 503, as its reference
// says).
func startsOnce(kind string, f *failure) *failure {
	if kind != KindClaudeRoutine || f == nil || !f.retry || !f.reached {
		return f
	}
	switch f.status {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable:
		return f
	}
	f.retry = false
	if f.status != 0 {
		f.reason = fmt.Sprintf("it answered %d", f.status)
	}
	f.reason += "; it may have started a run all the same, so CoDNA does not post it again"
	return f
}

// sessionLink is the session a routine's fire endpoint says it started, or ""
// when its answer names none on claude.ai.
func sessionLink(answer []byte) string {
	var fired struct {
		URL string `json:"claude_code_session_url"`
	}
	if json.Unmarshal(answer, &fired) != nil || len(fired.URL) > 512 {
		return ""
	}
	u, err := url.Parse(fired.URL)
	if err != nil || u.Scheme != "https" || u.Host != "claude.ai" {
		return ""
	}
	return u.String()
}

// said is the start of what a destination answered, which often says what was
// wrong with a post ("invalid_payload").
func said(answer []byte) string {
	text := strings.TrimSpace(string(answer))
	if text == "" || !utf8.ValidString(text) {
		return ""
	}
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200]) + "…"
	}
	return ", " + strings.Join(strings.Fields(text), " ")
}

// codeOnly is a reason as a connection's health shows it to management. What a
// destination answered can echo back what was posted, which management never
// sees; it stays only when it is a short code, such as Slack's "no_service",
// and otherwise the reason ends at the status.
func codeOnly(reason string) string {
	rest, ok := strings.CutPrefix(reason, refusedPrefix)
	if !ok {
		return reason
	}
	status, words, ok := strings.Cut(rest, ", ")
	if !ok || shortCode.MatchString(words) {
		return reason
	}
	return refusedPrefix + status
}

const refusedPrefix = "it refused the post: "

var shortCode = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// describe turns a failed request into a reason. Go's errors for a request
// name its URL; the URL is never in what this says.
func describe(err error, host string) *failure {
	var refused *refusedAddress
	if errors.As(err, &refused) {
		// The address it found is not said: what a name inside the hosting
		// network resolves to is not the script owner's to learn.
		return &failure{reason: fmt.Sprintf("CoDNA posts only to public addresses, and %s is not at one", host)}
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	// Whether the post may have got there: not when no connection was made.
	var op *net.OpError
	connected := !errors.As(err, &op) || op.Op != "dial"
	if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		return &failure{reason: fmt.Sprintf("%s did not answer within %s", host, Timeout), retry: true, reached: connected}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return &failure{reason: fmt.Sprintf("%s could not be found", host), retry: true}
	}
	return &failure{reason: fmt.Sprintf("could not reach %s", host), retry: true, reached: connected}
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

/* ------------------------------------------------------------ the client -- */

type refusedAddress struct{ ip string }

func (r *refusedAddress) Error() string { return "refused: not a public address" }

// newClient is the HTTP client posts go through: no proxy from the
// environment, no redirects, a whole request within Timeout, and -- unless
// allowPrivate -- a connection only to a public address, checked on the
// address actually dialled, after the name resolved.
func newClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if allowPrivate {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || !Public(ip) {
				return &refusedAddress{ip: host}
			}
			return nil
		},
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: Timeout,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// notPublic are ranges Go's IP methods leave out: shared address space,
// "this network", benchmarking, and what is reserved.
var notPublic = func() []*net.IPNet {
	var out []*net.IPNet
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "64:ff9b::/96"} {
		_, n, _ := net.ParseCIDR(cidr)
		out = append(out, n)
	}
	return out
}()

// Public reports whether an address is one CoDNA may post to: not loopback,
// private, link-local (where cloud metadata lives), multicast, unspecified or
// reserved.
func Public(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, n := range notPublic {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

// stillUsable says why the owner of the automation whose run queued a post,
// a call or an import may no longer use its connection, or "" when they
// still may. The run checked when it queued the work; between then and the
// outbox carrying it out the connection may have been unshared from them,
// or they or its owner may have left, and the work goes out on their right
// to it.
func (s *Service) stillUsable(ctx context.Context, automationID, connID uuid.UUID) (string, error) {
	auto, err := s.store.GetAutomation(ctx, automationID)
	if store.IsNotFound(err) {
		return "its automation is gone", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the automation: %w", err)
	}
	owner, err := s.store.GetUser(ctx, auto.OwnerID)
	if err != nil && !store.IsNotFound(err) {
		return "", fmt.Errorf("read the automation's owner: %w", err)
	}
	if err != nil || !owner.IsActive {
		return "its automation's owner has left", nil
	}
	all, err := s.forPerson(ctx, auto.OwnerID)
	if err != nil {
		return "", err
	}
	for _, c := range all {
		if c.ID != connID {
			continue
		}
		if c.Owner != nil && !c.Owner.Active {
			return fmt.Sprintf("its connection stopped when %s left", c.Owner.Email), nil
		}
		return "", nil
	}
	return "its connection is no longer the automation owner's, nor shared with them to use", nil
}
