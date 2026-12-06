package speech_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/Co-DNA/codna/internal/speech"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
	"github.com/Co-DNA/codna/internal/transcribe"
	"github.com/Co-DNA/codna/internal/transcribe/transcribetest"
)

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "speech")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping speech tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func setup(t *testing.T, p transcribe.Policy) (*speech.Service, *transcribetest.Service, *storage.Local) {
	t.Helper()
	if err := testdb.Reset(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	fake := transcribetest.New()
	fake.Policy = p
	client, err := transcribe.New(fake.Start(), fake.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.Close)
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return speech.New(st, blobs, client), fake, blobs
}

func read(t *testing.T, a speech.Audio) []byte {
	t.Helper()
	defer a.Body.Close()
	b, err := io.ReadAll(a.Body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A piece is asked of the service once and kept; the next listener, and
// several at once, hear what was kept.
func TestAudioIsKept(t *testing.T) {
	svc, fake, _ := setup(t, transcribe.Policy{Speech: true, SpeechEngine: "fake-tts", SpeechVoice: "Kore"})
	ctx := context.Background()
	if !svc.On(ctx) {
		t.Fatal("speech is on")
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := svc.Audio(ctx, "The board met on Tuesday.", "")
			if err != nil {
				t.Error(err)
				return
			}
			_ = a.Body.Close()
		}()
	}
	wg.Wait()
	a, err := svc.Audio(ctx, "The board met on Tuesday.", "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(read(t, a), transcribetest.MP3("The board met on Tuesday.")) || a.ContentType != "audio/mpeg" {
		t.Fatal("kept audio differs")
	}
	if a.Key != speech.Key("fake-tts", "Kore", "", "The board met on Tuesday.") {
		t.Fatal("key")
	}
	if n := len(fake.Spoken()); n != 1 {
		t.Fatalf("the service was asked %d times", n)
	}

	// The same words in Georgian's hint, or by another voice, are other
	// audio.
	if _, err := svc.Audio(ctx, "The board met on Tuesday.", "ka"); err != nil {
		t.Fatal(err)
	}
	if n := len(fake.Spoken()); n != 2 {
		t.Fatalf("the service was asked %d times", n)
	}
}

// Audio whose bytes went missing is asked for again, not served empty.
func TestMissingBytesAreAskedAgain(t *testing.T) {
	svc, fake, blobs := setup(t, transcribe.Policy{Speech: true})
	ctx := context.Background()
	if _, err := svc.Audio(ctx, "Hello.", ""); err != nil {
		t.Fatal(err)
	}
	row, err := st.GetSpeechAudio(ctx, speech.Key("", "", "", "Hello."))
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.Delete(ctx, row.StorageKey); err != nil {
		t.Fatal(err)
	}
	a, err := svc.Audio(ctx, "Hello.", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(read(t, a)) == 0 || len(fake.Spoken()) != 2 {
		t.Fatalf("asked %d times", len(fake.Spoken()))
	}
	// And kept again.
	if _, err := svc.Audio(ctx, "Hello.", ""); err != nil || len(fake.Spoken()) != 2 {
		t.Fatalf("asked %d times: %v", len(fake.Spoken()), err)
	}
}

// What the service answers reaches the listener as words, with a status.
func TestRefusals(t *testing.T) {
	svc, fake, _ := setup(t, transcribe.Policy{Speech: false})
	ctx := context.Background()
	var r *speech.Refusal
	if svc.On(ctx) {
		t.Fatal("speech is off")
	}
	if _, err := svc.Read(ctx, "Hello."); !errors.As(err, &r) || r.Status != http.StatusNotFound || r.Code != "speech_off" {
		t.Fatalf("off: %v", err)
	}

	svc, fake, _ = setup(t, transcribe.Policy{Speech: true})
	for _, c := range []struct {
		status int
		words  string
		want   int
		said   string
	}{
		{http.StatusServiceUnavailable, "No key yet.", http.StatusServiceUnavailable, "The voice is busy or not ready; try again in a minute."},
		{http.StatusTooManyRequests, "", http.StatusServiceUnavailable, "The voice is busy or not ready; try again in a minute."},
		{http.StatusBadGateway, "The engine refused the key.", http.StatusBadGateway, "The engine refused the key."},
		{http.StatusConflict, "", http.StatusNotFound, "Read aloud is off for this workspace."},
	} {
		fake.SetSpeechAnswer(c.status, c.words)
		_, err := svc.Audio(ctx, fmt.Sprintf("Piece %d.", c.status), "")
		if !errors.As(err, &r) || r.Status != c.want || r.Message != c.said {
			t.Fatalf("%d: %v", c.status, err)
		}
	}
	if len(fake.Spoken()) != 0 {
		t.Fatal("a refusal was kept")
	}
}
