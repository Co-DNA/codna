package maintenance_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/linkgraph"
	"github.com/Co-DNA/codna/internal/maintenance"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st      *store.Store
	authSvc *auth.Service
	quiet   = slog.New(slog.NewTextHandler(io.Discard, nil))
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "maintenance")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping maintenance tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	authSvc = auth.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

func newActor(t *testing.T, name string) domain.Actor {
	t.Helper()
	return newPerson(t, authSvc, name)
}

// drain runs the link resolver over the outbox, so a delete marks its inbound
// links broken the way it does in production.
func drain(t *testing.T) {
	t.Helper()
	w := outbox.New(st, []outbox.Consumer{linkgraph.New(st)}, outbox.WithLogger(quiet))
	for range 20 {
		n, err := w.DrainOnce(ctx())
		if err != nil {
			t.Fatalf("drain: %v", err)
		}
		if n == 0 {
			return
		}
	}
}

func TestMaintenanceReclaimsWhatItShouldAndNothingElse(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")

	// A negative window makes every tombstone purgeable at once.
	docs := document.New(st, document.WithPurgeAfter(-time.Hour))

	// --- sessions: one expired weeks ago, one live -------------------------
	longAgo := auth.New(st, auth.WithClock(func() time.Time { return time.Now().Add(-60 * 24 * time.Hour) }))
	if _, _, err := longAgo.CreateSession(ctx(), dana.ID, "old laptop"); err != nil {
		t.Fatalf("old session: %v", err)
	}
	live, _, err := authSvc.CreateSession(ctx(), dana.ID, "today")
	if err != nil {
		t.Fatalf("live session: %v", err)
	}

	// --- documents: a plain tombstone, a live one, and a tombstone somebody
	// still has a broken link to ---------------------------------------------
	gone, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Title: "Old Plan", Content: "# Old Plan\n"})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Title: "Current Plan", Content: "# Current Plan\n"})
	if err != nil {
		t.Fatal(err)
	}
	cited, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Path: "ops", Title: "Deploy", Content: "# Deploy\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "ops", Title: "Index", Content: "# Index\n\nSee [deploy](deploy.md).\n",
	}); err != nil {
		t.Fatal(err)
	}
	drain(t)
	for _, d := range []document.Document{gone, cited} {
		if err := docs.Delete(ctx(), dana, d.ID.String()); err != nil {
			t.Fatalf("delete: %v", err)
		}
	}
	drain(t) // marks the index's link to deploy broken

	// --- events: every event so far is processed; backdate them ---------------
	if _, err := st.Pool().Exec(ctx(), "UPDATE events SET processed_at = now() - interval '2 days' WHERE processed_at IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	// One fresh unprocessed event must survive: it is work, not history.
	if _, err := st.AppendEvent(ctx(), sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: "document.updated", SubjectType: "document",
		DocumentID: &kept.ID, Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}

	runner := maintenance.New(st, authSvc, maintenance.Config{EventRetention: time.Hour}, maintenance.WithLogger(quiet))
	report, err := runner.RunOnce(ctx())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.Skipped {
		t.Fatal("the run was skipped with nobody else holding the lock")
	}

	if report.SessionsDeleted != 1 {
		t.Errorf("sessions deleted = %d, want 1", report.SessionsDeleted)
	}
	if _, err := authSvc.ResolveSession(ctx(), live); err != nil {
		t.Error("the live session was purged")
	}

	if report.EventsDeleted == 0 {
		t.Error("no processed events were deleted")
	}
	if n, _ := st.CountUnprocessedEvents(ctx()); n != 1 {
		t.Errorf("unprocessed events = %d, want the fresh one kept", n)
	}

	if report.DocumentsPurged != 1 {
		t.Errorf("documents purged = %d, want exactly the plain tombstone", report.DocumentsPurged)
	}
	if _, err := st.GetDocument(ctx(), gone.ID); !store.IsNotFound(err) {
		t.Error("the tombstone past its window is still there")
	}
	if _, err := st.GetDocument(ctx(), kept.ID); err != nil {
		t.Error("a live document was purged")
	}
	// Somebody's unresolved link decision keeps the row alive: purging
	// underneath them would silently remove the option to restore.
	if _, err := st.GetDocument(ctx(), cited.ID); err != nil {
		t.Error("a tombstone with a broken inbound link was purged")
	}

	if last, ok := runner.LastRun(); !ok || last.DocumentsPurged != 1 {
		t.Errorf("LastRun = %+v, %v", last, ok)
	}
}

// Every replica runs the loop; the lock is what makes that safe.
func TestOnlyOneReplicaRunsAtATime(t *testing.T) {
	reset(t)

	other, err := st.Pool().Acquire(ctx())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	var held bool
	if err := other.QueryRow(ctx(), "SELECT pg_try_advisory_lock($1)", maintenance.LockKey).Scan(&held); err != nil || !held {
		t.Fatalf("could not take the lock as the other replica: %v", err)
	}

	runner := maintenance.New(st, authSvc, maintenance.Config{EventRetention: time.Hour}, maintenance.WithLogger(quiet))
	report, err := runner.RunOnce(ctx())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !report.Skipped {
		t.Fatal("ran while another replica held the lock")
	}

	var released bool
	_ = other.QueryRow(ctx(), "SELECT pg_advisory_unlock($1)", maintenance.LockKey).Scan(&released)
	report, err = runner.RunOnce(ctx())
	if err != nil {
		t.Fatalf("run after release: %v", err)
	}
	if report.Skipped {
		t.Fatal("still skipped after the other replica let go")
	}
}

// newPerson adds someone the way management does, and returns them as an
// actor with their groups -- Everyone included -- as they would sign in.
func newPerson(t *testing.T, svc *auth.Service, name string) domain.Actor {
	t.Helper()
	u, err := svc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := svc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return a
}

// A page's files go with it when it is purged, and a file nothing ever named
// goes once it is old enough. A file any revision named stays as long as its
// page, even after the page stops showing it (docs/adr/0015).
func TestMaintenanceCollectsFilesNoPageNeeds(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	docs := document.New(st, document.WithPurgeAfter(-time.Hour))
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := attachment.New(st, blobs, docs)
	upload := func(doc document.Document, name string, shade byte) attachment.Attachment {
		t.Helper()
		// A GIF header and a byte that differs, which sniffs as a GIF.
		data := append([]byte("GIF89a"), shade, 0, 0, 0)
		a, err := files.Upload(ctx(), dana, doc.ID.String(), name, bytes.NewReader(data))
		if err != nil {
			t.Fatalf("upload %s: %v", name, err)
		}
		return a
	}
	exists := func(a attachment.Attachment) bool {
		rc, err := files.Open(ctx(), a)
		if err != nil {
			return false
		}
		rc.Close()
		return true
	}

	page, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Title: "Notes", Content: "Hello.\n"})
	if err != nil {
		t.Fatal(err)
	}
	shown := upload(page, "shown.gif", 1)
	removed := upload(page, "removed.gif", 2)
	abandoned := upload(page, "abandoned.gif", 3)
	recent := upload(page, "recent.gif", 4)
	// One version shows two of them; the next shows only one.
	for _, body := range []string{
		"![a](notes.files/shown.gif) ![b](notes.files/removed.gif)\n",
		"![a](notes.files/shown.gif)\n",
	} {
		if _, err := docs.Update(ctx(), dana, page.ID.String(), document.UpdateInput{Content: &body}); err != nil {
			t.Fatal(err)
		}
	}
	// Uploaded long ago, all but one.
	if _, err := st.Pool().Exec(ctx(), "UPDATE attachments SET created_at = now() - interval '60 days' WHERE name <> 'recent.gif'"); err != nil {
		t.Fatal(err)
	}

	gone, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Title: "Old", Content: "![x](old.files/x.gif)\n"})
	if err != nil {
		t.Fatal(err)
	}
	goneFile := upload(gone, "x.gif", 5)
	if err := docs.Delete(ctx(), dana, gone.ID.String()); err != nil {
		t.Fatal(err)
	}
	// In the trash it is unreachable, and its bytes are still there.
	keys, _ := st.AttachmentKeysForDocument(ctx(), gone.ID)
	if len(keys) != 1 {
		t.Fatalf("keys of the trashed page: %v", keys)
	}

	runner := maintenance.New(st, authSvc, maintenance.Config{}, maintenance.WithLogger(quiet), maintenance.WithBlobs(blobs))
	report, err := runner.RunOnce(ctx())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.FilesCollected != 2 {
		t.Errorf("files collected = %d, want the abandoned one and the purged page's", report.FilesCollected)
	}
	for _, a := range []attachment.Attachment{shown, removed, recent} {
		if !exists(a) {
			t.Errorf("%s was collected", a.Name)
		}
	}
	if exists(abandoned) {
		t.Error("a file nothing ever named was kept")
	}
	if rc, err := blobs.Get(ctx(), keys[0]); err == nil {
		rc.Close()
		t.Errorf("the purged page's file %s is still in storage", goneFile.Name)
	}

	// Once seen named, a file is not looked for again.
	var unreferenced int
	if err := st.Pool().QueryRow(ctx(), "SELECT count(*) FROM attachments WHERE referenced_at IS NULL").Scan(&unreferenced); err != nil {
		t.Fatal(err)
	}
	if unreferenced != 1 {
		t.Errorf("%d files are still unreferenced, want only the recent one", unreferenced)
	}
}

// Audio read aloud that nobody played for 30 days goes, with its bytes;
// what someone played lately stays (docs/adr/0054).
func TestMaintenanceDeletesSpeechNobodyPlayed(t *testing.T) {
	reset(t)
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	keep := func(key string) string {
		t.Helper()
		stored, err := blobs.PutIn(ctx(), storage.AreaSpeech, key+".mp3", bytes.NewReader([]byte("ID3")))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.PutSpeechAudio(ctx(), sqlcgen.PutSpeechAudioParams{
			Key: key, StorageKey: stored, ContentType: "audio/mpeg", Bytes: 3, Characters: 6,
		}); err != nil {
			t.Fatal(err)
		}
		return stored
	}
	old, recent := keep("old"), keep("recent")
	if _, err := st.Pool().Exec(ctx(), "UPDATE speech_audio SET played_at = now() - interval '31 days' WHERE key = 'old'"); err != nil {
		t.Fatal(err)
	}

	runner := maintenance.New(st, authSvc, maintenance.Config{}, maintenance.WithLogger(quiet), maintenance.WithBlobs(blobs))
	report, err := runner.RunOnce(ctx())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.SpeechDeleted != 1 {
		t.Fatalf("speech deleted = %d, want 1", report.SpeechDeleted)
	}
	if _, err := blobs.Get(ctx(), old); err == nil {
		t.Error("the unplayed audio's bytes are still there")
	}
	if rc, err := blobs.Get(ctx(), recent); err != nil {
		t.Error("the audio played lately went")
	} else {
		rc.Close()
	}
	if _, err := st.GetSpeechAudio(ctx(), "recent"); err != nil {
		t.Errorf("the row played lately went: %v", err)
	}
}

// A purged page takes with it what was only ever its own: the upload it was
// made from, and the recording it is the transcript of, with its audio and
// what it kept of its speakers' voices. What another page still needs stays,
// and so does a voice someone named (docs/adr/0067).
func TestPurgingAPageTakesItsOriginalAndItsRecording(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	docs := document.New(st, document.WithPurgeAfter(-time.Hour))
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string) string {
		t.Helper()
		key, err := blobs.Put(ctx(), name, strings.NewReader("bytes of "+name))
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	stored := func(key string) bool {
		rc, err := blobs.Get(ctx(), key)
		if err != nil {
			return false
		}
		rc.Close()
		return true
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx(), sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	page := func(title string) document.Document {
		t.Helper()
		d, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Title: title, Content: title + ".\n"})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	// An upload kept whole, and the pages made from it.
	original := func(name string, of *document.Document, from ...document.Document) (uuid.UUID, string) {
		t.Helper()
		id, key := domain.NewID(), put(name)
		var doc *uuid.UUID
		if of != nil {
			doc = &of.ID
		}
		exec(`INSERT INTO ingestions (id, user_id, filename, mime_type, storage_key, status, document_id)
		      VALUES ($1, $2, $3, 'application/pdf', $4, 'ready', $5)`, id, dana.ID, name, key, doc)
		for _, d := range from {
			exec(`UPDATE documents SET source_ingestion_id = $1 WHERE id = $2`, id, d.ID)
		}
		return id, key
	}

	// A page made from a file; the transcript of a recording; two pages made
	// from one upload, of which one is deleted; and a page that stays.
	filed, transcript, first, second, live := page("Filed"), page("Transcript"), page("First"), page("Second"), page("Live")
	filedID, filedKey := original("contract.pdf", &filed, filed)
	audioID, audioKey := original("call.m4a", &transcript)
	sharedID, sharedKey := original("handbook.zip", nil, first, second)
	liveID, liveKey := original("live.pdf", &live, live)

	rec, pieceKey, trackKey := domain.NewID(), put("piece"), put("track")
	exec(`INSERT INTO recordings (id, user_id, title, filename, source, status, ingestion_id, document_id, voiceprints)
	      VALUES ($1, $2, 'Call', 'call.m4a', 'upload', 'done', $3, $4, '{"model": "m1", "prints": {"Speaker 1": {}}}')`,
		rec, dana.ID, audioID, transcript.ID)
	exec(`INSERT INTO recording_pieces (recording_id, n, storage_key, byte_size, sha256) VALUES ($1, 0, $2, 5, '\x00')`, rec, pieceKey)
	exec(`INSERT INTO recording_tracks (recording_id, n, speaker, offset_seconds, filename, mime_type, byte_size, storage_key)
	      VALUES ($1, 0, 'Nino', 0, 't.ogg', 'audio/ogg', 5, $2)`, rec, trackKey)
	exec(`INSERT INTO voiceprints (user_id, name, model, print, recording_id, label) VALUES ($1, 'Nino', 'm1', '\x00', $2, 'Speaker 1')`, dana.ID, rec)

	for _, d := range []document.Document{filed, transcript, first} {
		if err := docs.Delete(ctx(), dana, d.ID.String()); err != nil {
			t.Fatal(err)
		}
	}
	// In the trash, all of it is still there to come back with the page.
	for what, key := range map[string]string{"the filed page's original": filedKey, "the audio": audioKey, "a piece": pieceKey, "a track": trackKey} {
		if !stored(key) {
			t.Fatalf("%s went before the purge", what)
		}
	}

	runner := maintenance.New(st, authSvc, maintenance.Config{}, maintenance.WithLogger(quiet), maintenance.WithBlobs(blobs))
	report, err := runner.RunOnce(ctx())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if report.DocumentsPurged != 3 || report.OriginalsDeleted != 2 || report.RecordingsDeleted != 1 {
		t.Errorf("purged %d pages, %d originals, %d recordings; want 3, 2 and 1",
			report.DocumentsPurged, report.OriginalsDeleted, report.RecordingsDeleted)
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := st.Pool().QueryRow(ctx(), sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	for what, key := range map[string]string{"the filed page's original": filedKey, "the audio": audioKey, "a piece": pieceKey, "a track": trackKey} {
		if stored(key) {
			t.Errorf("%s is still in storage after its page was purged", what)
		}
	}
	if n := count(`SELECT count(*) FROM ingestions WHERE id = ANY($1)`, []uuid.UUID{filedID, audioID}); n != 0 {
		t.Errorf("%d of the purged pages' uploads are still recorded", n)
	}
	if n := count(`SELECT count(*) FROM recordings WHERE id = $1`, rec); n != 0 {
		t.Error("the recording, with its speakers' voiceprints, outlived its transcript")
	}
	if n := count(`SELECT count(*) FROM recording_pieces WHERE recording_id = $1`, rec) + count(`SELECT count(*) FROM recording_tracks WHERE recording_id = $1`, rec); n != 0 {
		t.Errorf("%d pieces and tracks outlived the recording", n)
	}

	// What something else needs stays: an upload another page was made from,
	// a live page's original, and the voice Dana named.
	for what, key := range map[string]string{"an upload a live page was made from too": sharedKey, "a live page's original": liveKey} {
		if !stored(key) {
			t.Errorf("%s was deleted", what)
		}
	}
	if n := count(`SELECT count(*) FROM ingestions WHERE id = ANY($1)`, []uuid.UUID{sharedID, liveID}); n != 2 {
		t.Errorf("%d of the two uploads still needed are recorded", n)
	}
	if n := count(`SELECT count(*) FROM voiceprints WHERE user_id = $1 AND name = 'Nino' AND recording_id IS NULL`, dana.ID); n != 1 {
		t.Errorf("the voice Dana named: %d kept, want it kept, of no recording now", n)
	}

	// When the last page made from the shared upload goes, it goes.
	if err := docs.Delete(ctx(), dana, second.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.RunOnce(ctx()); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if stored(sharedKey) || count(`SELECT count(*) FROM ingestions WHERE id = $1`, sharedID) != 0 {
		t.Error("an upload no page was made from any more was kept")
	}
	if !stored(liveKey) {
		t.Error("a live page's original was deleted")
	}
}
