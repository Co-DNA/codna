package recording

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/export"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
	"github.com/Co-DNA/codna/internal/transcribe"
	"github.com/Co-DNA/codna/internal/transcribe/transcribetest"
)

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "recording")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping recording integration tests: %v\n", err)
		os.Exit(m.Run())
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

type harness struct {
	t      *testing.T
	ctx    context.Context
	svc    *Service
	ingest *ingest.Service
	docs   *document.Service
	blobs  storage.Store
	root   string
	actor  domain.Actor
	fake   *transcribetest.Service
}

// newHarness is a recording service on a fresh database, transcribing through
// a fake service when fake is true.
func newHarness(t *testing.T, fake bool) *harness {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	ctx := context.Background()
	if err := testdb.Reset(ctx, st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	root := t.TempDir()
	blobs, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	ing := ingest.New(st, blobs)
	h := &harness{t: t, ctx: ctx, ingest: ing, docs: document.New(st), blobs: blobs, root: root}
	opts := []Option{WithBackoff(0), WithPoll(time.Millisecond)}
	if fake {
		h.fake = transcribetest.New()
		url := h.fake.Start()
		t.Cleanup(h.fake.Close)
		client, err := transcribe.New(url, h.fake.Token, nil)
		if err != nil {
			t.Fatal(err)
		}
		opts = append(opts, WithTranscriber(client))
	}
	h.svc = New(st, ing, blobs, opts...)
	h.actor = h.person("recorder@codna.test")
	return h
}

func (h *harness) person(email string) domain.Actor {
	h.t.Helper()
	u, err := st.CreateUser(h.ctx, sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: email, Name: strings.Split(email, "@")[0],
	})
	if err != nil {
		h.t.Fatalf("create user: %v", err)
	}
	return domain.Actor{ID: u.ID, Email: u.Email, Name: u.Name, Via: domain.AuthSession}
}

// wav is a recording that sniffs as audio: a WAV header, then n bytes of
// "sound" that differ from one call to the next.
func wav(n int, seed byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+n))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))     // PCM
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))     // mono
	_ = binary.Write(&b, binary.LittleEndian, uint32(16000)) // rate
	_ = binary.Write(&b, binary.LittleEndian, uint32(32000))
	_ = binary.Write(&b, binary.LittleEndian, uint16(2))
	_ = binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(n))
	for i := 0; i < n; i++ {
		b.WriteByte(byte(i) ^ seed)
	}
	return b.Bytes()
}

// send uploads data as a recording in pieces of size bytes, and finishes it.
func (h *harness) send(data []byte, size int, in CreateInput) Recording {
	h.t.Helper()
	rec, err := h.svc.Create(h.ctx, h.actor, in)
	if err != nil {
		h.t.Fatalf("create: %v", err)
	}
	n := 0
	for off := 0; off < len(data); off += size {
		end := min(off+size, len(data))
		if _, err := h.svc.AddPiece(h.ctx, h.actor, rec.ID, n, bytes.NewReader(data[off:end])); err != nil {
			h.t.Fatalf("piece %d: %v", n, err)
		}
		n++
	}
	done, err := h.svc.Finish(h.ctx, h.actor, rec.ID, n)
	if err != nil {
		h.t.Fatalf("finish: %v", err)
	}
	if done.Status != StatusQueued {
		h.t.Fatalf("finished as %s", done.Status)
	}
	return done
}

// work runs the worker until nothing is due, making everything due first, so
// a test need not wait out a poll or a backoff.
func (h *harness) work() {
	h.t.Helper()
	for i := 0; i < 50; i++ {
		if _, err := st.Pool().Exec(h.ctx, `UPDATE recordings SET check_at = now() WHERE status IN ('queued','transcribing')`); err != nil {
			h.t.Fatal(err)
		}
		worked, err := h.svc.RunOnce(h.ctx)
		if err != nil {
			h.t.Fatalf("run: %v", err)
		}
		if !worked {
			return
		}
	}
}

// step runs the worker once, on whatever is due.
func (h *harness) step() bool {
	h.t.Helper()
	if _, err := st.Pool().Exec(h.ctx, `UPDATE recordings SET check_at = now() WHERE status IN ('queued','transcribing')`); err != nil {
		h.t.Fatal(err)
	}
	worked, err := h.svc.RunOnce(h.ctx)
	if err != nil {
		h.t.Fatalf("run: %v", err)
	}
	return worked
}

func (h *harness) get(id interface{ String() string }) Recording {
	h.t.Helper()
	rows, err := h.svc.List(h.ctx, h.actor, false, 100)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID.String() == id.String() {
			return r
		}
	}
	h.t.Fatalf("recording %s not listed", id)
	return Recording{}
}

func (h *harness) page(r Recording) document.Document {
	h.t.Helper()
	if r.Address == "" {
		h.t.Fatalf("recording %s has no page (status %s, error %q)", r.ID, r.Status, r.Error)
	}
	d, err := h.docs.Get(h.ctx, h.actor, r.Address)
	if err != nil {
		h.t.Fatalf("get %s: %v", r.Address, err)
	}
	return d
}

func (h *harness) original(r Recording) []byte {
	h.t.Helper()
	m, err := h.svc.Media(h.ctx, *r.Document)
	if err != nil {
		h.t.Fatalf("media: %v", err)
	}
	defer m.Body.Close()
	data, err := io.ReadAll(m.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	return data
}

func (h *harness) ingestion(r Recording) ingest.Record {
	h.t.Helper()
	rows, err := h.ingest.Recent(h.ctx, h.actor, 50)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, row := range rows {
		if r.Ingestion != nil && row.ID == *r.Ingestion {
			return row
		}
	}
	h.t.Fatalf("no ingestion for recording %s", r.ID)
	return ingest.Record{}
}

func (h *harness) uploads() int {
	h.t.Helper()
	entries, err := os.ReadDir(h.root + "/uploads")
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		h.t.Fatal(err)
	}
	n := 0
	for _, y := range entries {
		months, _ := os.ReadDir(h.root + "/uploads/" + y.Name())
		for _, m := range months {
			files, _ := os.ReadDir(h.root + "/uploads/" + y.Name() + "/" + m.Name())
			n += len(files)
		}
	}
	return n
}

func meta(t *testing.T, d document.Document, key string) any {
	t.Helper()
	return d.FrontmatterExtra[key]
}

/* ------------------------------------------------------------------ tests -- */

// Without a service, a recording sent in pieces is put together byte for
// byte, kept as its page's original, and the page says it was not transcribed.
func TestPiecesBecomeAnUntranscribedPage(t *testing.T) {
	h := newHarness(t, false)
	data := wav(10_000, 7)
	rec := h.send(data, 3000, CreateInput{Title: "Board meeting", Filename: "board.wav", Source: SourceUpload, Size: ptr(int64(len(data)))})
	if h.uploads() != 4 {
		t.Fatalf("pieces held while arriving: %d, want 4", h.uploads())
	}

	h.work()
	got := h.get(rec.ID)
	if got.Status != StatusUntranscribed {
		t.Fatalf("status %s, want untranscribed (%s)", got.Status, got.Error)
	}
	if !bytes.Equal(h.original(got), data) {
		t.Fatal("the kept original is not what was sent")
	}
	if h.uploads() != 0 {
		t.Fatalf("%d pieces left behind after putting the recording together", h.uploads())
	}
	d := h.page(got)
	if d.Address.Space != domain.SpaceRaw || d.Title != "Board meeting" {
		t.Fatalf("page %s titled %q", d.Address, d.Title)
	}
	if !strings.Contains(d.Content, "not transcribed") {
		t.Fatalf("page says %q", d.Content)
	}
	if meta(t, d, "transcription") != "none" || meta(t, d, "source") != "upload" || meta(t, d, "mime_type") != "audio/wav" {
		t.Fatalf("frontmatter %v", d.FrontmatterExtra)
	}
	ing := h.ingestion(got)
	if ing.Status != "ready" || ing.Address != d.Address.String() || ing.Transcription != StatusUntranscribed {
		t.Fatalf("ingestion %+v", ing)
	}
	if got.CanRetry {
		t.Fatal("offered a retry with no service to retry with")
	}
}

func TestPiecesArriveInOrder(t *testing.T) {
	h := newHarness(t, false)
	rec, err := h.svc.Create(h.ctx, h.actor, CreateInput{Filename: "a.wav", Source: SourceBrowser})
	if err != nil {
		t.Fatal(err)
	}
	data := wav(100, 1)

	_, err = h.svc.AddPiece(h.ctx, h.actor, rec.ID, 1, bytes.NewReader(data))
	var gap *OutOfOrder
	if !errors.As(err, &gap) || gap.Next != 0 {
		t.Fatalf("piece 1 first: %v", err)
	}
	if _, err := h.svc.AddPiece(h.ctx, h.actor, rec.ID, 0, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	// Sent again, as by a phone that did not hear back: taken as here.
	again, err := h.svc.AddPiece(h.ctx, h.actor, rec.ID, 0, bytes.NewReader(data))
	if err != nil || again.Pieces != 1 {
		t.Fatalf("same piece again: %v, %d pieces", err, again.Pieces)
	}
	// Other bytes under the same number are a sender that lost its place.
	if _, err := h.svc.AddPiece(h.ctx, h.actor, rec.ID, 0, bytes.NewReader(wav(100, 2))); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("other bytes as piece 0: %v", err)
	}
	if _, err := h.svc.Finish(h.ctx, h.actor, rec.ID, 2); !errors.As(err, &gap) || gap.Next != 1 {
		t.Fatalf("finish claiming 2 pieces: %v", err)
	}
	if _, err := h.svc.Finish(h.ctx, h.actor, rec.ID, 1); err != nil {
		t.Fatal(err)
	}
	// Finished: nothing more is taken, and finishing again changes nothing.
	if _, err := h.svc.AddPiece(h.ctx, h.actor, rec.ID, 1, bytes.NewReader(data)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("piece after finishing: %v", err)
	}
	if again, err := h.svc.Finish(h.ctx, h.actor, rec.ID, 1); err != nil || again.Status != StatusQueued {
		t.Fatalf("finish again: %v %s", err, again.Status)
	}
}

func TestOnlyAudioAndVideo(t *testing.T) {
	h := newHarness(t, false)
	rec, err := h.svc.Create(h.ctx, h.actor, CreateInput{Filename: "notes.wav"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.AddPiece(h.ctx, h.actor, rec.ID, 0, strings.NewReader("%PDF-1.7\n% not a recording at all"))
	if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(domain.Message(err), "not audio or video") {
		t.Fatalf("a PDF as a recording: %v", err)
	}
	if _, err := h.svc.Upload(h.ctx, h.actor, "x.mp3", "", strings.NewReader("hello")); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("text uploaded as a recording: %v", err)
	}
}

func TestSomeoneElsesRecordingIsNotFound(t *testing.T) {
	h := newHarness(t, false)
	rec, err := h.svc.Create(h.ctx, h.actor, CreateInput{Filename: "a.wav"})
	if err != nil {
		t.Fatal(err)
	}
	other := h.person("other@codna.test")
	if _, err := h.svc.AddPiece(h.ctx, other, rec.ID, 0, bytes.NewReader(wav(10, 1))); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("someone else's piece: %v", err)
	}
	if _, err := h.svc.Get(h.ctx, other, rec.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("someone else's recording: %v", err)
	}
	if err := h.svc.Discard(h.ctx, other, rec.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("discarding someone else's: %v", err)
	}
}

func TestLimits(t *testing.T) {
	h := newHarness(t, false)
	h.svc.maxBytes = 1000
	if _, err := h.svc.Create(h.ctx, h.actor, CreateInput{Filename: "a.wav", Size: ptr(int64(5000))}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a file larger than the limit: %v", err)
	}
	rec, err := h.svc.Create(h.ctx, h.actor, CreateInput{Filename: "a.wav", Source: SourceBrowser})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.AddPiece(h.ctx, h.actor, rec.ID, 0, bytes.NewReader(wav(900, 1))); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.AddPiece(h.ctx, h.actor, rec.ID, 1, bytes.NewReader(make([]byte, 200))); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("past the limit: %v", err)
	}
	if h.uploads() != 1 {
		t.Fatalf("%d pieces kept; the refused one should be gone", h.uploads())
	}
	if _, err := h.svc.Upload(h.ctx, h.actor, "big.wav", "", bytes.NewReader(wav(2000, 1))); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a whole upload past the limit: %v", err)
	}
	if n := countFiles(t, h.root+"/raw"); n != 0 {
		t.Fatalf("%d originals kept of an upload that was refused", n)
	}
}

func TestDiscard(t *testing.T) {
	h := newHarness(t, false)
	rec, err := h.svc.Create(h.ctx, h.actor, CreateInput{Filename: "a.wav", Source: SourceBrowser})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.AddPiece(h.ctx, h.actor, rec.ID, 0, bytes.NewReader(wav(100, 1))); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Discard(h.ctx, h.actor, rec.ID); err != nil {
		t.Fatal(err)
	}
	if h.uploads() != 0 {
		t.Fatal("pieces left after discarding")
	}
	if _, err := h.svc.Get(h.ctx, h.actor, rec.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("discarded recording: %v", err)
	}
}

// The whole story with a service: the page is there at once, the service gets
// exactly the recording, and the transcript is the page's next version.
func TestTranscribed(t *testing.T) {
	h := newHarness(t, true)
	h.fake.Policy.Retained = true
	h.fake.Policy.Notice = "Recordings here are kept to improve Georgian speech recognition."
	data := wav(5000, 3)
	rec := h.send(data, 2048, CreateInput{Title: "Standup", Filename: "standup.wav", Source: SourceBrowser})

	if !h.step() { // put together, filed, sent
		t.Fatal("nothing to do")
	}
	got := h.get(rec.ID)
	if got.Status != StatusTranscribing {
		t.Fatalf("status %s (%s)", got.Status, got.Error)
	}
	d := h.page(got)
	if d.Version != 1 || !strings.Contains(d.Content, "being transcribed") || meta(t, d, "transcription") != "pending" {
		t.Fatalf("first version: v%d %q %v", d.Version, d.Content, d.FrontmatterExtra)
	}
	jobs := h.fake.Jobs()
	sum := sha256.Sum256(data)
	if len(jobs) != 1 || jobs[0].SHA256 != hex.EncodeToString(sum[:]) || jobs[0].MIMEType != "audio/wav" || jobs[0].Filename != "standup.wav" {
		t.Fatalf("service received %+v", jobs)
	}
	if ing := h.ingestion(got); ing.Status != "processing" || ing.Address != d.Address.String() || ing.Transcription != StatusTranscribing {
		t.Fatalf("ingestion while transcribing: %+v", ing)
	}

	h.step() // still running
	got = h.get(rec.ID)
	if got.Progress == nil || *got.Progress != 0.5 {
		t.Fatalf("progress %v", got.Progress)
	}

	h.fake.Finish(jobs[0].ID)
	h.work()
	got = h.get(rec.ID)
	if got.Status != StatusDone || got.Transcribed == nil {
		t.Fatalf("status %s (%s)", got.Status, got.Error)
	}
	d = h.page(got)
	if d.Version != 2 {
		t.Fatalf("version %d, want the transcript as version 2", d.Version)
	}
	want := "**Speaker 1** (0:00) Let's start with the budget. It is over by a tenth.\n\n" +
		"**Speaker 2** (0:09) I sent the numbers on Friday.\n\n" +
		"**Speaker 1** (1:10) Then we are agreed.\n"
	if d.Content != want {
		t.Fatalf("transcript:\n%s\nwant:\n%s", d.Content, want)
	}
	for k, v := range map[string]any{
		"transcription": "done", "language": "en", "engine": "fake-whisper", "length": "1:15",
		"kept_for_training": true, "source": "browser",
		"transcription_notice": "Recordings here are kept to improve Georgian speech recognition.",
	} {
		if fmt.Sprint(meta(t, d, k)) != fmt.Sprint(v) {
			t.Errorf("frontmatter %s = %v, want %v", k, meta(t, d, k), v)
		}
	}
	if sp, _ := json.Marshal(meta(t, d, "speakers")); string(sp) != `["Speaker 1","Speaker 2"]` {
		t.Errorf("speakers %s", sp)
	}
	if ing := h.ingestion(got); ing.Status != "ready" || ing.Transcription != StatusDone {
		t.Fatalf("ingestion when done: %+v", ing)
	}
	if rel := h.fake.Released(); len(rel) != 1 || rel[0] != jobs[0].ID {
		t.Fatalf("released %v", rel)
	}
	if !bytes.Equal(h.original(got), data) {
		t.Fatal("original changed")
	}
	// Done is done: nothing more is due, and no third version appears.
	if h.step() {
		t.Fatal("worked on a finished recording")
	}
	if p := h.svc.Policy(h.ctx); !p.Enabled || !p.Known || !p.Retained || p.Notice == "" {
		t.Fatalf("policy %+v", p)
	}
}

// A failure says why on the page, and the person who made the recording can
// have it transcribed again.
func TestFailedThenRetried(t *testing.T) {
	h := newHarness(t, true)
	h.fake.FailWith = "The recording has no sound in it."
	rec := h.send(wav(1000, 1), 4096, CreateInput{Filename: "silent.wav"})
	h.work()
	got := h.get(rec.ID)
	if got.Status != StatusFailed || got.Error != "The recording has no sound in it." || !got.CanRetry {
		t.Fatalf("after failing: %s %q retry=%v", got.Status, got.Error, got.CanRetry)
	}
	d := h.page(got)
	if d.Version != 2 || !strings.Contains(d.Content, "could not be transcribed: The recording has no sound in it") ||
		meta(t, d, "transcription") != "failed" {
		t.Fatalf("failed page v%d: %q", d.Version, d.Content)
	}
	if ing := h.ingestion(got); ing.Status != "failed" || ing.Error != "The recording has no sound in it." || ing.Address == "" {
		t.Fatalf("ingestion after failing: %+v", ing)
	}

	other := h.person("other@codna.test")
	if _, err := h.svc.Retry(h.ctx, other, rec.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("someone else retrying: %v", err)
	}
	h.fake.FailWith = ""
	h.fake.AutoFinish = true
	again, err := h.svc.Retry(h.ctx, h.actor, rec.ID)
	if err != nil || again.Status != StatusQueued {
		t.Fatalf("retry: %v %s", err, again.Status)
	}
	if ing := h.ingestion(again); ing.Status != "processing" {
		t.Fatalf("ingestion on retry: %+v", ing)
	}
	h.work()
	got = h.get(rec.ID)
	if got.Status != StatusDone || got.Error != "" {
		t.Fatalf("after retry: %s %q", got.Status, got.Error)
	}
	if d := h.page(got); d.Version != 3 || !strings.Contains(d.Content, "**Speaker 2**") {
		t.Fatalf("after retry v%d: %q", d.Version, d.Content)
	}
	if h.fake.Submits() != 2 {
		t.Fatalf("%d submissions, want 2: a retry is a new attempt", h.fake.Submits())
	}
}

// A service that is down is waited out; one that lost the job is sent it
// again under the same key.
func TestServiceTroublePasses(t *testing.T) {
	h := newHarness(t, true)
	h.fake.Unavailable = 3
	rec := h.send(wav(1000, 1), 4096, CreateInput{Filename: "a.wav"})
	for i := 0; i < 3; i++ {
		h.step()
	}
	got := h.get(rec.ID)
	if got.Status != StatusQueued || len(h.fake.Jobs()) != 0 {
		t.Fatalf("while the service is down: %s, %d jobs", got.Status, len(h.fake.Jobs()))
	}
	h.step()
	jobs := h.fake.Jobs()
	if len(jobs) != 1 {
		t.Fatalf("%d jobs once the service is back", len(jobs))
	}
	h.fake.Forget(jobs[0].ID)
	h.step() // asks, hears 404, queues again
	h.step() // sends again with the same key
	if h.fake.Submits() != 2 {
		t.Fatalf("%d submissions", h.fake.Submits())
	}
	h.fake.AutoFinish = true
	h.work()
	if got := h.get(rec.ID); got.Status != StatusDone {
		t.Fatalf("status %s (%s)", got.Status, got.Error)
	}
}

func TestSubmitIsIdempotent(t *testing.T) {
	h := newHarness(t, true)
	rec := h.send(wav(1000, 1), 4096, CreateInput{Filename: "a.wav"})
	h.step()
	// As though the answer to the first submission never arrived: the job
	// is forgotten here, and sent again under the same attempt.
	if _, err := st.Pool().Exec(h.ctx, `UPDATE recordings SET job_id = NULL, status = 'queued' WHERE id = $1`, rec.ID); err != nil {
		t.Fatal(err)
	}
	h.step()
	if h.fake.Submits() != 1 || len(h.fake.Jobs()) != 1 {
		t.Fatalf("the same attempt made %d jobs", h.fake.Submits())
	}
}

func TestRefusedToken(t *testing.T) {
	h := newHarness(t, true)
	h.fake.Token = "another"
	rec := h.send(wav(1000, 1), 4096, CreateInput{Filename: "a.wav"})
	h.work()
	got := h.get(rec.ID)
	if got.Status != StatusFailed || !strings.Contains(got.Error, "CODNA_TRANSCRIBE_TOKEN") {
		t.Fatalf("with a wrong token: %s %q", got.Status, got.Error)
	}
	if p := h.svc.Policy(h.ctx); !p.Enabled || p.Known {
		t.Fatalf("policy with a wrong token: %+v", p)
	}
}

// A file uploaded in one request is a recording too.
func TestWholeUpload(t *testing.T) {
	h := newHarness(t, true)
	h.fake.AutoFinish = true
	data := wav(3000, 9)
	rec, err := h.svc.Upload(h.ctx, h.actor, "Team call.wav", "", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusQueued || rec.Address == "" || rec.Title != "Team call" {
		t.Fatalf("uploaded: %+v", rec)
	}
	h.work()
	got := h.get(rec.ID)
	if got.Status != StatusDone || !bytes.Equal(h.original(got), data) {
		t.Fatalf("status %s (%s)", got.Status, got.Error)
	}
	if d := h.page(got); d.Version != 2 || meta(t, d, "source") != "upload" {
		t.Fatalf("page v%d %v", d.Version, d.FrontmatterExtra)
	}
}

// Recordings nobody came back to finish: one made in the browser is
// transcribed from what arrived; an upload is thrown away.
func TestTidy(t *testing.T) {
	h := newHarness(t, false)
	live, err := h.svc.Create(h.ctx, h.actor, CreateInput{Filename: "a.webm", Source: SourceBrowser})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.AddPiece(h.ctx, h.actor, live.ID, 0, bytes.NewReader(wav(100, 1))); err != nil {
		t.Fatal(err)
	}
	file, err := h.svc.Create(h.ctx, h.actor, CreateInput{Filename: "b.wav", Source: SourceUpload, Size: ptr(int64(10_000))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.AddPiece(h.ctx, h.actor, file.ID, 0, bytes.NewReader(wav(100, 2))); err != nil {
		t.Fatal(err)
	}
	if unfiled, _ := h.svc.Unfiled(h.ctx, h.actor, 10); len(unfiled) != 2 {
		t.Fatalf("%d unfiled", len(unfiled))
	}
	if _, err := st.Pool().Exec(h.ctx, `UPDATE recordings SET updated_at = now() - interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	h.work()
	if got := h.get(live.ID); got.Status != StatusUntranscribed || got.Address == "" {
		t.Fatalf("idle browser recording: %s", got.Status)
	}
	if _, err := h.svc.Get(h.ctx, h.actor, file.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("abandoned upload: %v", err)
	}
	if h.uploads() != 0 {
		t.Fatalf("%d pieces left", h.uploads())
	}
}

// An export writes the recording beside its transcript, as it writes every
// original beside its page.
func TestExportCarriesTheRecording(t *testing.T) {
	h := newHarness(t, true)
	h.fake.AutoFinish = true
	data := wav(4000, 5)
	rec := h.send(data, 1500, CreateInput{Title: "Retro", Filename: "retro.wav"})
	h.work()
	got := h.get(rec.ID)
	d := h.page(got)

	root := t.TempDir()
	res, err := export.New(st, h.docs, h.blobs).Export(h.ctx, h.actor, root, export.Options{WithOriginals: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Originals != 1 {
		t.Fatalf("%d originals exported", res.Originals)
	}
	page, err := os.ReadFile(root + "/raw/" + d.Address.Path + "/" + d.Address.Slug + ".md")
	if err != nil || !strings.Contains(string(page), "**Speaker 2** (0:09)") {
		t.Fatalf("exported page: %v\n%s", err, page)
	}
	kept, err := os.ReadFile(root + "/raw/" + d.Address.Path + "/retro.wav")
	if err != nil || !bytes.Equal(kept, data) {
		t.Fatalf("exported recording: %v (%d bytes)", err, len(kept))
	}
}

func TestRender(t *testing.T) {
	segs := []transcribe.Segment{
		{Start: 0, Speaker: "A", Text: " Hello\n there. "},
		{Start: 3, Speaker: "A", Text: "Still me."},
		{Start: 130, Speaker: "A", Text: "Much later."},
		{Start: 3725, Speaker: "*B*", Text: "An hour in."},
		{Start: 3800, Speaker: "", Text: "Nobody said."},
		{Start: 3801, Speaker: "", Text: "   "},
	}
	want := "**A** (0:00) Hello there. Still me.\n\n" +
		"**A** (2:10) Much later.\n\n" +
		`**\*B\*** (1:02:05) An hour in.` + "\n\n" +
		"(1:03:20) Nobody said.\n"
	if got := Render(segs); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := Render(nil); !strings.Contains(got, "no speech") {
		t.Fatalf("no segments: %q", got)
	}
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	_ = walk(dir, func() { n++ })
	return n
}

func walk(dir string, f func()) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			_ = walk(dir+"/"+e.Name(), f)
		} else {
			f()
		}
	}
	return nil
}

func ptr[T any](v T) *T { return &v }
