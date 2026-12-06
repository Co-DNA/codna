package connection

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/version"
)

// Calls (docs/adr/0028): a script's request to an API connection it may use,
// made after the run, with a method its owner allows, to a path beneath its
// address. A run's calls to one connection are made in the order the script
// made them, and one that may have been applied is never sent twice.

// EventCall is the event that carries out a run's calls to one connection.
const EventCall = "automation.call"

// EventAnswered is the event a finished call that asked for its answer
// raises (docs/adr/0030): the same automation runs its next step on it.
const EventAnswered = "call.answered"

// A call's answer, handed back (docs/adr/0030).
const (
	// MaxThenBytes is the most a call's then may hold.
	MaxThenBytes = 16 << 10
	// MaxAnswerBytes is the most of an answer a next step is given.
	MaxAnswerBytes = 1 << 20
	// MaxSteps is the most steps one chain of answers runs.
	MaxSteps = 10
)

// Answered is a finished call's answer, as its next step is given it: the
// status and what the API answered, as JSON (Data) or text, or why there is
// none (Error).
type Answered struct {
	Status     int             `json:"status,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
	Text       string          `json:"text,omitempty"`
	Error      string          `json:"error,omitempty"`
	Method     string          `json:"method"`
	Path       string          `json:"path"`
	Connection string          `json:"connection"`
	// Call is the call's record, and Run the run that made it.
	Call uuid.UUID `json:"call"`
	Run  uuid.UUID `json:"run"`
	// ConnectionID is the connection called, from the call's record: what
	// the next step writes is marked with it (docs/adr/0038).
	ConnectionID uuid.UUID `json:"-"`
	// An import's (docs/adr/0055): the recording page it made, where it is,
	// and how many bytes came.
	Address  string     `json:"address,omitempty"`
	Document *uuid.UUID `json:"document,omitempty"`
	Bytes    int64      `json:"bytes,omitempty"`
}

// What a call, and a connection's own headers, may be.
const (
	MaxCallBody    = 256 << 10
	MaxCallsPerRun = 20
	MaxHeaders     = 10
	maxHeaderBytes = 1 << 10
	// answerKept is how much of what an API answered a call's record keeps.
	answerKept = 16 << 10
)

// CallMethods are what a connection's owner may let scripts send.
var CallMethods = []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// credentialHeaders are never a script's or a plain header's to set: a
// connection's credential is its sealed header.
var credentialHeaders = map[string]bool{"authorization": true, "proxy-authorization": true, "cookie": true}

// CallRequest is what a script asks actions.call for.
type CallRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   map[string]any    `json:"query"`
	Body    json.RawMessage   `json:"body"`
	Form    map[string]any    `json:"form"`
	Headers map[string]string `json:"headers"`
}

// Call is a call as it will be made, as a dry run shows it and its record
// keeps it: never the connection's address or secret.
type Call struct {
	Method string `json:"method"`
	// Path is beneath the connection's address, with the call's query.
	Path string `json:"path"`
	// Headers are the call's own; the connection's plain ones go too.
	Headers map[string]string `json:"headers,omitempty"`
	// Body is the JSON sent, or with Form the fields sent form-encoded.
	Body json.RawMessage `json:"body,omitempty"`
	Form bool            `json:"form,omitempty"`
	// Then is what its answer's next step is handed back (docs/adr/0030);
	// nil, nothing runs on its answer.
	Then json.RawMessage `json:"then,omitempty"`
	// Media are the links to recordings it carries (docs/adr/0055), by the
	// stand-ins in its body and query, made when it is made.
	Media []MediaLink `json:"media,omitempty"`
}

/* ------------------------------------------------------------ the checks -- */

// checkCalls answers the methods scripts may send a connection of kind and
// its plain headers, as kept, or why they will not do.
func checkCalls(kind string, methods []string, headers map[string]string, secretHeader string) ([]string, map[string]string, error) {
	if (len(methods) > 0 && !IsAPI(kind)) || (len(headers) > 0 && kind != KindHTTP) {
		return nil, nil, domain.Invalid("only an API connection (http or jira) is called, and only an http one carries plain headers")
	}
	out := []string{}
	for _, m := range methods {
		m = strings.ToUpper(strings.TrimSpace(m))
		if m == "" {
			continue
		}
		if !slices.Contains(CallMethods, m) {
			return nil, nil, domain.Invalid("%q is not a method scripts may send: POST, PUT, PATCH or DELETE (a read is GET)", m)
		}
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return slices.Index(CallMethods, a) - slices.Index(CallMethods, b) })
	kept, reason := checkHeaders(headers, secretHeader)
	if reason != "" {
		return nil, nil, domain.Invalid("%s", reason)
	}
	return out, kept, nil
}

// methodOverrides are headers some APIs read as the request's real method,
// which would send through a POST what its owner allows only as a read, or
// a DELETE where they allow only POST.
var methodOverrides = map[string]bool{
	"x-http-method-override": true, "x-method-override": true, "x-http-method": true,
}

// checkHeaders answers headers a connection or a script sends, as they go,
// or why not: at most MaxHeaders, never a credential or one CoDNA sets.
func checkHeaders(headers map[string]string, secretHeader string) (map[string]string, string) {
	out := map[string]string{}
	if len(headers) > MaxHeaders {
		return nil, fmt.Sprintf("at most %d headers", MaxHeaders)
	}
	for name, value := range headers {
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		lower := strings.ToLower(name)
		switch {
		case !headerRe.MatchString(name):
			return nil, fmt.Sprintf("%q is not a header's name", name)
		case credentialHeaders[lower] || (secretHeader != "" && strings.EqualFold(name, secretHeader)):
			return nil, fmt.Sprintf("%s is a credential, which is the connection's secret header and nobody else's to set", name)
		case reservedHeaders[lower] || lower == "accept-encoding":
			return nil, fmt.Sprintf("CoDNA sets %s itself", name)
		case methodOverrides[lower]:
			return nil, fmt.Sprintf("%s asks an API to take the request as another method; the methods a connection's owner allows are the only ones sent", name)
		case value == "" || len(value) > maxHeaderBytes || strings.ContainsAny(value, "\r\n"):
			return nil, fmt.Sprintf("%s's value is one line of at most %d KB", name, maxHeaderBytes>>10)
		}
		out[name] = value
	}
	return out, ""
}

// Callable answers the connection a script's call names, looked up as the
// automation's owner, and the call as it will be made, or why it may not be:
// no such connection, not an API, a method its owner doesn't allow, a path
// that leaves its address, or a body or header it won't take.
func (s *Service) Callable(ctx context.Context, owner domain.Actor, name string, request json.RawMessage) (Connection, Call, string) {
	c, reason := s.lookup(ctx, owner, name)
	if reason != "" {
		return c, Call{}, reason
	}
	if !IsAPI(c.Kind) {
		return c, Call{}, fmt.Sprintf("%s is a %s connection: actions.call goes to an API connection (http or jira); post to this one with actions.post", c.Ref, c.Kind)
	}
	var req CallRequest
	request = bytes.TrimSpace(request)
	if len(request) == 0 || request[0] != '{' {
		return c, Call{}, "a call is { method, path, query, body or form, headers }"
	}
	short, why, isShort := CallRequest{}, "", false
	if c.Kind == KindJira {
		short, why, isShort = jiraCall(request)
	}
	switch {
	case why != "":
		return c, Call{}, why
	case isShort:
		req = short
	default:
		if err := json.Unmarshal(request, &req); err != nil {
			return c, Call{}, "a call is { method, path, query, body or form, headers }"
		}
	}
	call := Call{Method: strings.ToUpper(strings.TrimSpace(req.Method))}
	if !slices.Contains(c.Methods, call.Method) {
		allowed := "none: it is only read"
		if len(c.Methods) > 0 {
			allowed = strings.Join(c.Methods, ", ")
		}
		return c, Call{}, fmt.Sprintf("%s does not let scripts send %q; its owner allows %s", c.Ref, call.Method, allowed)
	}
	t, _, err := s.open(ctx, c.ID)
	if err != nil {
		return c, Call{}, openFailed(err)
	}
	if _, err := under(t.url, req.Path, req.Query); err != nil {
		return c, Call{}, err.Error()
	}
	call.Path = shownPath(req.Path, req.Query)
	body := bytes.TrimSpace(req.Body)
	hasBody := len(body) > 0 && string(body) != "null"
	switch {
	case hasBody && req.Form != nil:
		return c, Call{}, "a call sends a body or a form, not both"
	case req.Form != nil:
		form, _ := json.Marshal(req.Form)
		call.Body, call.Form = form, true
	case hasBody:
		call.Body = json.RawMessage(body)
	}
	if len(call.Body) > MaxCallBody {
		return c, Call{}, fmt.Sprintf("its body is %d KB; a call takes at most %d KB", len(call.Body)>>10, MaxCallBody>>10)
	}
	if call.Headers, reason = checkHeaders(req.Headers, c.HeaderName); reason != "" {
		return c, Call{}, reason
	}
	if len(call.Headers) == 0 {
		call.Headers = nil
	}
	return c, call, ""
}

// shownPath is a call's path with its query, as its record shows it.
func shownPath(p string, query map[string]any) string {
	p = strings.TrimSpace(p)
	if p != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if len(query) == 0 {
		return p
	}
	values := url.Values{}
	for k, v := range query {
		if list, ok := v.([]any); ok {
			for _, each := range list {
				values.Add(k, queryValue(each))
			}
			continue
		}
		values.Set(k, queryValue(v))
	}
	return p + "?" + values.Encode()
}

// joinCall is where a call goes: its path and query beneath the connection's
// address, whose own query it keeps.
func joinCall(base, shown string) (string, error) {
	p, raw, _ := strings.Cut(shown, "?")
	where, err := under(base, p, nil)
	if err != nil || raw == "" {
		return where, err
	}
	u, err := url.Parse(where)
	if err != nil {
		return "", err
	}
	values := u.Query()
	extra, err := url.ParseQuery(raw)
	if err != nil {
		return "", err
	}
	for k, vs := range extra {
		values.Del(k)
		for _, v := range vs {
			values.Add(k, v)
		}
	}
	u.RawQuery = values.Encode()
	return u.String(), nil
}

/* ------------------------------------------------------------ queueing -- */

// QueueCall records a call a run made, in the run's transaction (q), and for
// the first of the run's calls to its connection, the event that makes them
// all, in order.
func QueueCall(ctx context.Context, q *sqlcgen.Queries, automationID, runID uuid.UUID, index int, conn Connection, call Call, step int, first bool) error {
	id := domain.NewID()
	connID := conn.ID
	payload := call.Body
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	headers, err := json.Marshal(call.Headers)
	if err != nil {
		return err
	}
	method, p := call.Method, call.Path
	params := sqlcgen.CreateCallParams{
		ID: id, AutomationID: automationID, RunID: runID, ActionIndex: int32(index),
		ConnectionID: &connID, Connection: conn.Label(), Payload: payload,
		Method: &method, Path: &p, Headers: headers, Form: call.Form,
	}
	if len(call.Then) > 0 {
		next := int32(step)
		params.ThenValue, params.ThenStep = call.Then, &next
	}
	if len(call.Media) > 0 {
		if params.Media, err = json.Marshal(call.Media); err != nil {
			return err
		}
	}
	if err := q.CreateCall(ctx, params); err != nil {
		return fmt.Errorf("queue the call: %w", err)
	}
	if !first {
		return nil
	}
	body, err := json.Marshal(outbox.StampChainDepth(ctx, map[string]any{"run_id": runID, "connection_id": connID}))
	if err != nil {
		return err
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventCall, SubjectType: "delivery", SubjectID: &id, Payload: body,
	})
	return err
}

/* -------------------------------------------------------------- making -- */

// calls makes a run's calls to one connection, in order, from the first not
// yet made. One the API says to try later stops here, and the outbox tries
// the event again; one that failed for good stops the rest, each saying why.
func (d *Deliverer) calls(ctx context.Context, ev outbox.Event) error {
	var p struct {
		RunID        uuid.UUID `json:"run_id"`
		ConnectionID uuid.UUID `json:"connection_id"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil || p.RunID == uuid.Nil {
		return nil
	}
	rows, err := d.store.CallsForRun(ctx, sqlcgen.CallsForRunParams{RunID: p.RunID, ConnectionID: &p.ConnectionID})
	if err != nil {
		return fmt.Errorf("read the run's calls: %w", err)
	}
	stopped := ""
	var t target
	var conn sqlcgen.Connection
	opened := false
	for _, c := range rows {
		switch c.Status {
		case StatusDelivered:
			continue
		case StatusFailed:
			if stopped == "" {
				stopped = fmt.Sprintf("not made: the call before it, %s %s, failed", deref(c.Method), deref(c.Path))
			}
			continue
		}
		fail := func(reason string, attempts int32) error {
			return d.finishCall(ctx, ev, c, sqlcgen.FinishCallParams{
				ID: c.ID, Status: StatusFailed, Attempts: attempts, LastError: &reason,
			}, nil)
		}
		if stopped != "" {
			if err := fail(stopped, c.Attempts); err != nil {
				return err
			}
			continue
		}
		if !opened {
			caps, err := d.svc.Capabilities(ctx)
			if err != nil {
				return err
			}
			switch t, conn, err = d.svc.open(ctx, p.ConnectionID); {
			case !caps.Connections:
				stopped = "not made: connections were switched off before it was"
			case store.IsNotFound(err):
				stopped = "not made: its connection was removed before it was"
			case err != nil:
				stopped = "not made: " + openFailed(err)
			case !conn.Enabled:
				stopped = "not made: its connection was switched off before it was"
			default:
				why, err := d.svc.stillUsable(ctx, c.AutomationID, p.ConnectionID)
				if err != nil {
					return err
				}
				if why != "" {
					stopped = "not made: " + why
				}
			}
			opened = true
			if stopped != "" {
				if err := fail(stopped, c.Attempts); err != nil {
					return err
				}
				continue
			}
		}
		method := deref(c.Method)
		if !slices.Contains(conn.Methods, method) {
			stopped = fmt.Sprintf("not made: %s no longer lets scripts send %s", conn.Name, method)
			if err := fail(stopped, c.Attempts); err != nil {
				return err
			}
			continue
		}

		attempts := c.Attempts + 1
		got := d.call(ctx, t, c)
		switch {
		case got.failure == nil:
			if err := d.finishCall(ctx, ev, c, sqlcgen.FinishCallParams{
				ID: c.ID, Status: StatusDelivered, Attempts: attempts,
				AnswerStatus: &got.status, Answer: got.answer, TookMs: &got.took,
			}, got.raw); err != nil {
				return err
			}
		case got.failure.retry && attempts < d.maxAttempts:
			reason := got.failure.reason
			if err := d.store.DeliveryAttemptFailed(ctx, sqlcgen.DeliveryAttemptFailedParams{
				ID: c.ID, Attempts: attempts, LastError: &reason,
			}); err != nil {
				return err
			}
			// The outbox tries again later, from this call: the ones after it wait.
			return fmt.Errorf("call %s: %s", t.name, reason)
		default:
			reason := got.failure.reason
			var status *int32
			if got.status != 0 {
				status = &got.status
			}
			if err := d.finishCall(ctx, ev, c, sqlcgen.FinishCallParams{
				ID: c.ID, Status: StatusFailed, Attempts: attempts, LastError: &reason,
				AnswerStatus: status, Answer: got.answer, TookMs: &got.took,
			}, got.raw); err != nil {
				return err
			}
			d.log.Warn("automation call failed", "delivery", c.ID, "connection", t.name, "reason", reason)
			stopped = fmt.Sprintf("not made: the call before it, %s %s, failed", method, deref(c.Path))
		}
	}
	return nil
}

// called is what one call got.
type called struct {
	status  int32
	answer  *string
	took    int32
	failure *failure
	// raw is the whole answer, up to MaxAnswerBytes and one more, for a
	// call whose answer runs its next step.
	raw []byte
}

// finishCall records how a call went and, when it asked for its answer, raises
// the event that runs its next step, in one transaction: every call that
// asked gets its step, answered, failed or never made (docs/adr/0030).
func (d *Deliverer) finishCall(ctx context.Context, ev outbox.Event, c sqlcgen.AutomationDelivery, params sqlcgen.FinishCallParams, raw []byte) error {
	return d.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.FinishCall(ctx, params); err != nil {
			return err
		}
		if len(c.ThenValue) == 0 {
			return nil
		}
		answer := Answered{
			Method: deref(c.Method), Path: deref(c.Path), Connection: c.Connection, Call: c.ID, Run: c.RunID,
		}
		if params.AnswerStatus != nil {
			answer.Status = int(*params.AnswerStatus)
		}
		if params.LastError != nil {
			answer.Error = *params.LastError
		}
		switch body := bytes.TrimSpace(raw); {
		case len(body) == 0:
		case len(body) > MaxAnswerBytes:
			answer.Error = strings.TrimPrefix(answer.Error+"; ", "; ") +
				fmt.Sprintf("its answer was more than %d MB, so it is not handed back", MaxAnswerBytes>>20)
		case json.Valid(body):
			answer.Data = json.RawMessage(body)
		case utf8.Valid(body):
			answer.Text = string(body)
		default:
			answer.Text = fmt.Sprintf("(%d bytes, not text)", len(body))
		}
		// The next step stands where the run that made the call stood: a
		// chain of answers is bounded by its steps (MaxSteps), not by the
		// cascade depth, which bounds writes that fire their own writers.
		return appendAnswered(ctx, q, c, answer, max(outbox.DepthOf(ev)-1, 0))
	})
}

// appendAnswered raises the event that runs the next step of the automation
// whose call, or import, this answers, at the depth of the run that made it.
func appendAnswered(ctx context.Context, q *sqlcgen.Queries, c sqlcgen.AutomationDelivery, answer Answered, depth int) error {
	payload, err := json.Marshal(map[string]any{"answer": answer, outbox.ChainDepthKey: depth})
	if err != nil {
		return err
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventAnswered, SubjectType: "delivery", SubjectID: &c.ID, Payload: payload,
	})
	return err
}

// call makes one call a run queued, and says whether trying it again could
// apply it twice.
func (d *Deliverer) call(ctx context.Context, t target, c sqlcgen.AutomationDelivery) called {
	var own map[string]string
	_ = json.Unmarshal(c.Headers, &own)
	limit := int64(answerKept)
	if len(c.ThenValue) > 0 {
		limit = MaxAnswerBytes // its next step is given the answer
	}
	payload, path, links, f := d.withLinks(ctx, c, c.Payload, deref(c.Path))
	if f != nil {
		return called{failure: f}
	}
	var scrub func([]byte) []byte
	if len(links) > 0 {
		scrub = links.hide
	}
	out := d.svc.makeCall(ctx, t, deref(c.Method), path, payload, c.Form, own, limit, scrub)
	if len(c.ThenValue) == 0 {
		out.raw = nil
	}
	return out
}

// makeCall makes one call to t: method to the path and query shown, with its
// body or form and its own headers, keeping at most limit bytes of what the
// API answered. A queued call and one a person sends now both go through here.
//
// scrub, when given, is applied to the answer as soon as it is read, before
// anything is cut short or kept: a call's media links come out of it there
// (docs/adr/0055).
func (s *Service) makeCall(ctx context.Context, t target, method, shown string, payload json.RawMessage, form bool, own map[string]string, limit int64, scrub func([]byte) []byte) called {
	where, err := joinCall(t.url, shown)
	if err != nil {
		return called{failure: &failure{reason: err.Error()}}
	}
	payload = bytes.TrimSpace(payload)
	if t.kind == KindJira {
		// A transition by the status it moves to is given its id now.
		var f *failure
		if payload, f = s.resolveTransition(ctx, t, shown, payload); f != nil {
			return called{failure: f}
		}
	}
	var body io.Reader
	contentType := ""
	switch {
	case form:
		var fields map[string]any
		if err := json.Unmarshal(payload, &fields); err != nil {
			return called{failure: &failure{reason: "its form is not one CoDNA can send"}}
		}
		values := url.Values{}
		for k, v := range fields {
			if list, ok := v.([]any); ok {
				for _, each := range list {
					values.Add(k, queryValue(each))
				}
				continue
			}
			values.Set(k, queryValue(v))
		}
		body, contentType = strings.NewReader(values.Encode()), "application/x-www-form-urlencoded"
	case len(payload) > 0 && string(payload) != "null":
		body, contentType = bytes.NewReader(payload), "application/json"
	}
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, where, body)
	if err != nil {
		return called{failure: &failure{reason: "its address is not one CoDNA can call"}}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "CoDNA/"+version.Version)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for name, value := range t.plain {
		req.Header.Set(name, value)
	}
	keyed := false
	for name, value := range own {
		req.Header.Set(name, value)
		keyed = keyed || strings.EqualFold(name, "Idempotency-Key")
	}
	if t.headerName != "" {
		req.Header.Set(t.headerName, t.headerValue)
	}
	started := time.Now()
	resp, err := s.reader.Do(req)
	took := int32(time.Since(started).Milliseconds())
	if err != nil {
		return called{took: took, failure: callRetry(method, keyed, describe(err, req.URL.Hostname()))}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if scrub != nil {
		raw = scrub(raw)
	}
	out := called{status: int32(resp.StatusCode), took: took, answer: keptAnswer(raw), raw: raw}
	code := resp.StatusCode
	switch {
	case code >= 200 && code < 300:
		return out
	case code >= 300 && code < 400:
		out.failure = &failure{reason: fmt.Sprintf("it answered %d, a redirect, and CoDNA follows none", code)}
	case code == http.StatusRequestTimeout || code == http.StatusTooEarly || code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable:
		out.failure = &failure{reason: fmt.Sprintf("it answered %d; trying again later", code), retry: true}
	case code >= 400 && code < 500:
		out.failure = &failure{reason: fmt.Sprintf("it refused the call: %d%s", code, said(raw))}
	default:
		out.failure = &failure{reason: fmt.Sprintf("it answered %d", code), retry: true}
	}
	out.failure.reached, out.failure.status = true, code
	out.failure = callRetry(method, keyed, out.failure)
	return out
}

// callRetry is whether a call that failed may be sent again: only when that
// can't apply it twice. It never got there, the API said to try later (408,
// 425, 429, 503), the method is PUT or DELETE, or it carries an
// Idempotency-Key the API holds to. A POST or PATCH that may have arrived is
// not sent again, and says so.
func callRetry(method string, keyed bool, f *failure) *failure {
	if f == nil || !f.retry || !f.reached {
		return f
	}
	switch f.status {
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return f
	}
	if method == http.MethodPut || method == http.MethodDelete || keyed {
		return f
	}
	f.retry = false
	f.reason = strings.TrimSuffix(f.reason, "; trying again later")
	f.reason += "; it may have been applied, so CoDNA does not send it again"
	return f
}

// keptAnswer is what a call's record keeps of an answer: its start, as text.
func keptAnswer(raw []byte) *string {
	if len(raw) == 0 {
		return nil
	}
	cut := ""
	if len(raw) > answerKept {
		raw, cut = raw[:answerKept], "\n…"
	}
	for i := 0; i < utf8.UTFMax && cut != "" && !utf8.Valid(raw); i++ {
		raw = raw[:len(raw)-1] // cut inside a character
	}
	if !utf8.Valid(raw) {
		s := fmt.Sprintf("(%d bytes, not text)", len(raw))
		return &s
	}
	s := string(raw) + cut
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// headerNames are the names of headers, for the audit, which keeps no values.
func headerNames(h map[string]string) []string {
	out := make([]string, 0, len(h))
	for name := range h {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}
