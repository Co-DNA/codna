package connection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/version"
)

// Sources (docs/adr/0025): connections a script reads before it runs. The
// script's inputs export says what to read; CoDNA reads it here, outside the
// sandbox, as the automation's owner may use the connection, and hands each
// answer, or why there is none, to the script's main function.

// The limits on a run's reads, as Tornike settled them on 2026-10-28.
const (
	MaxSourceReads = 10
	ReadTimeout    = 30 * time.Second
	MaxReadBytes   = 5 << 20
	MaxReadRows    = 10000
	// RecordedBytes is how much of each answer a run's record keeps.
	RecordedBytes = 64 << 10
)

// WithPrivateSources lets sources be at private addresses, for an instance
// whose databases are on its own network (CODNA_SOURCES_PRIVATE). Posts stay
// public only.
func WithPrivateSources(on bool) Option {
	return func(s *Service) { s.privateSources = on }
}

// TestReader gives a Service the client tests read http sources with.
func TestReader(c *http.Client) Option { return func(s *Service) { s.reader = c } }

// ReadRequest is one read a script asked for, as source(name, request) gave
// it: a path, query and body for an http source, a query and its parameters
// for a postgres one.
type ReadRequest struct {
	Source string          `json:"source"`
	Path   string          `json:"path,omitempty"`
	Query  map[string]any  `json:"query,omitempty"`
	Method string          `json:"method,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	SQL    string          `json:"sql,omitempty"`
	Params []any           `json:"params,omitempty"`
	// Headers are the read's own, besides the connection's (docs/adr/0028).
	Headers map[string]string `json:"headers,omitempty"`
	// JQL, Fields and Max are a Jira search's (docs/adr/0047): what to find,
	// the fields to keep as Jira sent them, and at most how many issues.
	JQL    string   `json:"jql,omitempty"`
	Fields []string `json:"fields,omitempty"`
	Max    int      `json:"max,omitempty"`
}

// Answer is what one read found: an http source's JSON as Data, a postgres
// source's Rows, or the Error in their place.
type Answer struct {
	// Connection names the source read, by owner and name.
	Connection string `json:"connection,omitempty"`
	// ID is the connection read, set once a read was tried: what the run
	// writes is marked with it (docs/adr/0038). The script is not given it.
	ID    uuid.UUID       `json:"-"`
	Kind  string          `json:"kind,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Rows  json.RawMessage `json:"rows,omitempty"`
	Error string          `json:"error,omitempty"`
	Bytes int             `json:"bytes"`
	// Truncated is set when a query had more rows than MaxReadRows, or a
	// Jira search more issues than its max.
	Truncated bool `json:"truncated,omitempty"`
	// Total is how many issues a Jira search found, read or not; Jira only
	// estimates it when there were more than were read.
	Total *int          `json:"total,omitempty"`
	Took  time.Duration `json:"-"`
	// status is what an http source answered, for a test read.
	status int
	// count is how many rows a query gave, for the audit of a read a person
	// made now.
	count int
}

// ForScript is the answer as the script is given it.
func (a Answer) ForScript() map[string]any {
	out := map[string]any{"connection": a.Connection}
	switch {
	case a.Error != "":
		out["error"] = a.Error
	case a.Rows != nil:
		out["rows"] = a.Rows
		out["truncated"] = a.Truncated
		if a.Total != nil {
			out["total"] = *a.Total
		}
	default:
		out["data"] = a.Data
	}
	return out
}

// Recorded is the answer as a run's record keeps it: whatever it answered,
// cut at RecordedBytes.
func (a Answer) Recorded(key string) map[string]any {
	out := map[string]any{"input": key, "connection": a.Connection, "kind": a.Kind, "bytes": a.Bytes,
		"took_ms": a.Took.Milliseconds()}
	if a.Error != "" {
		out["error"] = a.Error
		return out
	}
	answer := a.Data
	if a.Rows != nil {
		answer = a.Rows
		out["truncated"] = a.Truncated
		if a.Total != nil {
			out["total"] = *a.Total
		}
	}
	if len(answer) > RecordedBytes {
		out["answer"] = domain.CutText(string(answer), RecordedBytes)
		out["answer_cut"] = true
	} else {
		out["answer"] = answer
	}
	return out
}

// Read carries out a run's reads, in parallel, each as the automation's owner
// may use the source it names. dryRun reads nothing and says what each would
// read. It never fails as a whole: each answer carries its own error.
func (s *Service) Read(ctx context.Context, owner domain.Actor, reqs map[string]ReadRequest, dryRun bool) map[string]Answer {
	out := make(map[string]Answer, len(reqs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for key, req := range reqs {
		c, reason := s.Usable(ctx, owner, req.Source)
		if reason == "" && !IsSource(c.Kind) {
			reason = fmt.Sprintf("%s is a connection to post to, not a source to read", c.Ref)
		}
		// Reads already started write to out as they finish, so every write
		// takes the lock.
		if reason != "" {
			mu.Lock()
			out[key] = Answer{Connection: req.Source, Error: reason}
			mu.Unlock()
			continue
		}
		if dryRun {
			mu.Lock()
			out[key] = Answer{Connection: c.Label(), Kind: c.Kind, Error: "a dry run reads nothing; it would read " + c.Label()}
			mu.Unlock()
			continue
		}
		wg.Add(1)
		go func(key string, c Connection, req ReadRequest) {
			defer wg.Done()
			a := s.read(ctx, c, req)
			mu.Lock()
			out[key] = a
			mu.Unlock()
		}(key, c, req)
	}
	wg.Wait()
	return out
}

func (s *Service) read(ctx context.Context, c Connection, req ReadRequest) Answer {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	started := time.Now()
	a := Answer{Connection: c.Label(), Kind: c.Kind, ID: c.ID}
	// A POST is a POST, whatever it is called: the API cannot tell a read
	// with a body from a write, and it is sent with the connection's
	// secret. So it needs what a call's POST needs: its owner allowing the
	// method (docs/adr/0028).
	if c.Kind == KindHTTP && PostsToRead(req) && !slices.Contains(c.Methods, http.MethodPost) {
		a.Error = fmt.Sprintf("%s is read with GET: a read with a body is a POST, and its owner has not allowed POST", c.Ref)
		return a
	}
	t, _, err := s.open(ctx, c.ID)
	if err != nil {
		a.Error = openFailed(err)
		return a
	}
	switch c.Kind {
	case KindPostgres:
		a = s.query(ctx, t, req, a)
	case KindJira:
		a = s.readJira(ctx, t, req, a)
	default:
		a = s.fetch(ctx, t, req, a)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && a.Error != "" {
		a.Error = fmt.Sprintf("it did not answer within %s", ReadTimeout)
	}
	a.Took = time.Since(started)
	return a
}

// PostsToRead says a read is made with POST: a body sent to the API, which
// may change something there.
func PostsToRead(req ReadRequest) bool {
	return strings.EqualFold(strings.TrimSpace(req.Method), http.MethodPost)
}

/* -------------------------------------------------------------- http -- */

// newReader is the client http sources are read with: what a post's has, with
// longer to answer.
func newReader(allowPrivate bool) *http.Client {
	c := newClient(allowPrivate)
	c.Timeout = ReadTimeout
	if t, ok := c.Transport.(*http.Transport); ok {
		t.ResponseHeaderTimeout = ReadTimeout
	}
	return c
}

// fetch reads an http source: GET, or POST with a JSON body, to a path under
// its address, with its header. The answer must be JSON, at most MaxReadBytes.
func (s *Service) fetch(ctx context.Context, t target, req ReadRequest, a Answer) Answer {
	where, err := under(t.url, req.Path, req.Query)
	if err != nil {
		a.Error = err.Error()
		return a
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	var body io.Reader
	switch method {
	case "", http.MethodGet:
		method = http.MethodGet
	case http.MethodPost:
		raw := bytes.TrimSpace(req.Body)
		if len(raw) == 0 {
			raw = []byte("{}")
		}
		body = bytes.NewReader(raw)
	default:
		a.Error = "a source is read with GET, or POST and a body"
		return a
	}
	r, err := http.NewRequestWithContext(ctx, method, where, body)
	if err != nil {
		a.Error = "its address is not one CoDNA can read"
		return a
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", "CoDNA/"+version.Version)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for name, value := range t.plain {
		r.Header.Set(name, value)
	}
	own, reason := checkHeaders(req.Headers, t.headerName)
	if reason != "" {
		a.Error = reason
		return a
	}
	for name, value := range own {
		r.Header.Set(name, value)
	}
	if t.headerName != "" {
		r.Header.Set(t.headerName, t.headerValue)
	}
	resp, err := s.reader.Do(r)
	if err != nil {
		var refused *refusedAddress
		if errors.As(err, &refused) {
			a.Error = refused.Error()
		} else {
			a.Error = "it could not be reached"
		}
		return a
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxReadBytes+1))
	if err != nil {
		a.Error = "its answer could not be read in full"
		return a
	}
	a.Bytes, a.status = len(raw), resp.StatusCode
	switch {
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		a.Error = fmt.Sprintf("it answered %d", resp.StatusCode)
	case len(raw) > MaxReadBytes:
		a.Error = fmt.Sprintf("its answer was more than %d MB", MaxReadBytes>>20)
	case !json.Valid(raw):
		a.Error = "its answer is not JSON"
	default:
		a.Data = raw
	}
	return a
}

// under joins a path and query to a source's address, refusing a path that
// would leave it: a script reads below the address its owner gave, nowhere
// else on the host.
func under(base, p string, query map[string]any) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", errors.New("its address is not one CoDNA can read")
	}
	root := strings.TrimSuffix(u.Path, "/")
	if p = strings.TrimSpace(p); p != "" {
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		joined := path.Clean(root + p)
		if joined != root && !strings.HasPrefix(joined, root+"/") {
			return "", fmt.Errorf("the path %q leaves the address the source was given", p)
		}
		if strings.HasSuffix(p, "/") && !strings.HasSuffix(joined, "/") {
			joined += "/"
		}
		u.Path = joined
	}
	if len(query) > 0 {
		values := u.Query()
		for k, v := range query {
			switch v := v.(type) {
			case []any:
				for _, each := range v {
					values.Add(k, queryValue(each))
				}
			default:
				values.Set(k, queryValue(v))
			}
		}
		u.RawQuery = values.Encode()
	}
	return u.String(), nil
}

func queryValue(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		if v == float64(int64(v)) {
			return fmt.Sprintf("%d", int64(v))
		}
		return fmt.Sprintf("%g", v)
	default:
		raw, _ := json.Marshal(v)
		return string(raw)
	}
}

/* ---------------------------------------------------------- postgres -- */

// query reads a postgres source: one statement and its parameters, in a
// read-only transaction, at most MaxReadRows rows and MaxReadBytes of them.
// The read-only transaction is a second guard; the owner should still give
// the source a database user that can only read.
func (s *Service) query(ctx context.Context, t target, req ReadRequest, a Answer) Answer {
	if strings.TrimSpace(req.SQL) == "" {
		a.Error = "a postgres source is read with { sql, params }"
		return a
	}
	conn, err := s.connect(ctx, t.url)
	if err != nil {
		a.Error = err.Error()
		return a
	}
	defer conn.Close(context.Background())
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		a.Error = "it could not start a read-only transaction: " + pgMessage(err)
		return a
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	rows, err := tx.Query(ctx, req.SQL, params(req.Params)...)
	if err != nil {
		a.Error = pgMessage(err)
		return a
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	var buf bytes.Buffer
	buf.WriteByte('[')
	n := 0
	for rows.Next() {
		if n == MaxReadRows {
			a.Truncated = true
			break
		}
		values, err := rows.Values()
		if err != nil {
			a.Error = pgMessage(err)
			return a
		}
		row := make(map[string]any, len(values))
		for i, v := range values {
			row[string(fields[i].Name)] = jsonValue(v)
		}
		raw, err := json.Marshal(row)
		if err != nil {
			a.Error = "a row could not be turned into JSON"
			return a
		}
		if buf.Len()+len(raw)+2 > MaxReadBytes {
			a.Error = fmt.Sprintf("its rows came to more than %d MB", MaxReadBytes>>20)
			return a
		}
		if n > 0 {
			buf.WriteByte(',')
		}
		buf.Write(raw)
		n++
	}
	if err := rows.Err(); err != nil {
		a.Error = pgMessage(err)
		return a
	}
	buf.WriteByte(']')
	a.Rows, a.Bytes, a.count = buf.Bytes(), buf.Len(), n
	return a
}

// postgresParams are what a postgres source's URL may say after the "?". The
// rest of what libpq understands is kept out: `host`, `hostaddr` and `port`
// there name another server than the one the URL shows and the host list
// checked; `passfile`, `sslcert`, `sslkey`, `sslrootcert`, `service` and
// `servicefile` name files on the server CoDNA runs on.
var postgresParams = map[string]bool{
	"sslmode":           true,
	"connect_timeout":   true,
	"application_name":  true,
	"search_path":       true,
	"statement_timeout": true,
	"timezone":          true,
}

// checkPostgresParams refuses a URL that names its server anywhere but in the
// host part, once, or carries a parameter not in postgresParams.
func checkPostgresParams(u *url.URL) error {
	if strings.Contains(u.Host, ",") {
		return domain.Invalid("a postgres source's URL names one server")
	}
	for key := range u.Query() {
		if !postgresParams[strings.ToLower(key)] {
			allowed := make([]string, 0, len(postgresParams))
			for k := range postgresParams {
				allowed = append(allowed, k)
			}
			slices.Sort(allowed)
			return domain.Invalid("a postgres source's URL may set %s, and not %s", strings.Join(allowed, ", "), key)
		}
	}
	return nil
}

// connect opens a postgres source, through the same address guard as every
// other way out: only public addresses unless the instance allows private
// ones, checked once the name resolves.
func (s *Service) connect(ctx context.Context, dsn string) (*pgx.Conn, error) {
	// Checked when the connection was saved, and again here: one saved
	// before the check existed is not connected to as it stands.
	u, err := url.Parse(strings.TrimSpace(dsn))
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return nil, errors.New("its URL is not one CoDNA can connect to")
	}
	if err := checkPostgresParams(u); err != nil {
		return nil, errors.New(err.Error())
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("its URL is not one CoDNA can connect to")
	}
	// The server the URL shows, and no other: nothing from the environment
	// or a service file may have added one.
	if !strings.EqualFold(cfg.Host, u.Hostname()) || len(cfg.Fallbacks) > 1 {
		return nil, errors.New("its URL is not one CoDNA can connect to")
	}
	cfg.ConnectTimeout = 10 * time.Second
	cfg.RuntimeParams["application_name"] = "codna"
	allow := s.privateSources
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if allow {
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
	cfg.DialFunc = dialer.DialContext
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		var refused *refusedAddress
		if errors.As(err, &refused) {
			return nil, refused
		}
		return nil, errors.New("it could not be reached: " + pgMessage(err))
	}
	return conn, nil
}

// params turns a script's parameters, which came through JSON, into what the
// database expects: a whole number as an integer, not a float.
func params(in []any) []any {
	out := make([]any, len(in))
	for i, v := range in {
		if f, ok := v.(float64); ok && f == float64(int64(f)) {
			out[i] = int64(f)
			continue
		}
		out[i] = v
	}
	return out
}

// jsonValue is a column's value as JSON can carry it.
func jsonValue(v any) any {
	switch v := v.(type) {
	case [16]byte:
		return uuid.UUID(v).String()
	case []byte:
		return string(v)
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	}
	return v
}

// pgMessage is a database's refusal without the connection's details.
func pgMessage(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "ERROR: "); i >= 0 {
		msg = msg[i+len("ERROR: "):]
	}
	return domain.CutText(msg, 300)
}

/* ---------------------------------------------------------- a test -- */

// testRead tries a source once, for a test: an http source's address itself,
// a postgres source's connection and a read-only transaction.
func (s *Service) testRead(ctx context.Context, t target) (bool, string) {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	if t.kind == KindPostgres {
		a := s.query(ctx, t, ReadRequest{SQL: "select 1 as ok"}, Answer{})
		return a.Error == "", a.Error
	}
	// The address itself need not be what a script reads: an API often
	// answers 404 at its root. It is reached, and takes its header, unless it
	// refuses that (401, 403) or fails on its side.
	a := s.fetch(ctx, t, ReadRequest{}, Answer{})
	switch {
	case a.status == http.StatusUnauthorized || a.status == http.StatusForbidden:
		return false, fmt.Sprintf("it answered %d: it did not take the header it was given", a.status)
	case a.status >= 500:
		return false, a.Error
	case a.status > 0:
		return true, ""
	}
	return a.Error == "", a.Error
}
