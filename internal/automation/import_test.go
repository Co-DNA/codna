package automation_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/storage"
)

func wavOf(n int) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+n))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(n))
	for i := 0; i < n; i++ {
		b.WriteByte(byte(i * 3))
	}
	return b.Bytes()
}

// A script brings a file back from a connection as a recording (adr/0055):
// fetched after the run with the connection's credential, kept as an upload
// is, in the raw folder it named, with its title and tags, private to the
// automation's owner and marked with the connection; and the page made is
// handed to its next step. What is not audio or video, or is refused, makes
// nothing; what did not arrive is tried again.
func TestAnImportBringsAFileBackAsARecording(t *testing.T) {
	reset(t)
	wav := wavOf(3000)
	var mu sync.Mutex
	asked := map[string]int{}
	var auth []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path]++
		n := asked[r.URL.Path]
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/jobs/1/video":
			w.Header().Set("Content-Type", "audio/wav")
			w.Header().Set("Content-Disposition", `attachment; filename="lesson-4.wav"`)
			_, _ = w.Write(wav)
		case "/v1/jobs/2/video":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html>not yet</html>")
		case "/v1/jobs/3/video":
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(wav)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	box, err := secrets.New(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	conns := connection.New(st, box, connection.WithPrivateSources(true), connection.TestReader(client))
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := conns.SetPolicy(ctx(), mgmt, connection.PolicyChange{Members: &yes}); err != nil {
		t.Fatal(err)
	}
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	if _, err := conns.Create(ctx(), dana, connection.Input{
		Name: "studio", Kind: connection.KindHTTP, URL: srv.URL + "/v1",
		HeaderName: "Authorization", HeaderValue: "Bearer st0k",
	}); err != nil {
		t.Fatal(err)
	}
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recordings := recording.New(st, ingest.New(st, blobs), blobs)
	importer := connection.NewImporter(st, conns,
		func(ctx context.Context, owner uuid.UUID, in connection.Filing, body io.Reader) (connection.Filed, error) {
			actor, err := authSvc.ActorByID(ctx, owner)
			if err != nil {
				return connection.Filed{}, domain.ErrNotFound
			}
			got, err := recordings.Imported(ctx, actor, recording.Import{
				Filename: in.Filename, Title: in.Title, Into: in.Into, Tags: in.Tags, Connection: in.Connection,
			}, body)
			if err != nil {
				return connection.Filed{}, err
			}
			if got.Document == nil {
				return connection.Filed{}, errors.New("no page")
			}
			return connection.Filed{Document: *got.Document, Address: got.Address, Bytes: got.Bytes}, nil
		},
		connection.ImporterLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		connection.ImporterWait(func(int32) time.Duration { return 0 }))
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))), automation.WithConnections(conns))

	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export default function ({ event, actions }) {
  if (event.type === 'call.answered') {
    actions.log('lesson ' + event.then.lesson + ' is ' + event.answer.address + ', ' + event.answer.bytes + ' bytes, ' + event.answer.status)
    return
  }
  actions.import('studio', { path: '/jobs/1/video', into: 'raw:video-studio/lessons', title: 'Lesson 4', tags: ['lesson', 'Georgian'] }, { then: { lesson: 4 } })
  actions.import('studio', { path: '/jobs/2/video' })
  actions.import('studio', { path: '/jobs/3/video', into: 'video-studio/lessons' })
  actions.import('studio', { path: '/jobs/4/video' }, { then: { lesson: 5 } })
  actions.import('studio', { path: '/jobs/5/video', into: 'wiki:lessons' })
  actions.import('studio', { path: '/../../etc/passwd' })
}`})
	run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automation.StatusOK || len(run.Actions) != 6 {
		t.Fatalf("run = %s %s %+v", run.Status, run.Error, run.Actions)
	}
	for i := 0; i < 4; i++ {
		if !run.Actions[i].Applied {
			t.Fatalf("import %d refused: %s", i, run.Actions[i].Reason)
		}
	}
	if run.Actions[4].Applied || !strings.Contains(run.Actions[4].Reason, "into raw") {
		t.Errorf("an import into wiki: %+v", run.Actions[4])
	}
	if run.Actions[5].Applied || !strings.Contains(run.Actions[5].Reason, "leaves the address") {
		t.Errorf("an import out of the connection's address: %+v", run.Actions[5])
	}

	if _, err := importer.RunOnce(ctx()); err != nil {
		t.Fatal(err)
	}
	if _, err := importer.RunOnce(ctx()); err != nil { // the one that answered 503, again
		t.Fatal(err)
	}
	mu.Lock()
	for _, h := range auth {
		if h != "Bearer st0k" {
			t.Errorf("an import went without the connection's credential: %q", h)
		}
	}
	if asked["/v1/jobs/3/video"] != 2 {
		t.Errorf("the 503 was asked %d times, want twice", asked["/v1/jobs/3/video"])
	}
	mu.Unlock()

	runs, err := svc.Runs(ctx(), dana, a.ID, 5)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %d %v", len(runs), err)
	}
	got := runs[0].Actions
	if d := got[0].Delivery; d == nil || d.Status != connection.StatusDelivered || d.Page != "raw:video-studio/lessons/lesson-4" || d.Bytes != int64(len(wav)) {
		t.Fatalf("the first import = %+v", d)
	}
	if d := got[1].Delivery; d == nil || d.Status != connection.StatusFailed || !strings.Contains(d.Error, "text/html, which is not audio or video") {
		t.Errorf("the html = %+v", d)
	}
	if d := got[2].Delivery; d == nil || d.Status != connection.StatusDelivered || !strings.HasPrefix(d.Page, "raw:video-studio/lessons/") {
		t.Errorf("the retried one = %+v", d)
	}
	if d := got[3].Delivery; d == nil || d.Status != connection.StatusFailed || !strings.Contains(d.Error, "it refused: 404") {
		t.Errorf("the 404 = %+v", d)
	}

	page, err := docs.Get(ctx(), dana, "raw:video-studio/lessons/lesson-4")
	if err != nil {
		t.Fatal(err)
	}
	if page.Title != "Lesson 4" || strings.Join(page.Tags, ",") != "lesson,georgian" {
		t.Errorf("the page = %q %v", page.Title, page.Tags)
	}
	rec, ok := recordings.ForDocument(ctx(), dana, page.ID)
	if !ok || rec.Source != recording.SourceImport || rec.Filename != "lesson-4.wav" || rec.Bytes != int64(len(wav)) {
		t.Errorf("the recording = %+v", rec)
	}
	if _, err := docs.Get(ctx(), sam, page.ID.String()); err == nil {
		t.Error("sam can read dana's import")
	}
	var marks int
	if err := st.Pool().QueryRow(ctx(), `SELECT count(*) FROM document_sources WHERE document_id = $1`, page.ID).Scan(&marks); err != nil || marks != 1 {
		t.Errorf("the page is marked with %d connections (%v), want the one it came from", marks, err)
	}

	// The next steps: the page made, and the refusal.
	w := outbox.New(st, []outbox.Consumer{automation.NewConsumer(st, docs, r, authSvc, slog.New(slog.NewTextHandler(io.Discard, nil)))},
		outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	for range 5 {
		if n, err := w.DrainOnce(ctx()); err != nil || n == 0 {
			break
		}
	}
	runs, err = svc.Runs(ctx(), dana, a.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	logs := map[string]bool{}
	for _, run := range runs {
		logs[run.Logs] = true
	}
	want := "lesson 4 is raw:video-studio/lessons/lesson-4, " + itoa(len(wav)) + " bytes, 200"
	if !logs[want] {
		t.Errorf("the next steps logged %v, want %q", logs, want)
	}
	if !logs["lesson 5 is undefined, undefined bytes, 404"] {
		t.Errorf("the refused import's next step: %v", logs)
	}

	// An import whose page was made, but whose finish did not land, is
	// finished when it is taken again: nothing is fetched, nothing made twice.
	b := register(t, dana, automation.Input{Name: "again", Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export default function ({ actions }) { actions.import('studio', { path: '/jobs/9/video' }) }`})
	if run, err := r.Run(ctx(), b, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()}); err != nil || !run.Actions[0].Applied {
		t.Fatalf("run = %+v %v", run, err)
	}
	if _, err := st.Pool().Exec(ctx(), `UPDATE automation_deliveries SET document_id = $1, byte_size = 7 WHERE path = '/jobs/9/video'`, page.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := importer.RunOnce(ctx()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	fetched := asked["/v1/jobs/9/video"]
	mu.Unlock()
	if fetched != 0 {
		t.Errorf("an import made already was fetched again")
	}
	runs, err = svc.Runs(ctx(), dana, b.ID, 1)
	if err != nil || len(runs) != 1 {
		t.Fatal(err)
	}
	if d := runs[0].Actions[0].Delivery; d == nil || d.Status != connection.StatusDelivered || d.Page != page.Address.String() || d.Bytes != 7 {
		t.Errorf("finished = %+v", d)
	}
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	for n > 0 || i == len(b) {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
