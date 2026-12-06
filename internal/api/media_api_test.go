package api_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/sharing"
)

// studio is a service on this machine that keeps what it is sent.
type studio struct {
	mu     sync.Mutex
	bodies []string
	paths  []string
}

func (s *studio) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	s.bodies = append(s.bodies, string(body))
	s.paths = append(s.paths, r.URL.RequestURI())
	// It says back what it was given, as some services do, once as it came
	// and once as PHP writes JSON, with its slashes escaped.
	w.Header().Set("Content-Type", "application/json")
	escaped := strings.ReplaceAll(string(body), "/", `\/`)
	_, _ = w.Write([]byte(`{"echo":` + string(body) + `,"php":` + strconv.Quote(escaped) + `}`))
}

// A script hands a recording to a connection by a media link (adr/0055). It
// is given a stand-in; the call carries a real link, made as it is made; the
// link answers with the recording, in ranges, while it lasts and its owner can
// still read the page; and every use is on the run's record. The link is
// nowhere in what is kept, nor in the log.
func TestAMediaLinkHandsARecordingToAConnection(t *testing.T) {
	var rec *recording.Service
	var cfg api.Config
	var logged bytes.Buffer
	got := &studio{}
	svc := httptest.NewTLSServer(got)
	t.Cleanup(svc.Close)
	client := svc.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	conns := connection.New(st, testBox, connection.WithPublicURL("http://codna.test"),
		connection.WithPrivateSources(true), connection.TestReader(client))
	setup(t, withRecordings(t, nil, &rec), func(c *api.Config) {
		c.Connections = conns
		cfg = *c
		cfg.Logger = slog.New(slog.NewTextHandler(&logged, nil))
	})
	media := httptest.NewServer(api.New(cfg).MediaRoutes())
	t.Cleanup(media.Close)

	ctx := context.Background()
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := conns.SetCapability(ctx, mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := conns.SetPolicy(ctx, mgmt, connection.PolicyChange{Members: &yes}); err != nil {
		t.Fatal(err)
	}
	dana := makeUser(t, "dana@acme.test", "Dana", testPassword)
	sam := makeUser(t, "sam@acme.test", "Sam", testPassword)
	if _, err := conns.Create(ctx, dana, connection.Input{
		Name: "studio", Kind: connection.KindHTTP, URL: svc.URL + "/v1", Methods: []string{"POST"},
	}); err != nil {
		t.Fatal(err)
	}
	wav := wavBytes(4000)
	intro, err := rec.Upload(ctx, dana, "intro.wav", "Intro", bytes.NewReader(wav))
	if err != nil {
		t.Fatal(err)
	}
	docs := document.New(st)
	if _, err := docs.Create(ctx, dana, document.CreateInput{Space: domain.SpaceWiki, Title: "Plain", Content: "# Plain\n"}); err != nil {
		t.Fatal(err)
	}

	rt := sandbox.NewQuickJS()
	automations := automation.NewService(st, rt)
	runner := automation.NewRunner(st, docs, sharing.New(st), authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), automation.WithConnections(conns),
		automation.WithPublicURL("http://codna.test"))
	a, err := automations.Create(ctx, dana, automation.Input{
		Name: "make the lesson", Kind: automation.KindSchedule, Schedule: "0 9 * * *", Enabled: true,
		Script: `export default function ({ codna, actions }) {
  const link = codna.mediaLink('` + intro.Address + `', { expires: '2h' })
  actions.log('plain: ' + codna.mediaLink('wiki:plain') + ', missing: ' + codna.mediaLink('wiki:nothing') +
    ', for sam: ' + codna.mediaLink('` + intro.Address + `', { as: { id: '` + sam.ID.String() + `' } }) +
    ', for dana: ' + (codna.mediaLink('` + intro.Address + `', { as: '` + dana.ID.String() + `', expires: '2h' }) === link))
  actions.call('studio', { method: 'POST', path: '/jobs', query: { src: link }, body: { video: link, said: 'see ' + link } })
  actions.write({ into: 'output:leak', title: 'Leak', content: link })
  actions.call('studio', { method: 'POST', path: '/jobs', body: { video: link }, headers: { 'X-Src': link } })
  actions.call('studio', { method: 'POST', path: '/jobs', body: { video: 'codna-media-000000000000000000000000-01' } })
  actions.call('studio', { method: 'POST', path: '/jobs', body: {} }, { then: { link: link } })
  actions.write({ into: 'output:passed', title: 'Passed on', content: 'it said http:\\/\\/codna.test\\/media\\/abc' })
  actions.call('studio', { method: 'POST', path: '/jobs', body: { video: 'http://codna.test/media/abc' } })
}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := runner.Run(ctx, a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || len(run.Actions) != 7 {
		t.Fatalf("run = %s %s %+v", run.Status, run.Error, run.Actions)
	}
	if run.Logs != "plain: null, missing: null, for sam: null, for dana: true" {
		t.Errorf("a page that holds no recording, none at all, or one the person asking cannot read, is not linked: %q", run.Logs)
	}
	refused := map[int]string{1: "only in a call's body or query", 2: "not a header", 3: "this run did not make", 4: "then holds one",
		5: "an API passed back", 6: "an API passed back"}
	for i, want := range refused {
		if run.Actions[i].Applied || !strings.Contains(run.Actions[i].Reason, want) {
			t.Errorf("action %d (%s): applied %v, reason %q, want refused for %q", i, run.Actions[i].Type, run.Actions[i].Applied, run.Actions[i].Reason, want)
		}
	}
	if !run.Actions[0].Applied {
		t.Fatalf("the call was refused: %s", run.Actions[0].Reason)
	}

	w := outbox.New(st, []outbox.Consumer{connection.NewDeliverer(st, conns)},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	if _, err := w.DrainOnce(ctx); err != nil {
		t.Fatal(err)
	}
	got.mu.Lock()
	if len(got.bodies) != 1 {
		got.mu.Unlock()
		t.Fatalf("the studio was called %d times", len(got.bodies))
	}
	body, path := got.bodies[0], got.paths[0]
	got.mu.Unlock()
	linkRe := regexp.MustCompile(`http://codna\.test/media/([A-Za-z0-9_-]{43})`)
	found := linkRe.FindAllStringSubmatch(body, -1)
	if len(found) != 2 || found[0][1] != found[1][1] {
		t.Fatalf("the body carried %d links, want the same one twice: %s", len(found), body)
	}
	token := found[0][1]
	if !strings.Contains(path, "src=http%3A%2F%2Fcodna.test%2Fmedia%2F"+token) {
		t.Errorf("the query carried no link: %s", path)
	}
	if strings.Contains(body, "codna-media-") {
		t.Errorf("a stand-in was sent: %s", body)
	}

	get := func(method, rng string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, media.URL+"/media/"+token, nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	res := get("GET", "bytes=0-9")
	part, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusPartialContent || !bytes.Equal(part, wav[:10]) {
		t.Fatalf("a range = %d %q", res.StatusCode, part)
	}
	if res = get("HEAD", ""); res.StatusCode != http.StatusOK || res.ContentLength != int64(len(wav)) {
		t.Fatalf("HEAD = %d, %d bytes", res.StatusCode, res.ContentLength)
	}
	if res.Header.Get("Content-Disposition") == "" || res.Header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("headers = %v", res.Header)
	}
	if res = get("GET", ""); res.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d", res.StatusCode)
	}
	whole, _ := io.ReadAll(res.Body)
	if !bytes.Equal(whole, wav) {
		t.Fatalf("the recording came back as %d bytes, want %d", len(whole), len(wav))
	}
	// A token not made is no link; nor is anything but GET or HEAD.
	req, _ := http.NewRequest("GET", media.URL+"/media/"+strings.Repeat("A", 43), nil)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusNotFound {
		t.Fatalf("a made-up token = %v %v", res, err)
	}
	if res, err := http.Post(media.URL+"/media/"+token, "text/plain", nil); err != nil || res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("a POST = %v %v", res, err)
	}

	// The record: the call kept with its stand-in, the link with its uses,
	// and the studio's echo with the stand-in in place of the link.
	runs, err := automations.Runs(ctx, dana, a.ID, 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %v %v", runs, err)
	}
	call := runs[0].Actions[0]
	if strings.Contains(string(call.Payload), token) || !strings.Contains(string(call.Payload), "codna-media-") {
		t.Errorf("the call's record = %s", call.Payload)
	}
	if call.Delivery == nil || len(call.Delivery.Links) != 1 {
		t.Fatalf("delivery = %+v", call.Delivery)
	}
	link := call.Delivery.Links[0]
	if link.Page != intro.Address || link.Uses != 3 || len(link.Latest) != 3 || link.Latest[2].Range != "bytes=0-9" || link.Latest[2].Status != http.StatusPartialContent {
		t.Errorf("link = %+v", link)
	}
	if d := link.Expires.Sub(link.Made); d < 119*time.Minute || d > 121*time.Minute {
		t.Errorf("the link lasts %s, want two hours", d)
	}
	if strings.Contains(call.Delivery.Answer, token) || !strings.Contains(call.Delivery.Answer, `\\/media\\/codna-media-`) {
		t.Errorf("the studio's echo keeps the link, or lost its stand-in: %s", call.Delivery.Answer)
	}
	if strings.Contains(logged.String(), token) {
		t.Errorf("the log holds the link: %s", logged.String())
	}

	// The page shared and then made unreadable to its owner: dana deletes
	// it, and the link answers as no link.
	if _, err := docs.Get(ctx, sam, intro.Address); err == nil {
		t.Fatal("sam can read dana's recording")
	}
	if err := docs.Delete(ctx, dana, intro.Address); err != nil {
		t.Fatal(err)
	}
	if res = get("GET", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("after the page went = %d", res.StatusCode)
	}
	if _, err := docs.Restore(ctx, dana, intro.Document.String()); err != nil {
		t.Fatal(err)
	}
	if res = get("GET", "bytes=0-0"); res.StatusCode != http.StatusPartialContent {
		t.Fatalf("restored = %d", res.StatusCode)
	}
	// Run out: no link.
	if _, err := st.Pool().Exec(ctx, `UPDATE media_links SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if res = get("GET", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("expired = %d", res.StatusCode)
	}
	// Connections switched off: no link either.
	if _, err := st.Pool().Exec(ctx, `UPDATE media_links SET expires_at = now() + interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	if _, err := conns.SetCapability(ctx, mgmt, connection.CapConnections, false); err != nil {
		t.Fatal(err)
	}
	if res = get("GET", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("connections off = %d", res.StatusCode)
	}
}
