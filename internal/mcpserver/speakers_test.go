package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// aVoice is someone's voiceprint as the transcription service sends one: a
// list of numbers of length one, the same for the same seed, and a little
// off for another day.
func aVoice(seed, day int64) string {
	r, drift := rand.New(rand.NewSource(seed)), rand.New(rand.NewSource(1000+day))
	v := make([]float64, 32)
	var sum float64
	for i := range v {
		v[i] = r.NormFloat64() + 0.05*drift.NormFloat64()
		sum += v[i] * v[i]
	}
	var b bytes.Buffer
	for _, f := range v {
		_ = binary.Write(&b, binary.LittleEndian, float32(f/math.Sqrt(sum)))
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// record uploads a recording for actor and waits for its transcript, which
// comes back with Speaker 1 and Speaker 2 and these voiceprints of them.
func (h *harness) record(t *testing.T, actor domain.Actor, title string, voices map[string]string) recording.Recording {
	t.Helper()
	ctx := context.Background()
	h.scribe.Result.Voiceprints = nil
	if voices != nil {
		v := &transcribe.Voiceprints{Model: "test-voices", Threshold: 0.65, Margin: 0.1}
		for speaker, print := range voices {
			v.Prints = append(v.Prints, transcribe.Voiceprint{Speaker: speaker, Print: print, Seconds: 40})
		}
		h.scribe.Result.Voiceprints = v
	}
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(36+4000))
	wav.WriteString("WAVEfmt ")
	for _, f := range []any{uint32(16), uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16)} {
		_ = binary.Write(&wav, binary.LittleEndian, f)
	}
	wav.WriteString("data")
	_ = binary.Write(&wav, binary.LittleEndian, uint32(4000))
	for i := 0; i < 4000; i++ {
		wav.WriteByte(byte(i) ^ byte(len(title)))
	}
	rec, err := h.recordings.Upload(ctx, actor, title+".wav", title, &wav)
	if err != nil {
		t.Fatalf("upload %s: %v", title, err)
	}
	for i := 0; i < 50; i++ {
		if _, err := st.Pool().Exec(ctx, `UPDATE recordings SET check_at = now() WHERE status IN ('queued','transcribing')`); err != nil {
			t.Fatal(err)
		}
		worked, err := h.recordings.RunOnce(ctx)
		if err != nil {
			t.Fatalf("transcribing %s: %v", title, err)
		}
		if !worked {
			break
		}
	}
	got, err := h.recordings.Get(ctx, actor, rec.ID)
	if err != nil || got.Status != recording.StatusDone {
		t.Fatalf("%s: status %s (%s) %v", title, got.Status, got.Error, err)
	}
	return got
}

type namedSpeaker struct {
	Address    string   `json:"address"`
	Version    int32    `json:"version"`
	Speakers   []string `json:"speakers"`
	Remembered bool     `json:"remembered"`
}

// nameSpeaker calls name_speaker once, for what it tells the tool in words
// and in data.
func nameSpeaker(t *testing.T, s *mcp.ClientSession, args map[string]any) (string, namedSpeaker) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "name_speaker", Arguments: args})
	if err != nil {
		t.Fatalf("name_speaker: %v", err)
	}
	var said strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			said.WriteString(tc.Text)
		}
	}
	if res.IsError {
		t.Fatalf("name_speaker refused: %s", said.String())
	}
	var out namedSpeaker
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("name_speaker output: %v", err)
	}
	return said.String(), out
}

// The person tells their AI tool who Speaker 1 is. The tool says so, the
// voice is remembered, and their next recording names it by itself.
func TestAnAIToolNamesASpeakerAndTheVoiceIsRemembered(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-dana", "dana@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	tornike, nino, stranger := int64(1), int64(2), int64(3)

	monday := h.record(t, dana, "Monday", map[string]string{"Speaker 1": aVoice(tornike, 1), "Speaker 2": aVoice(nino, 1)})

	said, named := nameSpeaker(t, session, map[string]any{"document": monday.Address, "speaker": "Speaker 1", "name": "Tornike"})
	if !named.Remembered || named.Version != 3 || !reflect.DeepEqual(named.Speakers, []string{"Tornike", "Speaker 2"}) {
		t.Fatalf("named: %+v", named)
	}
	if !strings.Contains(said, "Speaker 1 is Tornike") || !strings.Contains(said, "Their voice is remembered") {
		t.Errorf("the tool was told: %q", said)
	}
	page, err := h.docs.Get(context.Background(), dana, monday.Address)
	if err != nil || !strings.HasPrefix(page.Content, "**Tornike** (0:00) ") {
		t.Fatalf("the page after naming: %v\n%s", err, page.Content)
	}

	// Another day: the same voice, and somebody new.
	friday := h.record(t, dana, "Friday", map[string]string{"Speaker 1": aVoice(stranger, 2), "Speaker 2": aVoice(tornike, 2)})
	page, err = h.docs.Get(context.Background(), dana, friday.Address)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.Content, "**Tornike** (0:09) ") || !strings.HasPrefix(page.Content, "**Speaker 1** (0:00) ") {
		t.Fatalf("the next recording:\n%s", page.Content)
	}
	if got := page.FrontmatterExtra["recognised_speakers"]; !reflect.DeepEqual(got, map[string]any{"Tornike": []any{"Speaker 2"}}) {
		t.Fatalf("recognised_speakers %v", got)
	}

	// The voice got it wrong, the person says: the tool puts it right, and
	// with remember off nothing of this speaker is kept.
	said, named = nameSpeaker(t, session, map[string]any{"document": friday.Address, "speaker": "Tornike", "name": "Levan", "remember": false})
	if named.Remembered || !reflect.DeepEqual(named.Speakers, []string{"Speaker 1", "Levan"}) {
		t.Fatalf("put right: %+v", named)
	}
	if !strings.Contains(said, "Their voice is not kept") {
		t.Errorf("the tool was told: %q", said)
	}
	voices, err := h.recordings.Voices(context.Background(), dana)
	if err != nil || len(voices) != 1 || voices[0].Name != "Tornike" || voices[0].Samples != 1 {
		t.Fatalf("voices kept: %+v %v", voices, err)
	}

	// A speaker the transcript does not have: the tool is told who it has.
	if out, isErr := call(t, session, "name_speaker", map[string]any{"document": friday.Address, "speaker": "Speaker 7", "name": "Nino"}); !isErr || !strings.Contains(out, "Speaker 1, Levan") {
		t.Errorf("naming nobody: %q", out)
	}
}

// A service that sends no voiceprints: the name is given, and the tool is
// told the voice is not remembered.
func TestNamingASpeakerWithNoVoiceprint(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-dana", "dana@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	rec := h.record(t, dana, "Standup", nil)

	said, named := nameSpeaker(t, session, map[string]any{"document": rec.Address, "speaker": "Speaker 2", "name": "Nino Beridze"})
	if named.Remembered || !reflect.DeepEqual(named.Speakers, []string{"Speaker 1", "Nino Beridze"}) {
		t.Fatalf("named: %+v", named)
	}
	if !strings.Contains(said, "No voiceprint of this speaker came with the recording") {
		t.Errorf("the tool was told: %q", said)
	}
}

// Someone who can read a transcript says who is in it, through their own
// tool in a conversation: not someone it is not shared with, not a run
// nobody watches, and not an agent.
func TestOnlyAReadersOwnToolNamesASpeaker(t *testing.T) {
	h := setup(t)
	h.connect(t, "sub-dana", "dana@acme.test")
	erins := h.connect(t, "sub-erin", "erin@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	rec := h.record(t, dana, "Board call", map[string]string{"Speaker 1": aVoice(1, 1)})
	args := map[string]any{"document": rec.Address, "speaker": "Speaker 1", "name": "Somebody"}

	if out, isErr := call(t, erins, "name_speaker", args); !isErr {
		t.Errorf("someone it is not shared with named a speaker: %q", out)
	}
	if out, isErr := call(t, h.connectUnattended(t, "sub-dana", "dana@acme.test"), "name_speaker", args); !isErr {
		t.Errorf("an unattended run named a speaker: %q", out)
	}
	page, err := h.docs.Get(context.Background(), dana, rec.Address)
	if err != nil || page.Version != 2 || !strings.HasPrefix(page.Content, "**Speaker 1** (0:00) ") {
		t.Fatalf("the page changed: v%d %v\n%s", page.Version, err, page.Content)
	}
	if voices, _ := h.recordings.Voices(context.Background(), dana); len(voices) != 0 {
		t.Fatalf("voices kept: %+v", voices)
	}

	// Shared with Erin, to read: her tool says who the speaker is, and the
	// voice is hers to know in her own recordings.
	share(t, h, dana, rec.Document.String(), "erin@acme.test", domain.PermissionRead)
	said, named := nameSpeaker(t, erins, args)
	if !named.Remembered || !reflect.DeepEqual(named.Speakers, []string{"Somebody", "Speaker 2"}) || named.Version != 3 {
		t.Fatalf("a reader named: %+v", named)
	}
	if !strings.Contains(said, "in this person's own later recordings") {
		t.Errorf("the tool was told: %q", said)
	}
	erin := actorFor(t, h, "erin@acme.test")
	if voices, _ := h.recordings.Voices(context.Background(), erin); len(voices) != 1 || voices[0].Name != "Somebody" {
		t.Fatalf("the reader's voices: %+v", voices)
	}
	if voices, _ := h.recordings.Voices(context.Background(), dana); len(voices) != 0 {
		t.Fatalf("the owner's voices: %+v", voices)
	}
}
