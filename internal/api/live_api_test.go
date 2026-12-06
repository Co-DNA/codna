package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/live"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// setupLive is setup with live updates on: a hub listening until the test
// ends, and the server streaming from it.
func setupLive(t *testing.T) (*live.Hub, context.CancelFunc) {
	t.Helper()
	hub := live.New(st, live.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	setup(t, func(c *api.Config) { c.Live = hub })
	ctx, stop := context.WithCancel(context.Background())
	go hub.Run(ctx)
	t.Cleanup(func() {
		stop()
		<-hub.Done()
	})
	select {
	case <-hub.Listening():
	case <-time.After(5 * time.Second):
		t.Fatal("the hub never started listening")
	}
	return hub, stop
}

// stream is one open GET /api/me/live, read as a browser would: each
// `event: changed` arrives on heard as its "what", and each `event: document`
// as "document v<version>" or "document gone".
type stream struct {
	heard chan string
	ended chan struct{}
}

func openStream(t *testing.T, c *client) *stream {
	t.Helper()
	return openStreamAt(t, c, "/api/me/live")
}

func openStreamAt(t *testing.T, c *client, path string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("live: status %d", resp.StatusCode)
	}
	for header, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no",
	} {
		if got := resp.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}

	s := &stream{heard: make(chan string, 16), ended: make(chan struct{})}
	go func() {
		defer close(s.ended)
		defer resp.Body.Close()
		lines := bufio.NewScanner(resp.Body)
		var event, data string
		for lines.Scan() {
			line := lines.Text()
			switch {
			case line == "":
				switch event {
				case "changed":
					var body struct {
						What string `json:"what"`
					}
					if err := json.Unmarshal([]byte(data), &body); err != nil {
						s.heard <- "unreadable: " + data
					} else {
						s.heard <- body.What
					}
				case "document":
					var body struct {
						Version int  `json:"version"`
						Gone    bool `json:"gone"`
					}
					switch err := json.Unmarshal([]byte(data), &body); {
					case err != nil:
						s.heard <- "unreadable: " + data
					case body.Gone:
						s.heard <- "document gone"
					default:
						s.heard <- fmt.Sprintf("document v%d", body.Version)
					}
				}
				event, data = "", ""
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return s
}

// hears waits until a stream has heard every one of want, in any order:
// what one transaction changed can arrive as one event or several.
func (s *stream) hears(t *testing.T, who string, want ...string) {
	t.Helper()
	missing := map[string]bool{}
	for _, w := range want {
		missing[w] = true
	}
	deadline := time.After(5 * time.Second)
	for len(missing) > 0 {
		select {
		case what := <-s.heard:
			delete(missing, what)
		case <-deadline:
			t.Fatalf("%s did not hear %v", who, slices.Sorted(maps.Keys(missing)))
		}
	}
}

// hearsOnlyThe proves a stream was told nothing before: a notification of its
// own is raised, and the first thing it hears must be that. Signals arrive in
// the order their transactions committed, so anything earlier comes first.
func (s *stream) hearsOnlyThe(t *testing.T, who string, id uuid.UUID) {
	t.Helper()
	if _, err := st.CreateNotification(context.Background(), sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: id, Type: "test.sentinel", SubjectType: "test",
		Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case what := <-s.heard:
		if what != live.Inbox {
			t.Fatalf("%s heard %q before its own notification", who, what)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not hear its own notification", who)
	}
}

func meID(t *testing.T, c *client) uuid.UUID {
	t.Helper()
	_, body := c.do("GET", "/api/auth/me", nil)
	id, err := uuid.Parse(body["user"].(map[string]any)["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func share(t *testing.T, c *client, doc, recipient string) {
	t.Helper()
	if status, body := c.do("POST", "/api/share", map[string]any{
		"documents": []string{doc}, "recipient": recipient,
	}); status != http.StatusOK {
		t.Fatalf("share with %s: %d %v", recipient, status, body)
	}
}

func TestLiveTellsThePersonAShareIsForAndNobodyElse(t *testing.T) {
	setupLive(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")
	ana := personClient(t, "ana@codna.test", "Ana")
	toDana, toAna := openStream(t, dana), openStream(t, ana)

	doc := writeDoc(t, owner, "Runbook")
	share(t, owner, doc, "dana@codna.test")
	// What she can see, and the notification saying so.
	toDana.hears(t, "dana", live.Access, live.Inbox)
	toAna.hearsOnlyThe(t, "ana", meID(t, ana))

	t.Run("and taking it away", func(t *testing.T) {
		status, body := owner.do("DELETE", "/api/documents/"+doc+"/access?principal=dana@codna.test", nil)
		if status != http.StatusNoContent {
			t.Fatalf("revoke: %d %v", status, body)
		}
		toDana.hears(t, "dana", live.Access)
	})

	t.Run("and nothing to somebody signed out", func(t *testing.T) {
		if status, _ := newClient(t).do("GET", "/api/me/live", nil); status != http.StatusUnauthorized {
			t.Errorf("anonymous: status %d, want 401", status)
		}
	})
}

func TestLiveTellsAGroupsMembers(t *testing.T) {
	setupLive(t)
	console := managementClient(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")
	ana := personClient(t, "ana@codna.test", "Ana")
	toDana, toAna := openStream(t, dana), openStream(t, ana)

	group := createGroup(t, console, "Ops")
	if status, body := console.do("POST", "/api/groups/"+group+"/members", map[string]string{"user": "dana@codna.test"}); status != http.StatusCreated {
		t.Fatalf("add member: %d %v", status, body)
	}
	toDana.hears(t, "dana, told she joined", live.Inbox)

	share(t, owner, writeDoc(t, owner, "Runbook"), "group:ops")
	toDana.hears(t, "dana, in the group", live.Access)
	toAna.hearsOnlyThe(t, "ana, outside it", meID(t, ana))
}

func TestLiveTellsEveryoneOfAShareWithEveryone(t *testing.T) {
	setupLive(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")
	ana := personClient(t, "ana@codna.test", "Ana")
	toDana, toAna := openStream(t, dana), openStream(t, ana)

	share(t, owner, writeDoc(t, owner, "Handbook"), "everyone")
	toDana.hears(t, "dana", live.Access)
	toAna.hears(t, "ana", live.Access)
}

func TestLiveTellsANotificationsRecipient(t *testing.T) {
	setupLive(t)
	dana := personClient(t, "dana@codna.test", "Dana")
	ana := personClient(t, "ana@codna.test", "Ana")
	toDana, toAna := openStream(t, dana), openStream(t, ana)

	toDana.hearsOnlyThe(t, "dana", meID(t, dana))
	toAna.hearsOnlyThe(t, "ana", meID(t, ana))

	// Reading it in one tab is heard in the others.
	if status, _ := dana.do("POST", "/api/me/notifications/read", nil); status != http.StatusNoContent {
		t.Fatalf("read all: %d", status)
	}
	toDana.hears(t, "dana, having read it", live.Inbox)
}

// The stream holds a goroutine and a place in the hub until its request
// ends; both have to go when it does.
func TestLiveEndsWithItsRequest(t *testing.T) {
	hub, _ := setupLive(t)
	dana := personClient(t, "dana@codna.test", "Dana")
	base, _ := url.Parse(srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequestWithContext(ctx, "GET", "/api/me/live", nil)
	for _, c := range dana.http.Jar.Cookies(base) {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.Config.Handler.ServeHTTP(rec, req)
	}()

	waitFor(t, "the stream to subscribe", func() bool { return hub.Subscribers() == 1 })
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream outlived its request")
	}
	if n := hub.Subscribers(); n != 0 {
		t.Errorf("subscribers after the request = %d, want 0", n)
	}
	if body := rec.Body.String(); !strings.HasPrefix(body, "retry: 2000\n: open\n\n") {
		t.Errorf("the stream began %q; want a retry and a comment at once, for proxies to pass on", body)
	}
}

// A server shutting down waits for its connections to go idle, and a stream
// never does: stopping the hub has to end every stream.
func TestLiveEndsWhenTheHubStops(t *testing.T) {
	_, stop := setupLive(t)
	toDana := openStream(t, personClient(t, "dana@codna.test", "Dana"))
	stop()
	select {
	case <-toDana.ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream outlived the hub")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A page being edited hears which version is current: once as it opens, and
// again when someone else saves. Whoever cannot read the page is told it is
// gone, once, and nothing after -- not even when it changes, which would say
// when a page they may not see is being worked on.
func TestLiveSaysWhichVersionOfAWatchedPageIsCurrent(t *testing.T) {
	setupLive(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")
	ana := personClient(t, "ana@codna.test", "Ana")
	doc := writeDoc(t, owner, "Runbook")
	if status, body := owner.do("POST", "/api/share", map[string]any{
		"documents": []string{doc}, "recipient": "dana@codna.test", "permission": "write",
	}); status != http.StatusOK {
		t.Fatalf("share: %d %v", status, body)
	}

	toDana := openStreamAt(t, dana, "/api/me/live?watch="+doc)
	toDana.hears(t, "dana, as it opens", "document v1")
	toAna := openStreamAt(t, ana, "/api/me/live?watch="+doc)
	toAna.hears(t, "ana, who cannot read it", "document gone")

	edit := func(c *client, content string) {
		t.Helper()
		if status, body := c.do("PATCH", "/api/documents/"+doc, map[string]any{"content": content}); status != http.StatusOK {
			t.Fatalf("edit: %d %v", status, body)
		}
	}
	edit(owner, "# Runbook\n\nStep one.\n")
	toDana.hears(t, "dana, after the owner saves", "document v2")
	toAna.hearsOnlyThe(t, "ana", meID(t, ana))

	t.Run("and that it is gone once it is not hers to read", func(t *testing.T) {
		if status, body := owner.do("DELETE", "/api/documents/"+doc+"/access?principal=dana@codna.test", nil); status != http.StatusNoContent {
			t.Fatalf("revoke: %d %v", status, body)
		}
		toDana.hears(t, "dana, unshared", live.Access)
		edit(owner, "# Runbook\n\nStep two.\n")
		toDana.hears(t, "dana, at the next save", "document gone")
		edit(owner, "# Runbook\n\nStep three.\n")
		toDana.hearsOnlyThe(t, "dana, after", meID(t, dana))
	})

	t.Run("and a watch that is not a document id is refused", func(t *testing.T) {
		if status, _ := dana.do("GET", "/api/me/live?watch=runbook", nil); status != http.StatusBadRequest {
			t.Errorf("status %d, want 400", status)
		}
	})
}
