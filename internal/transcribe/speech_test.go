package transcribe_test

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/Co-DNA/codna/internal/transcribe"
	"github.com/Co-DNA/codna/internal/transcribe/transcribetest"
)

// The policy says whether the service reads aloud and with what, and Speak
// answers the whole audio with the engine and voice that spoke it.
func TestSpeak(t *testing.T) {
	fake := transcribetest.New()
	fake.Policy = transcribe.Policy{Speech: true, SpeechEngine: "fake-tts", SpeechVoice: "Kore", SpeechMaxCharacters: 50}
	url := fake.Start()
	c, err := transcribe.New(url, fake.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fake.Close()
	ctx := context.Background()

	p, err := c.Policy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Speech || p.SpeechEngine != "fake-tts" || p.SpeechVoice != "Kore" || p.SpeechMax() != 50 {
		t.Fatalf("policy: %+v", p)
	}
	if (transcribe.Policy{}).SpeechMax() != transcribe.DefaultSpeechMax {
		t.Fatal("an absent maximum is the contract's default")
	}

	s, err := c.Speak(ctx, "გამარჯობა.", "ka")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(s.Audio, transcribetest.MP3("გამარჯობა.")) || s.ContentType != "audio/mpeg" ||
		s.Engine != "fake-tts" || s.Voice != "Kore" {
		t.Fatalf("speech: %d bytes, %q %q %q", len(s.Audio), s.ContentType, s.Engine, s.Voice)
	}
	if got := fake.Spoken(); len(got) != 1 || got[0].Language != "ka" {
		t.Fatalf("spoken: %+v", got)
	}

	// Too long is the service's 400, with its words.
	_, err = c.Speak(ctx, string(bytes.Repeat([]byte("a"), 51)), "")
	if !transcribe.IsStatus(err, http.StatusBadRequest) || transcribe.IsTemporary(err) {
		t.Fatalf("too long: %v", err)
	}

	// Switched off is a 409; busy is temporary, with when to try again.
	p.Speech = false
	fake.SetPolicy(p)
	if _, err := c.Speak(ctx, "Hello.", ""); !transcribe.IsStatus(err, http.StatusConflict) {
		t.Fatalf("off: %v", err)
	}
	p.Speech = true
	fake.SetPolicy(p)
	fake.SetUnavailable(1)
	_, err = c.Speak(ctx, "Hello.", "")
	var e *transcribe.Error
	if !transcribe.IsTemporary(err) || !asError(err, &e) || e.RetryAfter == 0 {
		t.Fatalf("busy: %v", err)
	}

	// A wrong token is refused.
	bad, _ := transcribe.New(url, "wrong", nil)
	if _, err := bad.Speak(ctx, "Hello.", ""); !transcribe.IsStatus(err, http.StatusUnauthorized) {
		t.Fatalf("token: %v", err)
	}
}

func asError(err error, out **transcribe.Error) bool {
	e, ok := err.(*transcribe.Error)
	*out = e
	return ok
}
