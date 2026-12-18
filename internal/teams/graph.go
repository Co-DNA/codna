package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Graph is the little of Microsoft Graph the importer uses, signed in as the
// company's Entra app with the client-credentials grant. The app's secret is
// held here and sent nowhere but the tenant's token endpoint.
type Graph struct {
	tenant, clientID, secret string
	// loginURL and graphURL are Microsoft's; tests point them at a fake.
	loginURL, graphURL string
	http               *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

// GraphOption changes a Graph client.
type GraphOption func(*Graph)

// WithEndpoints points the client at other sign-in and Graph addresses, for
// tests.
func WithEndpoints(loginURL, graphURL string) GraphOption {
	return func(g *Graph) {
		g.loginURL, g.graphURL = strings.TrimRight(loginURL, "/"), strings.TrimRight(graphURL, "/")
	}
}

// WithHTTPClient sets the client requests go through.
func WithHTTPClient(c *http.Client) GraphOption { return func(g *Graph) { g.http = c } }

// NewGraph is a Graph client for one tenant's app.
func NewGraph(tenant, clientID, secret string, opts ...GraphOption) *Graph {
	g := &Graph{tenant: tenant, clientID: clientID, secret: secret,
		loginURL: "https://login.microsoftonline.com", graphURL: "https://graph.microsoft.com/v1.0",
		// No overall timeout: a recording's content takes as long as it takes.
		// Each call below bounds itself through its context instead.
		http: &http.Client{}}
	for _, o := range opts {
		o(g)
	}
	return g
}

// GraphError is a refusal from Microsoft, in its words.
type GraphError struct {
	Status  int
	Code    string
	Message string
}

func (e *GraphError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("Microsoft answered %d", e.Status)
	}
	return fmt.Sprintf("Microsoft answered %d (%s): %s", e.Status, e.Code, e.Message)
}

// isGone says whether Microsoft no longer recognises a delta link, which
// happens after it has gone unused for long: the list starts again, and the
// recordings already kept are not filed twice.
func isGone(err error) bool {
	var ge *GraphError
	return errors.As(err, &ge) && (ge.Status == http.StatusGone ||
		strings.EqualFold(ge.Code, "syncStateNotFound") || strings.EqualFold(ge.Code, "resyncRequired"))
}

// cannotAnswer says whether Microsoft failed to answer at all: a server error
// or a timeout, not a refusal. A saved delta link can come to time out on
// every ask while a fresh list for the same person answers.
func cannotAnswer(err error) bool {
	var ge *GraphError
	if errors.As(err, &ge) {
		return ge.Status >= 500
	}
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout()
}

func (g *Graph) accessToken(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.token != "" && time.Now().Before(g.expires) {
		return g.token, nil
	}
	form := url.Values{"client_id": {g.clientID}, "client_secret": {g.secret},
		"grant_type": {"client_credentials"}, "scope": {"https://graph.microsoft.com/.default"}}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		g.loginURL+"/"+url.PathEscape(g.tenant)+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := g.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("sign in to Microsoft: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body)
	if resp.StatusCode != http.StatusOK || body.AccessToken == "" {
		// The description names the tenant and the app, never the secret.
		msg := body.Description
		if i := strings.IndexAny(msg, "\r\n"); i >= 0 {
			msg = msg[:i]
		}
		return "", &GraphError{Status: resp.StatusCode, Code: body.Error, Message: msg}
	}
	g.token = body.AccessToken
	// A minute early, so a token never runs out in the middle of a call.
	g.expires = time.Now().Add(time.Duration(body.ExpiresIn)*time.Second - time.Minute)
	return g.token, nil
}

// get calls Graph and decodes its JSON answer into out.
func (g *Graph) get(ctx context.Context, target string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	resp, err := g.do(ctx, target)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

// do is an authorised GET whose answer was a success. An absolute target is
// taken as it is (a next or delta link); any other is under the Graph URL.
func (g *Graph) do(ctx context.Context, target string) (*http.Response, error) {
	tok, err := g.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(target, "https://") && !strings.HasPrefix(target, "http://") {
		target = g.graphURL + target
	}
	if err := g.ownURL(target); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := g.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ask Microsoft Graph: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body)
		if resp.StatusCode == http.StatusUnauthorized {
			g.mu.Lock()
			g.token = ""
			g.mu.Unlock()
		}
		return nil, &GraphError{Status: resp.StatusCode, Code: body.Error.Code, Message: body.Error.Message}
	}
	return resp, nil
}

// ownURL refuses to send the app's token anywhere but Graph: next and delta
// links, and a recording's content URL, come from Graph's answers, and are
// followed only while they stay on it. (A download Graph redirects elsewhere
// is followed by the HTTP client, which drops the token on the way.)
func (g *Graph) ownURL(target string) error {
	u, err := url.Parse(target)
	base, berr := url.Parse(g.graphURL)
	if err != nil || berr != nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) {
		return fmt.Errorf("teams: refusing to call %q, which is not Microsoft Graph", u.Redacted())
	}
	return nil
}

// User is a person as Microsoft knows them.
type User struct {
	ID                string `json:"id"`
	Mail              string `json:"mail"`
	UserPrincipalName string `json:"userPrincipalName"`
}

// UserByEmail finds someone by their sign-in name, or failing that by their
// mail address.
func (g *Graph) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := g.get(ctx, "/users/"+url.PathEscape(email)+"?$select=id,mail,userPrincipalName", &u)
	if err == nil && u.ID != "" {
		return u, nil
	}
	var ge *GraphError
	if err != nil && !(errors.As(err, &ge) && ge.Status == http.StatusNotFound) {
		return User{}, err
	}
	var found struct {
		Value []User `json:"value"`
	}
	q := url.Values{"$filter": {"mail eq '" + strings.ReplaceAll(email, "'", "''") + "'"},
		"$select": {"id,mail,userPrincipalName"}}
	if err := g.get(ctx, "/users?"+q.Encode(), &found); err != nil {
		return User{}, err
	}
	if len(found.Value) != 1 {
		return User{}, &GraphError{Status: http.StatusNotFound, Code: "notFound",
			Message: fmt.Sprintf("no Microsoft user has the address %s", email)}
	}
	return found.Value[0], nil
}

// Recording is one recording of a meeting, as Graph lists it.
type Recording struct {
	ID                  string     `json:"id"`
	MeetingID           string     `json:"meetingId"`
	CreatedDateTime     *time.Time `json:"createdDateTime"`
	EndDateTime         *time.Time `json:"endDateTime"`
	RecordingContentURL string     `json:"recordingContentUrl"`
	Removed             *struct {
		Reason string `json:"reason"`
	} `json:"@removed"`
	Organizer struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"meetingOrganizer"`
}

// Page is one page of a recordings list: Next to ask for more, or Delta, on
// the last, to ask later for only what is new.
type Page struct {
	Recordings []Recording `json:"value"`
	Next       string      `json:"@odata.nextLink"`
	Delta      string      `json:"@odata.deltaLink"`
}

// FirstRecordings is where a person's recordings list starts: every
// recording of a meeting they organised that Microsoft still keeps.
func FirstRecordings(msUserID string) string {
	id := url.PathEscape(msUserID)
	return "/users/" + id + "/onlineMeetings/getAllRecordings(meetingOrganizerUserId='" + id + "')/delta"
}

// Recordings is one page of a recordings list, from FirstRecordings or from
// a next or delta link Graph gave.
func (g *Graph) Recordings(ctx context.Context, link string) (Page, error) {
	var p Page
	err := g.get(ctx, link, &p)
	return p, err
}

// Subject is a meeting's subject, when the app may read meetings
// (OnlineMeetings.Read.All); "" when it may not, or the meeting has none.
func (g *Graph) Subject(ctx context.Context, msUserID, meetingID string) (string, error) {
	var m struct {
		Subject string `json:"subject"`
	}
	err := g.get(ctx, "/users/"+url.PathEscape(msUserID)+"/onlineMeetings/"+url.PathEscape(meetingID)+"?$select=subject", &m)
	return strings.TrimSpace(m.Subject), err
}

// Invited is someone a meeting's invitation names: their sign-in name, and
// their Microsoft user ID when they are a person Microsoft knows.
type Invited struct {
	Address  string // the sign-in name (UPN), lower-cased; "" when Graph gives none
	MsUserID string
}

// Invited is the people a meeting's invitation names, the organiser among
// them, as it stands now (OnlineMeetings.Read.All). Someone who joined
// without being invited is not on it, and someone invited who stayed away is.
func (g *Graph) Invited(ctx context.Context, msUserID, meetingID string) ([]Invited, error) {
	type participant struct {
		UPN      string `json:"upn"`
		Identity struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"identity"`
	}
	var m struct {
		Participants struct {
			Organizer participant   `json:"organizer"`
			Attendees []participant `json:"attendees"`
		} `json:"participants"`
	}
	err := g.get(ctx, "/users/"+url.PathEscape(msUserID)+"/onlineMeetings/"+url.PathEscape(meetingID)+"?$select=participants", &m)
	if err != nil {
		return nil, err
	}
	var out []Invited
	for _, p := range append([]participant{m.Participants.Organizer}, m.Participants.Attendees...) {
		in := Invited{Address: strings.ToLower(strings.TrimSpace(p.UPN)), MsUserID: strings.TrimSpace(p.Identity.User.ID)}
		if in.Address != "" || in.MsUserID != "" {
			out = append(out, in)
		}
	}
	return out, nil
}

// Content opens a recording's bytes. The caller closes it. A download cut
// short before the length Microsoft announced reads as an error, never as a
// shorter recording.
func (g *Graph) Content(ctx context.Context, contentURL string) (io.ReadCloser, error) {
	resp, err := g.do(ctx, contentURL)
	if err != nil {
		return nil, err
	}
	return &whole{ReadCloser: resp.Body, left: resp.ContentLength}, nil
}

// whole turns an early end into io.ErrUnexpectedEOF when the length is known.
type whole struct {
	io.ReadCloser
	left int64 // -1: not announced
}

func (w *whole) Read(p []byte) (int, error) {
	n, err := w.ReadCloser.Read(p)
	if w.left >= 0 {
		w.left -= int64(n)
		if errors.Is(err, io.EOF) && w.left > 0 {
			return n, io.ErrUnexpectedEOF
		}
	}
	return n, err
}
