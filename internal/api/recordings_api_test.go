package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/transcribe"
	"github.com/Co-DNA/codna/internal/transcribe/transcribetest"
	"github.com/google/uuid"
)

// withRecordings adds recordings, transcribed through fake when it is not
// nil, and hands the service back so a test can run its worker. Ingestion
// keeps the originals, so the two share one storage root, as in serve.
func withRecordings(t *testing.T, fake *transcribetest.Service, out **recording.Service) func(*api.Config) {
	return func(cfg *api.Config) {
		blobs, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cfg.Ingest = ingest.New(st, blobs)
		opts := []recording.Option{recording.WithBackoff(0)}
		if fake != nil {
			client, err := transcribe.New(fake.Start(), fake.Token, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(fake.Close)
			opts = append(opts, recording.WithTranscriber(client))
		}
		*out = recording.New(st, cfg.Ingest, blobs, opts...)
		cfg.Recordings = *out
	}
}

func wavBytes(n int) []byte {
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
		b.WriteByte(byte(i * 7))
	}
	return b.Bytes()
}

func (c *client) putPiece(id string, n int, data []byte) (int, map[string]any) {
	c.t.Helper()
	req, err := http.NewRequest("PUT", fmt.Sprintf("%s/api/recordings/%s/pieces/%d", srv.URL, id, n), bytes.NewReader(data))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var decoded map[string]any
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &decoded)
	return resp.StatusCode, decoded
}

func drain(t *testing.T, svc *recording.Service) {
	t.Helper()
	for i := 0; i < 20; i++ {
		if _, err := st.Pool().Exec(context.Background(), `UPDATE recordings SET check_at = now() WHERE status IN ('queued','transcribing')`); err != nil {
			t.Fatal(err)
		}
		worked, err := svc.RunOnce(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			return
		}
	}
}

func TestRecordingInPieces(t *testing.T) {
	fake := transcribetest.New()
	fake.AutoFinish = true
	fake.Policy.Retained = true
	fake.Policy.Notice = "Recordings here are kept to train speech recognition."
	var svc *recording.Service
	setup(t, withRecordings(t, fake, &svc))
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	status, body := c.do("GET", "/api/transcription", nil)
	if status != http.StatusOK || body["enabled"] != true || body["retained"] != true ||
		body["notice"] != fake.Policy.Notice || body["piece_bytes"] != float64(recording.MaxPieceBytes) {
		t.Fatalf("policy: %d %v", status, body)
	}

	status, body = c.do("POST", "/api/recordings", map[string]any{"title": "Weekly sync", "filename": "sync.webm", "source": "browser"})
	if status != http.StatusCreated {
		t.Fatalf("create: %d %v", status, body)
	}
	rec := body["recording"].(map[string]any)
	id := rec["id"].(string)
	if rec["status"] != "uploading" || rec["source"] != "browser" {
		t.Fatalf("created: %v", rec)
	}

	data := wavBytes(9000)
	if status, body := c.putPiece(id, 1, data[4000:]); status != http.StatusConflict || body["next"] != float64(0) {
		t.Fatalf("piece out of order: %d %v", status, body)
	}
	if status, body := c.putPiece(id, 0, data[:4000]); status != http.StatusOK {
		t.Fatalf("piece 0: %d %v", status, body)
	}
	if status, body := c.putPiece(id, 0, data[:4000]); status != http.StatusOK {
		t.Fatalf("piece 0 again: %d %v", status, body)
	}
	if status, body := c.putPiece(id, 1, data[4000:]); status != http.StatusOK || body["recording"].(map[string]any)["pieces"] != float64(2) {
		t.Fatalf("piece 1: %d %v", status, body)
	}

	// Still arriving: listed among uploads, with no ingestion yet.
	_, body = c.do("GET", "/api/me/ingestions", nil)
	rows := body["ingestions"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["transcription"] != "uploading" || rows[0].(map[string]any)["recording_id"] != id {
		t.Fatalf("ingestions while uploading: %v", rows)
	}
	_, body = c.do("GET", "/api/recordings?unfinished=true", nil)
	if list := body["recordings"].([]any); len(list) != 1 {
		t.Fatalf("unfinished: %v", list)
	}

	if status, body := c.do("POST", "/api/recordings/"+id+"/finish", map[string]any{"pieces": 2}); status != http.StatusAccepted {
		t.Fatalf("finish: %d %v", status, body)
	}
	drain(t, svc)

	status, body = c.do("GET", "/api/recordings/"+id, nil)
	rec = body["recording"].(map[string]any)
	if status != http.StatusOK || rec["status"] != "done" || rec["address"] == "" {
		t.Fatalf("after the worker: %d %v", status, rec)
	}
	address := rec["address"].(string)
	media := rec["media_url"].(string)

	_, body = c.do("GET", "/api/documents/by-address?address="+address, nil)
	doc := body["document"].(map[string]any)
	if content := doc["content"].(string); !strings.Contains(content, "**Speaker 2** (0:09) I sent the numbers on Friday.") {
		t.Fatalf("transcript: %s", content)
	}
	onPage, _ := doc["recording"].(map[string]any)
	if onPage == nil || onPage["status"] != "done" || onPage["media_url"] != media || onPage["can_retry"] != false {
		t.Fatalf("the page's recording: %v", onPage)
	}
	if fm := doc["frontmatter"].(map[string]any); fm["kept_for_training"] != true || fm["language"] != "en" {
		t.Fatalf("frontmatter: %v", fm)
	}

	// The recording itself, served to whoever reads the page, with ranges.
	req, _ := http.NewRequest("GET", srv.URL+media, nil)
	req.Header.Set("Range", "bytes=0-3")
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	head, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(head) != "RIFF" ||
		resp.Header.Get("Content-Type") != "audio/wav" || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("media: %d %q %v", resp.StatusCode, head, resp.Header)
	}

	// Someone the page is not shared with learns nothing of it.
	makeUser(t, "eve@codna.test", "Eve", testPassword)
	eve := newClient(t)
	eve.login("eve@codna.test", testPassword)
	if status, _ := eve.do("GET", media, nil); status != http.StatusNotFound {
		t.Fatalf("media for someone else: %d", status)
	}
	if status, _ := eve.do("GET", "/api/recordings/"+id, nil); status != http.StatusNotFound {
		t.Fatalf("recording for someone else: %d", status)
	}
	if status, _ := eve.putPiece(id, 2, data); status != http.StatusNotFound {
		t.Fatalf("piece from someone else: %d", status)
	}

	_, body = c.do("GET", "/api/me/ingestions", nil)
	rows = body["ingestions"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["transcription"] != "done" || rows[0].(map[string]any)["status"] != "ready" {
		t.Fatalf("ingestions when done: %v", rows)
	}
}

// Audio dropped on the upload page with everything else becomes a recording.
func TestUploadedAudioIsARecording(t *testing.T) {
	var svc *recording.Service
	setup(t, withRecordings(t, nil, &svc))
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("file", "interview.wav")
	_, _ = part.Write(wavBytes(2000))
	part, _ = w.CreateFormFile("file", "notes.md")
	_, _ = part.Write([]byte("# Notes\n\nPlain."))
	w.Close()
	req, _ := http.NewRequest("POST", srv.URL+"/api/ingest/upload", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Ingested []map[string]any `json:"ingested"`
		Failed   []map[string]any `json:"failed"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || len(out.Ingested) != 2 || len(out.Failed) != 0 {
		t.Fatalf("upload: %d %+v", resp.StatusCode, out)
	}
	audio := out.Ingested[0]
	if audio["converter"] != "transcription" || !strings.HasPrefix(audio["address"].(string), "raw:") ||
		!strings.Contains(audio["warning"].(string), "not transcribed") {
		t.Fatalf("the audio: %v", audio)
	}
	_, doc := c.do("GET", "/api/documents/by-address?address="+audio["address"].(string), nil)
	d := doc["document"].(map[string]any)
	if !strings.Contains(d["content"].(string), "not transcribed") || d["recording"].(map[string]any)["status"] != "untranscribed" {
		t.Fatalf("page: %v", d)
	}

	// Without a service there is nothing to retry with.
	id := d["recording"].(map[string]any)["id"].(string)
	if status, _ := c.do("POST", "/api/recordings/"+id+"/transcribe", nil); status != http.StatusBadRequest {
		t.Fatalf("retry with no service: %d", status)
	}
	status, policy := c.do("GET", "/api/transcription", nil)
	if status != http.StatusOK || policy["enabled"] != false || policy["recordings"] != true {
		t.Fatalf("policy with no service: %v", policy)
	}
}

// Whoever added a recording says who its speakers are, and so does someone
// it is shared with, of which whoever added it is told (docs/adr/0067).
func TestNamingASpeakerThroughTheAPI(t *testing.T) {
	fake := transcribetest.New()
	fake.AutoFinish = true
	var svc *recording.Service
	setup(t, withRecordings(t, fake, &svc))
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	makeUser(t, "eve@codna.test", "Eve", testPassword)
	makeUser(t, "mallory@codna.test", "Mallory", testPassword)
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	_, body := c.do("POST", "/api/recordings", map[string]any{"title": "Board call", "filename": "board.wav", "source": "upload"})
	id := body["recording"].(map[string]any)["id"].(string)
	if status, body := c.putPiece(id, 0, wavBytes(4000)); status != http.StatusOK {
		t.Fatalf("piece: %d %v", status, body)
	}
	if status, body := c.do("POST", "/api/recordings/"+id+"/finish", map[string]any{"pieces": 1}); status != http.StatusAccepted {
		t.Fatalf("finish: %d %v", status, body)
	}
	drain(t, svc)
	_, body = c.do("GET", "/api/recordings/"+id, nil)
	rec := body["recording"].(map[string]any)
	if rec["status"] != "done" || rec["can_name_speakers"] != true {
		t.Fatalf("after the worker: %v", rec)
	}
	address := rec["address"].(string)
	docID := rec["document_id"].(string)

	status, body := c.do("POST", "/api/documents/"+docID+"/speakers", map[string]any{"speaker": "Speaker 2", "name": "Levan Kiknadze"})
	if status != http.StatusOK || body["recording"].(map[string]any)["can_name_speakers"] != true {
		t.Fatalf("name: %d %v", status, body)
	}
	_, body = c.do("GET", "/api/documents/by-address?address="+address, nil)
	doc := body["document"].(map[string]any)
	content := doc["content"].(string)
	if !strings.Contains(content, "**Levan Kiknadze** (0:09) I sent the numbers on Friday.") ||
		!strings.Contains(content, "**Speaker 1** (0:00) ") || strings.Contains(content, "Speaker 2") {
		t.Fatalf("transcript: %s", content)
	}
	fm := doc["frontmatter"].(map[string]any)
	if got := fmt.Sprint(fm["speakers"]); got != "[Speaker 1 Levan Kiknadze]" {
		t.Fatalf("speakers: %v", got)
	}
	if got := fmt.Sprint(fm["named_speakers"]); got != "map[Levan Kiknadze:[Speaker 2]]" {
		t.Fatalf("named_speakers: %v", got)
	}
	if status, body := c.do("POST", "/api/documents/"+docID+"/speakers", map[string]any{"speaker": "Speaker 9", "name": "Nino"}); status != http.StatusBadRequest {
		t.Fatalf("naming nobody: %d %v", status, body)
	}

	// Shared to read: they were there too, and say who a speaker is.
	if status, body := c.do("POST", "/api/share", map[string]any{"documents": []string{address}, "recipient": "eve@codna.test", "permission": "read"}); status >= 300 {
		t.Fatalf("share: %d %v", status, body)
	}
	eve := newClient(t)
	eve.login("eve@codna.test", testPassword)
	_, body = eve.do("GET", "/api/documents/by-address?address="+address, nil)
	if onPage := body["document"].(map[string]any)["recording"].(map[string]any); onPage["can_name_speakers"] != true || onPage["mine"] != false {
		t.Fatalf("someone it is shared with is not offered naming: %v", onPage)
	}
	status, body = eve.do("POST", "/api/documents/"+docID+"/speakers", map[string]any{"speaker": "Speaker 1", "name": "Nino Beridze"})
	if status != http.StatusOK || body["recording"].(map[string]any)["mine"] != false {
		t.Fatalf("naming by a reader: %d %v", status, body)
	}
	_, body = c.do("GET", "/api/documents/by-address?address="+address, nil)
	if content := body["document"].(map[string]any)["content"].(string); !strings.Contains(content, "**Nino Beridze** (0:00) ") {
		t.Fatalf("after a reader named: %s", content)
	}
	// Whoever added it finds that in their inbox.
	_, body = c.do("GET", "/api/me/notifications", nil)
	told := false
	for _, n := range body["notifications"].([]any) {
		n := n.(map[string]any)
		if n["type"] == "recording.speakers_named" && n["payload"].(map[string]any)["by_name"] == "Eve" {
			told = true
		}
	}
	if !told {
		t.Fatalf("whoever added the recording was not told: %v", body)
	}
	// Not shared with at all: there is no such page.
	mallory := newClient(t)
	mallory.login("mallory@codna.test", testPassword)
	if status, body := mallory.do("POST", "/api/documents/"+docID+"/speakers", map[string]any{"speaker": "Speaker 1", "name": "Someone Else"}); status != http.StatusNotFound {
		t.Fatalf("naming by a stranger: %d %v", status, body)
	}
}

// aPrint is a voiceprint as the transcription service sends one: 32 numbers
// that point one way for one voice, and nearly the same way on another day.
func aPrint(voice int, day float32) string {
	var b bytes.Buffer
	for i := 0; i < 32; i++ {
		f := day * 0.02
		if i == voice {
			f = 1
		}
		_ = binary.Write(&b, binary.LittleEndian, f)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// Naming a speaker remembers their voice, the next recording names it, and
// what is remembered is the namer's to see and to forget.
func TestRememberedVoicesThroughTheAPI(t *testing.T) {
	fake := transcribetest.New()
	fake.AutoFinish = true
	var svc *recording.Service
	setup(t, withRecordings(t, fake, &svc))
	danaID := makeUser(t, "dana@codna.test", "Dana", testPassword).ID
	eveID := makeUser(t, "eve@codna.test", "Eve", testPassword).ID
	c := newClient(t)
	c.login("dana@codna.test", testPassword)

	record := func(title string, prints map[string]string) map[string]any {
		t.Helper()
		v := &transcribe.Voiceprints{Model: "test-voices", Threshold: 0.65, Margin: 0.1}
		for speaker, print := range prints {
			v.Prints = append(v.Prints, transcribe.Voiceprint{Speaker: speaker, Print: print, Seconds: 30})
		}
		fake.Result.Voiceprints = v
		_, body := c.do("POST", "/api/recordings", map[string]any{"title": title, "filename": title + ".wav", "source": "upload"})
		id := body["recording"].(map[string]any)["id"].(string)
		if status, body := c.putPiece(id, 0, wavBytes(4000+len(title))); status != http.StatusOK {
			t.Fatalf("piece: %d %v", status, body)
		}
		if status, body := c.do("POST", "/api/recordings/"+id+"/finish", map[string]any{"pieces": 1}); status != http.StatusAccepted {
			t.Fatalf("finish: %d %v", status, body)
		}
		drain(t, svc)
		_, body = c.do("GET", "/api/recordings/"+id, nil)
		rec := body["recording"].(map[string]any)
		if rec["status"] != "done" {
			t.Fatalf("%s after the worker: %v", title, rec)
		}
		return rec
	}

	monday := record("Monday", map[string]string{"Speaker 1": aPrint(1, 0), "Speaker 2": aPrint(2, 0)})
	if got := fmt.Sprint(monday["voiced_speakers"]); got != "[Speaker 1 Speaker 2]" {
		t.Fatalf("voiced_speakers: %v", got)
	}
	docID := monday["document_id"].(string)

	// Named for this page only: nothing is kept.
	status, body := c.do("POST", "/api/documents/"+docID+"/speakers", map[string]any{"speaker": "Speaker 2", "name": "Nino", "remember": false})
	if status != http.StatusOK || body["voiced"] != true || body["remembered"] != float64(0) {
		t.Fatalf("named without remembering: %d %v", status, body)
	}
	// Named, as it is by default: the voice is kept.
	status, body = c.do("POST", "/api/documents/"+docID+"/speakers", map[string]any{"speaker": "Speaker 1", "name": "Tornike"})
	if status != http.StatusOK || body["voiced"] != true || body["remembered"] != float64(1) {
		t.Fatalf("named: %d %v", status, body)
	}
	if got := fmt.Sprint(body["recording"].(map[string]any)["voiced_speakers"]); got != "[Tornike Nino]" {
		t.Fatalf("voiced_speakers after naming: %v", got)
	}
	_, body = c.do("GET", "/api/voices", nil)
	voices := body["voices"].([]any)
	if len(voices) != 1 || voices[0].(map[string]any)["name"] != "Tornike" || voices[0].(map[string]any)["samples"] != float64(1) {
		t.Fatalf("voices: %v", voices)
	}

	// Another day: Tornike's voice is named, Nino's is not.
	friday := record("Friday", map[string]string{"Speaker 1": aPrint(2, 1), "Speaker 2": aPrint(1, 1)})
	_, body = c.do("GET", "/api/documents/by-address?address="+friday["address"].(string), nil)
	doc := body["document"].(map[string]any)
	fm := doc["frontmatter"].(map[string]any)
	if got := fmt.Sprint(fm["speakers"]); got != "[Speaker 1 Tornike]" {
		t.Fatalf("speakers of the next recording: %v", got)
	}
	if got := fmt.Sprint(fm["recognised_speakers"]); got != "map[Tornike:[Speaker 2]]" {
		t.Fatalf("recognised_speakers: %v", got)
	}
	if fm["named_speakers"] != nil {
		t.Fatalf("a voice's name counted as a person's: %v", fm["named_speakers"])
	}

	// Somebody else sees none of it, and their recordings use none of it.
	eve := newClient(t)
	eve.login("eve@codna.test", testPassword)
	if _, body := eve.do("GET", "/api/voices", nil); len(body["voices"].([]any)) != 0 {
		t.Fatalf("someone else sees the voices: %v", body)
	}
	if status, _ := eve.do("POST", "/api/voices/forget", map[string]any{"name": "Tornike"}); status != http.StatusNotFound {
		t.Fatalf("someone else forgetting a voice: %d", status)
	}

	if status, body := c.do("POST", "/api/voices/forget", map[string]any{"name": "Tornike"}); status != http.StatusNoContent {
		t.Fatalf("forget: %d %v", status, body)
	}
	if _, body := c.do("GET", "/api/voices", nil); len(body["voices"].([]any)) != 0 {
		t.Fatalf("voices after forgetting: %v", body)
	}
	if status, _ := c.do("POST", "/api/voices/forget", map[string]any{"name": "Tornike"}); status != http.StatusNotFound {
		t.Fatalf("forgetting nobody: %d", status)
	}
	later := record("Later", map[string]string{"Speaker 1": aPrint(1, 2)})
	_, body = c.do("GET", "/api/documents/by-address?address="+later["address"].(string), nil)
	if fm := body["document"].(map[string]any)["frontmatter"].(map[string]any); fm["recognised_speakers"] != nil {
		t.Fatalf("a forgotten voice was named: %v", fm)
	}

	// When her account is switched off, the voices she kept go with it: the
	// one she named, and what her recordings kept of each speaker, which only
	// she could have named. Someone else's stay, and so does her transcript,
	// with the name in it.
	laterDoc := later["document_id"].(string)
	if status, body := c.do("POST", "/api/documents/"+laterDoc+"/speakers", map[string]any{"speaker": "Speaker 1", "name": "Levan"}); status != http.StatusOK || body["remembered"] != float64(1) {
		t.Fatalf("named: %d %v", status, body)
	}
	ctx := context.Background()
	if _, err := st.Pool().Exec(ctx, `INSERT INTO voiceprints (user_id, name, model, print) VALUES ($1, 'Giorgi', 'test-voices', '\x00')`, eveID); err != nil {
		t.Fatal(err)
	}
	kept := func(who uuid.UUID) (named, heard int) {
		t.Helper()
		if err := st.Pool().QueryRow(ctx, `SELECT (SELECT count(*) FROM voiceprints WHERE user_id = $1),
			(SELECT count(*) FROM recordings WHERE user_id = $1 AND voiceprints IS NOT NULL)`, who).Scan(&named, &heard); err != nil {
			t.Fatal(err)
		}
		return named, heard
	}
	if named, heard := kept(danaID); named != 1 || heard != 3 {
		t.Fatalf("before she leaves: %d named, %d recordings with voiceprints; want 1 and 3", named, heard)
	}
	m := managementClient(t)
	if status, body := m.do("POST", "/api/users/"+danaID.String()+"/active", map[string]bool{"active": false}); status != http.StatusOK {
		t.Fatalf("deactivate: %d %v", status, body)
	}
	if named, heard := kept(danaID); named != 0 || heard != 0 {
		t.Errorf("after she left: %d voices named and %d recordings' voiceprints are still kept", named, heard)
	}
	if named, _ := kept(eveID); named != 1 {
		t.Errorf("someone else's voices: %d, want the one she named", named)
	}
	var content string
	if err := st.Pool().QueryRow(ctx, `SELECT content FROM documents WHERE id = $1`, laterDoc).Scan(&content); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "**Levan**") {
		t.Errorf("her transcript lost the name she gave: %q", content)
	}
	// Back again, she starts with no voices, and her old recordings have
	// none to remember.
	if status, _ := m.do("POST", "/api/users/"+danaID.String()+"/active", map[string]bool{"active": true}); status != http.StatusOK {
		t.Fatalf("reactivate: %d", status)
	}
	back := newClient(t)
	back.login("dana@codna.test", testPassword)
	if _, body := back.do("GET", "/api/voices", nil); len(body["voices"].([]any)) != 0 {
		t.Errorf("voices after coming back: %v", body)
	}
	_, body = back.do("GET", "/api/recordings/"+later["id"].(string), nil)
	if got := body["recording"].(map[string]any)["voiced_speakers"]; got != nil && len(got.([]any)) != 0 {
		t.Errorf("voiced speakers of an old recording after coming back: %v", got)
	}
}
