package connection

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/version"
)

// A Jira connection (docs/adr/0047): a Jira Cloud site, read as a source
// that pages its own search, and called with transitions and comments when
// its owner lets scripts send POST. It keeps the site as its URL and the
// account's email and API token as a Basic Authorization header, which CoDNA
// builds itself; nobody reads either back. Its signed_in_as is the display
// name Jira gives the account, and a token Jira refuses (401) stops it until
// its owner gives it a new one.

// The Jira REST API paths CoDNA uses itself.
const (
	jiraMyself      = "/rest/api/3/myself"
	jiraSearch      = "/rest/api/3/search/jql"
	jiraCount       = "/rest/api/3/search/approximate-count"
	jiraPage        = 100 // the most issues Jira gives in one page
	jiraDefaultMax  = 1000
	jiraAuthHeader  = "Authorization"
	jiraRefusedText = "Jira refused its email and API token (401): its owner gives it a new token on the Connections page"
)

// jiraFields are what each row is flattened from, always asked for.
var jiraFields = []string{
	"summary", "project", "issuetype", "status", "priority", "assignee", "reporter",
	"labels", "created", "updated", "resolutiondate",
}

var jiraKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}-[0-9]{1,12}$`)

// jiraSite answers a Jira site as the https address it is kept as, from
// what a person typed: nexusge.atlassian.net, or a URL on it. Only the site
// is kept; every path CoDNA reads is beneath it.
func jiraSite(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", domain.Invalid("a Jira connection needs its site, such as your-team.atlassian.net")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return "", domain.Invalid("a Jira connection needs its site, such as your-team.atlassian.net")
	}
	if u.Scheme != "https" {
		return "", domain.Invalid("CoDNA reaches outside only over https")
	}
	return "https://" + strings.ToLower(u.Host), nil
}

// jiraHeader is the Authorization header an email and API token make.
func jiraHeader(email, token string) (string, error) {
	email, token = strings.TrimSpace(email), strings.TrimSpace(token)
	if email == "" || !strings.Contains(email, "@") || strings.ContainsAny(email, ": \t\r\n") {
		return "", domain.Invalid("a Jira connection needs the email of the Atlassian account its token belongs to")
	}
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", domain.Invalid("a Jira connection needs an API token, made at id.atlassian.com under Security, API tokens")
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(email+":"+token)), nil
}

// jiraCredentials reads the email and token back out of a kept header, for
// a change that gives only one of them. Never shown to anyone.
func jiraCredentials(header string) (email, token string) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(header, "Basic "))
	if err != nil {
		return "", ""
	}
	email, token, _ = strings.Cut(string(raw), ":")
	return email, token
}

// errJiraRefused is a token Jira would not take.
var errJiraRefused = errors.New(jiraRefusedText)

// jiraWho asks Jira whose account the header signs in as, and answers its
// display name.
func (s *Service) jiraWho(ctx context.Context, site, header string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	t := target{kind: KindJira, url: site, headerName: jiraAuthHeader, headerValue: header}
	raw, status, err := s.jiraDo(ctx, t, http.MethodGet, jiraMyself, nil)
	switch {
	case status == http.StatusUnauthorized:
		return "", errJiraRefused
	case err != nil:
		return "", err
	}
	var me struct {
		DisplayName  string `json:"displayName"`
		EmailAddress string `json:"emailAddress"`
	}
	if json.Unmarshal(raw, &me) != nil {
		return "", errors.New("it answered, but not as Jira does")
	}
	if me.DisplayName == "" {
		return me.EmailAddress, nil
	}
	return me.DisplayName, nil
}

// jiraDo sends one request to a Jira site, with its header, and answers what
// came back, at most MaxReadBytes, and why it will not do: anything but 2xx,
// an answer too long, or one that is not JSON.
func (s *Service) jiraDo(ctx context.Context, t target, method, p string, body any) ([]byte, int, error) {
	where, err := under(t.url, p, nil)
	if err != nil {
		return nil, 0, err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, where, reader)
	if err != nil {
		return nil, 0, errors.New("its address is not one CoDNA can read")
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", "CoDNA/"+version.Version)
	if reader != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set(t.headerName, t.headerValue)
	resp, err := s.reader.Do(r)
	if err != nil {
		var refused *refusedAddress
		if errors.As(err, &refused) {
			return nil, 0, refused
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, 0, fmt.Errorf("it did not answer within %s", ReadTimeout)
		}
		return nil, 0, errors.New("it could not be reached")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxReadBytes+1))
	if err != nil {
		return nil, resp.StatusCode, errors.New("its answer could not be read in full")
	}
	switch code := resp.StatusCode; {
	case code == http.StatusUnauthorized:
		return raw, code, errJiraRefused
	case code < 200 || code > 299:
		return raw, code, fmt.Errorf("Jira answered %d%s", code, jiraSaid(raw))
	case len(raw) > MaxReadBytes:
		return nil, code, fmt.Errorf("its answer was more than %d MB", MaxReadBytes>>20)
	case !json.Valid(raw):
		return nil, code, errors.New("its answer is not JSON")
	}
	return raw, resp.StatusCode, nil
}

// jiraSaid is what Jira said was wrong, from its errorMessages and errors,
// short: a JQL mistake is said there.
func jiraSaid(raw []byte) string {
	var e struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	said := slices.Clone(e.ErrorMessages)
	for k, v := range e.Errors {
		said = append(said, k+": "+v)
	}
	slices.Sort(said)
	if len(said) == 0 {
		return ""
	}
	return ": " + domain.CutText(strings.Join(said, "; "), 300)
}

/* --------------------------------------------------------------- reading -- */

// readJira reads a Jira source: its search, paged here, for { jql }, or any
// path beneath its site for { path, query }, as an http source is read. A
// token Jira refuses stops the connection, and its owner is told once.
func (s *Service) readJira(ctx context.Context, t target, req ReadRequest, a Answer) Answer {
	if strings.TrimSpace(req.JQL) == "" {
		if strings.TrimSpace(req.Path) == "" {
			a.Error = "a Jira source is read with { jql, fields, max }, or { path, query } for anything else beneath its site"
			return a
		}
		a = s.fetch(ctx, t, req, a)
		if a.status == http.StatusUnauthorized {
			a.Error = jiraRefusedText
		}
	} else {
		a = s.searchJira(ctx, t, req, a)
	}
	if a.Error == jiraRefusedText {
		s.jiraStop(ctx, a)
	}
	return a
}

// jiraStop marks a Jira connection whose token was refused as needing a new
// one, and tells its owner, once.
func (s *Service) jiraStop(ctx context.Context, a Answer) {
	_ = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.LockConnection(ctx, a.ID)
		if err != nil || row.NeedsSignin != nil {
			return err
		}
		reason := jiraRefusedText
		if err := q.SetNeedsSignin(ctx, sqlcgen.SetNeedsSigninParams{ID: row.ID, NeedsSignin: &reason}); err != nil {
			return err
		}
		return s.tellSignin(ctx, q, row, reason)
	})
}

// searchJira pages through Jira's search with nextPageToken, until Jira says
// it is the last page or max issues are read, and answers them as rows: the
// usual fields flattened, and fields as Jira sent them when the read named
// fields of its own. It is one read, within the read's time and size.
func (s *Service) searchJira(ctx context.Context, t target, req ReadRequest, a Answer) Answer {
	limit := req.Max
	switch {
	case limit <= 0:
		limit = jiraDefaultMax
	case limit > MaxReadRows:
		limit = MaxReadRows
	}
	fields := slices.Clone(jiraFields)
	for _, f := range req.Fields {
		if f = strings.TrimSpace(f); f != "" && !slices.Contains(fields, f) {
			fields = append(fields, f)
		}
	}
	keepFields := len(req.Fields) > 0

	rows := make([]map[string]any, 0, min(limit, jiraPage))
	size, token := 2, ""
	for {
		body := map[string]any{"jql": req.JQL, "fields": fields, "maxResults": min(jiraPage, limit-len(rows))}
		if token != "" {
			body["nextPageToken"] = token
		}
		raw, _, err := s.jiraDo(ctx, t, http.MethodPost, jiraSearch, body)
		if err != nil {
			a.Error = err.Error()
			return a
		}
		var page struct {
			Issues []struct {
				Key    string                     `json:"key"`
				Fields map[string]json.RawMessage `json:"fields"`
			} `json:"issues"`
			NextPageToken string `json:"nextPageToken"`
			IsLast        bool   `json:"isLast"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			a.Error = "its search answered, but not as Jira does"
			return a
		}
		for _, issue := range page.Issues {
			if len(rows) == limit {
				break
			}
			row := jiraRow(issue.Key, issue.Fields)
			if keepFields {
				row["fields"] = issue.Fields
			}
			one, _ := json.Marshal(row)
			if size += len(one) + 1; size > MaxReadBytes {
				a.Error = fmt.Sprintf("its issues came to more than %d MB: ask for fewer, or fewer fields", MaxReadBytes>>20)
				return a
			}
			rows = append(rows, row)
		}
		last := page.IsLast || page.NextPageToken == "" || len(page.Issues) == 0
		if last {
			break
		}
		if len(rows) >= limit {
			a.Truncated = true
			break
		}
		token = page.NextPageToken
	}
	total := len(rows)
	if a.Truncated {
		// Jira's search no longer counts; its approximate count does.
		total = -1
		if raw, _, err := s.jiraDo(ctx, t, http.MethodPost, jiraCount, map[string]any{"jql": req.JQL}); err == nil {
			var c struct {
				Count *int `json:"count"`
			}
			if json.Unmarshal(raw, &c) == nil && c.Count != nil {
				total = *c.Count
			}
		}
	}
	if total >= 0 {
		a.Total = &total
	}
	out, err := json.Marshal(rows)
	if err != nil {
		a.Error = "its issues could not be turned into JSON"
		return a
	}
	a.Rows, a.Bytes = out, len(out)
	return a
}

// jiraRow flattens an issue's usual fields: names, not objects, and dates
// as YYYY-MM-DD.
func jiraRow(key string, f map[string]json.RawMessage) map[string]any {
	text := func(name string) string {
		var s string
		_ = json.Unmarshal(f[name], &s)
		return s
	}
	named := func(name, prop string) string {
		var o map[string]any
		_ = json.Unmarshal(f[name], &o)
		s, _ := o[prop].(string)
		return s
	}
	day := func(name string) string {
		if s := text(name); len(s) >= 10 {
			return s[:10]
		}
		return ""
	}
	var status struct {
		Name     string `json:"name"`
		Category struct {
			Name string `json:"name"`
		} `json:"statusCategory"`
	}
	_ = json.Unmarshal(f["status"], &status)
	var labels []string
	_ = json.Unmarshal(f["labels"], &labels)
	return map[string]any{
		"key": key, "summary": text("summary"), "project": named("project", "key"),
		"type": named("issuetype", "name"), "status": status.Name, "category": status.Category.Name,
		"priority": named("priority", "name"), "assignee": named("assignee", "displayName"),
		"reporter": named("reporter", "displayName"), "labels": strings.Join(labels, ", "),
		"created": day("created"), "updated": day("updated"), "resolved": day("resolutiondate"),
	}
}

/* --------------------------------------------------------------- calling -- */

// jiraCall is a script's call to a Jira connection as it will be made: a
// transition by the status it moves to, or a comment, each a POST; or any
// { method, path, body } beneath its site, as an http connection is called.
// ok is false when the request is neither shorthand.
func jiraCall(request json.RawMessage) (CallRequest, string, bool) {
	var short struct {
		Transition *struct {
			Key string `json:"key"`
			To  string `json:"to"`
		} `json:"transition"`
		Comment *struct {
			Key  string `json:"key"`
			Body string `json:"body"`
		} `json:"comment"`
	}
	if json.Unmarshal(request, &short) != nil || (short.Transition == nil && short.Comment == nil) {
		return CallRequest{}, "", false
	}
	switch {
	case short.Transition != nil && short.Comment != nil:
		return CallRequest{}, "a call to Jira is a transition or a comment, not both", true
	case short.Transition != nil:
		key, to := strings.ToUpper(strings.TrimSpace(short.Transition.Key)), strings.TrimSpace(short.Transition.To)
		if !jiraKeyRe.MatchString(key) || to == "" {
			return CallRequest{}, "a transition is { key: 'ABC-123', to: 'the status it moves to' }", true
		}
		body, _ := json.Marshal(map[string]any{"transition": map[string]string{"to": to}})
		return CallRequest{Method: http.MethodPost, Path: "/rest/api/3/issue/" + key + "/transitions", Body: body}, "", true
	default:
		key, text := strings.ToUpper(strings.TrimSpace(short.Comment.Key)), strings.TrimSpace(short.Comment.Body)
		if !jiraKeyRe.MatchString(key) || text == "" {
			return CallRequest{}, "a comment is { key: 'ABC-123', body: 'what it says' }", true
		}
		body, _ := json.Marshal(map[string]any{"body": jiraDoc(text)})
		return CallRequest{Method: http.MethodPost, Path: "/rest/api/3/issue/" + key + "/comment", Body: body}, "", true
	}
}

// jiraDoc is text as the document Jira's API takes: a paragraph for each
// part between blank lines, its single line breaks kept.
func jiraDoc(text string) map[string]any {
	var paras []any
	for _, part := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		var content []any
		for i, line := range strings.Split(part, "\n") {
			if i > 0 {
				content = append(content, map[string]any{"type": "hardBreak"})
			}
			if line != "" {
				content = append(content, map[string]any{"type": "text", "text": line})
			}
		}
		paras = append(paras, map[string]any{"type": "paragraph", "content": content})
	}
	return map[string]any{"type": "doc", "version": 1, "content": paras}
}

var jiraTransitionPath = regexp.MustCompile(`^/rest/api/3/issue/([A-Z][A-Z0-9_]*-[0-9]+)/transitions$`)

// resolveTransition turns a transition call's status name into the id of
// the transition that reaches it from where the issue is now, asked of
// Jira as the call is made: ids differ from project to project. A call with
// an id of its own, or to anything else, goes as it is.
func (s *Service) resolveTransition(ctx context.Context, t target, p string, payload []byte) ([]byte, *failure) {
	m := jiraTransitionPath.FindStringSubmatch(p)
	if m == nil {
		return payload, nil
	}
	var asked struct {
		Transition struct {
			ID string `json:"id"`
			To string `json:"to"`
		} `json:"transition"`
	}
	if json.Unmarshal(payload, &asked) != nil || asked.Transition.ID != "" || asked.Transition.To == "" {
		return payload, nil
	}
	raw, status, err := s.jiraDo(ctx, t, http.MethodGet, p, nil)
	if err != nil {
		f := &failure{reason: "Jira would not say where " + m[1] + " can move: " + err.Error()}
		f.retry = status == 0 || status == http.StatusTooManyRequests || status >= 500
		return nil, f
	}
	var got struct {
		Transitions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			To   struct {
				Name string `json:"name"`
			} `json:"to"`
		} `json:"transitions"`
	}
	if json.Unmarshal(raw, &got) != nil {
		return nil, &failure{reason: "Jira's transitions for " + m[1] + " are not as Jira gives them"}
	}
	id := ""
	// The status it moves to, and failing that a transition so named.
	for _, tr := range got.Transitions {
		if strings.EqualFold(tr.To.Name, asked.Transition.To) {
			id = tr.ID
			break
		}
	}
	for _, tr := range got.Transitions {
		if id == "" && strings.EqualFold(tr.Name, asked.Transition.To) {
			id = tr.ID
		}
	}
	if id == "" {
		can := make([]string, 0, len(got.Transitions))
		for _, tr := range got.Transitions {
			can = append(can, tr.To.Name)
		}
		where := "nowhere"
		if len(can) > 0 {
			where = strings.Join(can, ", ")
		}
		return nil, &failure{reason: fmt.Sprintf("%s cannot move to %q from where it is; it can move to %s", m[1], asked.Transition.To, where)}
	}
	out, _ := json.Marshal(map[string]any{"transition": map[string]string{"id": id}})
	return out, nil
}

/* ----------------------------------------------------------------- a test -- */

// testJira asks Jira whose account a connection signs in as. A token it
// takes keeps that name as the connection's signed_in_as and starts it again
// if it had stopped; one it refuses stops it.
func (s *Service) testJira(ctx context.Context, row sqlcgen.Connection) (TestResult, error) {
	site, err := s.box.Open(row.UrlSealed)
	if err != nil {
		return TestResult{}, domain.Invalid("the connection's secrets did not open: %s", err.Error())
	}
	basic, err := s.box.Open(row.HeaderSealed)
	if err != nil {
		return TestResult{}, domain.Invalid("the connection's secrets did not open: %s", err.Error())
	}
	account, err := s.jiraWho(ctx, string(site), string(basic))
	switch {
	case errors.Is(err, errJiraRefused):
		reason := jiraRefusedText
		if err := s.store.SetNeedsSignin(ctx, sqlcgen.SetNeedsSigninParams{ID: row.ID, NeedsSignin: &reason}); err != nil {
			return TestResult{}, fmt.Errorf("stop the connection: %w", err)
		}
		return TestResult{Reason: reason}, nil
	case err != nil:
		return TestResult{Reason: err.Error()}, nil
	}
	if err := s.store.SetConnectionTokens(ctx, sqlcgen.SetConnectionTokensParams{
		ID: row.ID, HeaderSealed: row.HeaderSealed, OauthAccount: optional(account),
	}); err != nil {
		return TestResult{}, fmt.Errorf("keep whose account it is: %w", err)
	}
	return TestResult{Delivered: true, SignedInAs: account}, nil
}
