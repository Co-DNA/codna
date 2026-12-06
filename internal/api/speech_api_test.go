package api_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/speech"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/transcribe"
	"github.com/Co-DNA/codna/internal/transcribe/transcribetest"
)

// withSpeech reads aloud through fake, and gives people a chat whose
// answers can be read aloud too.
func withSpeech(t *testing.T, fake *transcribetest.Service) func(*api.Config) {
	return func(cfg *api.Config) {
		client, err := transcribe.New(fake.Start(), fake.Token, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(fake.Close)
		blobs, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cfg.Speech = speech.New(st, blobs, client)
		models := model.New(st, testBox)
		cfg.Models = models
		cfg.Chat = chat.New(st, models, chatTools{mcp.NewServer(&mcp.Implementation{Name: "codna"}, nil)})
	}
}

// getRaw fetches a path and answers its status, headers and body.
func (c *client) getRaw(path string, headers map[string]string) (int, http.Header, []byte) {
	c.t.Helper()
	req, err := http.NewRequest("GET", srv.URL+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, body
}

func errorMessage(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	m, _ := e["message"].(string)
	return m
}

// A page reads aloud in pieces, to whoever can read it; each piece is asked
// of the voice once and kept, and a piece of a version the page has moved
// past is refused so the player starts again.
func TestAPageIsReadAloud(t *testing.T) {
	fake := transcribetest.New()
	fake.Policy = transcribe.Policy{Speech: true, SpeechEngine: "fake-tts", SpeechVoice: "Kore", SpeechMaxCharacters: 3000}
	setup(t, withSpeech(t, fake))
	dana := personClient(t, "dana@acme.test", "Dana")
	eve := personClient(t, "eve@acme.test", "Eve")

	_, inst := dana.do("GET", "/api/instance", nil)
	if inst["speech"] != true || !strings.Contains(fmt.Sprint(inst["capabilities"]), "speech") {
		t.Fatalf("instance: %v", inst)
	}

	para := strings.Repeat("The board met on Tuesday and agreed the budget. ", 20)
	id := createDoc(t, dana, "wiki:minutes", "# minutes\n\n"+para+"\n\n| Item | Owner |\n|---|---|\n| Budget | Nino |\n\n```sh\nmake\n```\n")

	status, body := dana.do("GET", "/api/documents/"+id+"/speech", nil)
	if status != http.StatusOK || body["version"] != float64(1) || body["pieces"].(float64) < 2 || body["language"] != nil {
		t.Fatalf("speech: %d %v", status, body)
	}
	pieces := int(body["pieces"].(float64))

	// Someone it is not shared with is told it does not exist.
	if status, _ := eve.do("GET", "/api/documents/"+id+"/speech", nil); status != http.StatusNotFound {
		t.Fatalf("eve: %d", status)
	}
	if status, _, _ := eve.getRaw("/api/documents/"+id+"/speech/0", nil); status != http.StatusNotFound {
		t.Fatalf("eve's piece: %d", status)
	}

	status, h, audio := dana.getRaw("/api/documents/"+id+"/speech/0?version=1", nil)
	if status != http.StatusOK || h.Get("Content-Type") != "audio/mpeg" || len(audio) == 0 ||
		h.Get("Cache-Control") != "private, max-age=86400" || h.Get("ETag") == "" {
		t.Fatalf("piece 0: %d %v %d bytes", status, h, len(audio))
	}
	spoken := fake.Spoken()
	if len(spoken) != 1 || !strings.HasPrefix(spoken[0].Text, "minutes.\n\nThe board met") ||
		!bytes.Equal(audio, transcribetest.MP3(spoken[0].Text)) {
		t.Fatalf("spoken: %+v", spoken)
	}

	// Kept: the second listener, and a range of it, cost the voice nothing.
	status, _, again := dana.getRaw("/api/documents/"+id+"/speech/0?version=1", nil)
	if status != http.StatusOK || !bytes.Equal(again, audio) {
		t.Fatalf("again: %d", status)
	}
	// Without a version it is whatever the page says now: asked again each time.
	status, h, part := dana.getRaw("/api/documents/"+id+"/speech/0", map[string]string{"Range": "bytes=0-9"})
	if status != http.StatusPartialContent || len(part) != 10 || h.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("range: %d %d bytes", status, len(part))
	}
	if status, _, _ := dana.getRaw("/api/documents/"+id+"/speech/0", map[string]string{"If-None-Match": h.Get("ETag")}); status != http.StatusNotModified {
		t.Fatalf("etag: %d", status)
	}
	if n := len(fake.Spoken()); n != 1 {
		t.Fatalf("the voice was asked %d times", n)
	}

	// The last piece reads the table by its cells, and no code.
	status, _, _ = dana.getRaw(fmt.Sprintf("/api/documents/%s/speech/%d?version=1", id, pieces-1), nil)
	last := fake.Spoken()[len(fake.Spoken())-1].Text
	if status != http.StatusOK || !strings.Contains(last, "Budget, Nino.") || strings.Contains(last, "make") || strings.Contains(last, "|") {
		t.Fatalf("last piece: %d %q", status, last)
	}
	if status, _, _ := dana.getRaw(fmt.Sprintf("/api/documents/%s/speech/%d", id, pieces), nil); status != http.StatusNotFound {
		t.Fatalf("past the end: %d", status)
	}

	// The page changes: a piece of the old version is refused.
	if status, body := dana.do("PATCH", "/api/documents/"+id, map[string]any{"content": "Short now.", "expected_version": 1}); status != http.StatusOK {
		t.Fatalf("update: %d %v", status, body)
	}
	status, _, _ = dana.getRaw("/api/documents/"+id+"/speech/0?version=1", nil)
	if status != http.StatusConflict {
		t.Fatalf("old version: %d", status)
	}
}

// Georgian is said to be Georgian.
func TestAGeorgianPageIsReadAloudInGeorgian(t *testing.T) {
	fake := transcribetest.New()
	fake.Policy = transcribe.Policy{Speech: true}
	setup(t, withSpeech(t, fake))
	dana := personClient(t, "dana@acme.test", "Dana")
	id := createDoc(t, dana, "wiki:shexvedra", "შეხვედრაზე სამი გადაწყვეტილება მიიღეს.")
	_, body := dana.do("GET", "/api/documents/"+id+"/speech", nil)
	if body["language"] != "ka" {
		t.Fatalf("speech: %v", body)
	}
	if status, _, _ := dana.getRaw("/api/documents/"+id+"/speech/0", nil); status != http.StatusOK {
		t.Fatalf("piece: %d", status)
	}
	if s := fake.Spoken(); len(s) != 1 || s[0].Language != "ka" {
		t.Fatalf("spoken: %+v", s)
	}
}

// When the voice is off, busy or refuses, the listener is told so in words.
func TestReadingAloudSaysWhyNot(t *testing.T) {
	fake := transcribetest.New()
	fake.Policy = transcribe.Policy{Speech: false}
	setup(t, withSpeech(t, fake))
	dana := personClient(t, "dana@acme.test", "Dana")
	id := createDoc(t, dana, "wiki:notes", "Some notes.")

	_, inst := dana.do("GET", "/api/instance", nil)
	if inst["speech"] != false {
		t.Fatalf("instance: %v", inst)
	}
	status, body := dana.do("GET", "/api/documents/"+id+"/speech", nil)
	if status != http.StatusNotFound || errorMessage(body) != "Read aloud is off for this workspace." {
		t.Fatalf("off: %d %v", status, body)
	}
}

func TestReadingAloudWhenTheVoiceRefuses(t *testing.T) {
	fake := transcribetest.New()
	fake.Policy = transcribe.Policy{Speech: true}
	setup(t, withSpeech(t, fake))
	dana := personClient(t, "dana@acme.test", "Dana")
	id := createDoc(t, dana, "wiki:notes", "Some notes.")

	fake.SetSpeechAnswer(http.StatusServiceUnavailable, "No key yet.")
	status, h, raw := dana.getRaw("/api/documents/"+id+"/speech/0", nil)
	if status != http.StatusServiceUnavailable || !strings.Contains(string(raw), "The voice is busy or not ready; try again in a minute.") {
		t.Fatalf("busy: %d %s %v", status, raw, h)
	}

	fake.SetSpeechAnswer(http.StatusBadGateway, "The engine refused the key.")
	status, _, raw = dana.getRaw("/api/documents/"+id+"/speech/0", nil)
	if status != http.StatusBadGateway || !strings.Contains(string(raw), "The engine refused the key.") {
		t.Fatalf("refused: %d %s", status, raw)
	}

	// Switched off since the policy was read: the listener is told, and the
	// policy is read again, so Listen goes.
	fake.SetSpeechAnswer(0, "")
	p := fake.Policy
	p.Speech = false
	fake.SetPolicy(p)
	fake.SetSpeechAnswer(http.StatusConflict, "Read aloud is off for this workspace.")
	status, _, raw = dana.getRaw("/api/documents/"+id+"/speech/0", nil)
	if status != http.StatusNotFound || !strings.Contains(string(raw), "Read aloud is off for this workspace.") {
		t.Fatalf("off: %d %s", status, raw)
	}
	if _, inst := dana.do("GET", "/api/instance", nil); inst["speech"] != false {
		t.Fatalf("instance after off: %v", inst["speech"])
	}
	if len(fake.Spoken()) != 0 {
		t.Fatal("a refusal was kept")
	}
}

// A chat answer reads aloud for the person whose chat it is, and nobody else.
func TestAChatAnswerIsReadAloud(t *testing.T) {
	fake := transcribetest.New()
	fake.Policy = transcribe.Policy{Speech: true}
	setup(t, withSpeech(t, fake))
	danaActor := makeUser(t, "dana@acme.test", "Dana", testPassword)
	dana := newClient(t)
	dana.login("dana@acme.test", testPassword)
	eve := personClient(t, "eve@acme.test", "Eve")

	ctx := context.Background()
	conv, question, answer := uuid.New(), uuid.New(), uuid.New()
	if _, err := st.Pool().Exec(ctx, `INSERT INTO chat_conversations (id, owner_id) VALUES ($1, $2)`, conv, danaActor.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `INSERT INTO chat_messages (id, conversation_id, seq, role, content) VALUES
		($1, $3, 1, 'user', '[{"type":"text","text":"What did the board decide?"}]'),
		($2, $3, 2, 'assistant', '[{"type":"text","text":"It agreed the **budget**."},{"type":"tool_use","id":"t1","name":"search","input":{}},{"type":"text","text":"See [minutes](wiki:minutes)."}]')`,
		question, answer, conv); err != nil {
		t.Fatal(err)
	}

	status, body := dana.do("GET", "/api/chat/messages/"+answer.String()+"/speech", nil)
	if status != http.StatusOK || body["pieces"] != float64(1) || body["version"] != nil {
		t.Fatalf("answer: %d %v", status, body)
	}
	if status, _, _ := dana.getRaw("/api/chat/messages/"+answer.String()+"/speech/0", nil); status != http.StatusOK {
		t.Fatalf("piece: %d", status)
	}
	if s := fake.Spoken(); len(s) != 1 || s[0].Text != "It agreed the budget.\n\nSee minutes." {
		t.Fatalf("spoken: %+v", s)
	}

	// Not Eve's chat; not an answer; not a message at all.
	for _, c := range []struct {
		who  *client
		path string
	}{
		{eve, "/api/chat/messages/" + answer.String() + "/speech"},
		{eve, "/api/chat/messages/" + answer.String() + "/speech/0"},
		{dana, "/api/chat/messages/" + question.String() + "/speech"},
		{dana, "/api/chat/messages/not-an-id/speech"},
	} {
		if status, _, _ := c.who.getRaw(c.path, nil); status != http.StatusNotFound {
			t.Fatalf("%s: %d", c.path, status)
		}
	}
	if len(fake.Spoken()) != 1 {
		t.Fatal("someone else's answer was read aloud")
	}
}
