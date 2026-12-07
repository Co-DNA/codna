package connection

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// A person reading and sending through a connection themselves, from their
// chat or their own AI tool over MCP (docs/adr/0050): only connections they
// may use (docs/adr/0025), whose data they may therefore see (docs/adr/0038),
// and now, once -- nothing is queued for a run. An agent never reads or sends
// through the instance's connections, and management never through any.

// person refuses management, and an agent the instance's connection c.
func person(actor domain.Actor, c *Connection) error {
	if actor.IsManagement() {
		return domain.Denied("use a connection", domain.Decision{Reason: domain.ReasonManagement})
	}
	if c != nil && actor.IsAgent() && c.Owner == nil {
		return domain.Invalid("%s is the instance's connection, which agents never read or send through", c.Ref)
	}
	return nil
}

// ReadAs reads through a connection the actor may use: an http source's
// JSON, a postgres source's rows (in a read-only transaction), or a Jira
// search's issues, within the limits a run's reads have.
func (s *Service) ReadAs(ctx context.Context, actor domain.Actor, req ReadRequest) (Answer, error) {
	if err := person(actor, nil); err != nil {
		return Answer{}, err
	}
	c, reason := s.lookup(ctx, actor, req.Source)
	if reason != "" {
		return Answer{}, domain.Invalid("%s", reason)
	}
	if err := person(actor, &c); err != nil {
		return Answer{}, err
	}
	if !IsSource(c.Kind) {
		return Answer{}, domain.Invalid("%s is a %s connection, to send to with send_to_connection, not to read", c.Ref, c.Kind)
	}
	a := s.read(ctx, c, req)
	if details := readAudit(c, req, a); details != nil {
		details["via"] = actor.Via
		err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
			return audit.Record(ctx, q, actor, audit.Entry{Action: "connection.read", Details: details})
		})
		if err != nil {
			return a, fmt.Errorf("record the read: %w", err)
		}
	}
	if a.Error != "" {
		return a, domain.Invalid("%s", a.Error)
	}
	return a, nil
}

// readAudit is what the audit keeps of a read a person made now, or nil for
// one it does not keep. Two kinds are kept. A read made with POST sent
// something, with the connection's secret: it is recorded as a send is,
// without what was sent. A query is whatever its writer asked of a database,
// where an http read is a path its owner's API chose to serve: it is recorded
// with how many rows it gave, and never the statement or its parameters, which
// may name the people asked about.
func readAudit(c Connection, req ReadRequest, a Answer) map[string]any {
	switch {
	case c.Kind == KindHTTP && PostsToRead(req):
		return map[string]any{
			"connection": c.Label(), "kind": c.Kind, "method": http.MethodPost, "path": req.Path,
			"answered": a.Error == "",
		}
	case c.Kind == KindPostgres:
		return map[string]any{
			"connection": c.Label(), "kind": c.Kind,
			"answered": a.Error == "", "rows": a.count, "truncated": a.Truncated,
		}
	}
	return nil
}

// Sent is what sending through a connection did: a post, or a call to an API.
type Sent struct {
	Connection string `json:"connection"`
	Kind       string `json:"kind"`
	// Delivered says it landed: a post was taken, or a call answered 2xx.
	// Reason says why not.
	Delivered bool   `json:"delivered"`
	Reason    string `json:"reason,omitempty"`
	// Link is where a post led, when its destination says: the session a
	// Claude routine started.
	Link string `json:"link,omitempty"`
	// A call's method, path, status and what the API answered, cut at 16 KB.
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
	Status int    `json:"status,omitempty"`
	Answer string `json:"answer,omitempty"`
}

// SendNow sends one post, or makes one call, through a connection the actor
// may use: to a webhook, Slack, Teams or a Claude routine, the payload as a
// post takes it; to an API connection (http or jira), a call with a method
// its owner allows (docs/adr/0028). It is sent now and tried once, never
// again, through the same checks as a run's; and audited, without what was
// sent. What the person decided to send is theirs: asking them first is the
// caller's to do.
func (s *Service) SendNow(ctx context.Context, actor domain.Actor, name string, payload json.RawMessage) (Sent, error) {
	if err := person(actor, nil); err != nil {
		return Sent{}, err
	}
	c, reason := s.lookup(ctx, actor, name)
	if reason != "" {
		return Sent{}, domain.Invalid("%s", reason)
	}
	if err := person(actor, &c); err != nil {
		return Sent{}, err
	}
	out := Sent{Connection: c.Label(), Kind: c.Kind}
	switch {
	case IsAPI(c.Kind):
		_, call, reason := s.Callable(ctx, actor, name, payload)
		if reason != "" {
			return Sent{}, domain.Invalid("%s", reason)
		}
		t, _, err := s.open(ctx, c.ID)
		if err != nil {
			return Sent{}, domain.Invalid("%s", openFailed(err))
		}
		got := s.makeCall(ctx, t, call.Method, call.Path, call.Body, call.Form, call.Headers, answerKept, nil)
		out.Method, out.Path, out.Status = call.Method, call.Path, int(got.status)
		if got.answer != nil {
			out.Answer = *got.answer
		}
		out.Delivered = got.failure == nil
		if got.failure != nil {
			out.Reason = once(got.failure.reason)
		}
	case IsSource(c.Kind):
		return Sent{}, domain.Invalid("%s is a %s source: it is only read, with read_connection", c.Ref, c.Kind)
	default:
		body, reason := Body(c.Kind, payload)
		if reason != "" {
			return Sent{}, domain.Invalid("%s", reason)
		}
		t, _, err := s.open(ctx, c.ID)
		if err != nil {
			return Sent{}, domain.Invalid("%s", openFailed(err))
		}
		link, f := send(ctx, s.client, t, body)
		out.Delivered, out.Link = f == nil, link
		if f != nil {
			out.Reason = once(f.reason)
		}
	}
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		return audit.Record(ctx, q, actor, audit.Entry{Action: "connection.send", Details: map[string]any{
			"connection": c.Label(), "kind": c.Kind, "method": out.Method, "path": out.Path,
			"delivered": out.Delivered, "status": out.Status, "via": actor.Via,
		}})
	})
	if err != nil {
		return out, fmt.Errorf("record the send: %w", err)
	}
	return out, nil
}

// once is a failure's reason for something tried once: nothing tries it
// again later.
func once(reason string) string {
	if cut, ok := strings.CutSuffix(reason, "; trying again later"); ok {
		return cut + "; it was not sent again"
	}
	return reason
}
