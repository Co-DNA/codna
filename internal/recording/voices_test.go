package recording

import (
	"encoding/base64"
	"errors"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// voice is someone's voiceprint: a list of numbers of length one, the same
// for the same seed.
func voice(seed int64) []float32 {
	r := rand.New(rand.NewSource(seed))
	v := make([]float32, 32)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return unit(v)
}

// heard is the same voice on another day: close to it, not the same list.
func heard(v []float32, seed int64) []float32 {
	r := rand.New(rand.NewSource(seed))
	out := make([]float32, len(v))
	for i := range v {
		out[i] = v[i] + float32(0.05*r.NormFloat64())
	}
	return unit(out)
}

func unit(v []float32) []float32 {
	var sum float64
	for _, f := range v {
		sum += float64(f) * float64(f)
	}
	for i := range v {
		v[i] = float32(float64(v[i]) / math.Sqrt(sum))
	}
	return v
}

func b64(v []float32) string { return base64.StdEncoding.EncodeToString(printBytes(v)) }

// sounding is what a service that makes voiceprints sends with a transcript.
func sounding(model string, bySpeaker map[string][]float32) *transcribe.Voiceprints {
	out := &transcribe.Voiceprints{Model: model, Threshold: 0.65, Margin: 0.1}
	for sp, v := range bySpeaker {
		out.Prints = append(out.Prints, transcribe.Voiceprint{Speaker: sp, Print: b64(v), Seconds: 60})
	}
	return out
}

// recorded is a recording by actor whose transcript came back with these
// voiceprints: Speaker 1 and Speaker 2, as the fake service answers.
func (h *harness) recorded(actor domain.Actor, title string, v *transcribe.Voiceprints) Recording {
	h.t.Helper()
	me := h.actor
	h.actor = actor
	defer func() { h.actor = me }()
	h.fake.Result.Voiceprints = v
	rec := h.send(wav(5000, 3), 2048, CreateInput{Title: title, Filename: title + ".wav", Source: SourceBrowser})
	if !h.step() {
		h.t.Fatal("nothing to do")
	}
	for _, j := range h.fake.Jobs() {
		h.fake.Finish(j.ID)
	}
	h.work()
	got := h.get(rec.ID)
	if got.Status != StatusDone {
		h.t.Fatalf("status %s (%s)", got.Status, got.Error)
	}
	return got
}

func (h *harness) pageOf(actor domain.Actor, r Recording) (string, map[string]any, int32) {
	h.t.Helper()
	d, err := h.docs.Get(h.ctx, actor, r.Address)
	if err != nil {
		h.t.Fatal(err)
	}
	return d.Content, d.FrontmatterExtra, d.Version
}

// The whole of it: say once who a speaker is, and the next recording that
// has their voice in it says so by itself.
func TestANamedVoiceIsNamedInTheNextRecording(t *testing.T) {
	h := newHarness(t, true)
	tornike, nino, stranger := voice(1), voice(2), voice(3)

	first := h.recorded(h.actor, "Monday", sounding("m1", map[string][]float32{"Speaker 1": tornike, "Speaker 2": nino}))
	if !reflect.DeepEqual(first.VoicedSpeakers, []string{"Speaker 1", "Speaker 2"}) {
		t.Fatalf("voiced speakers %v", first.VoicedSpeakers)
	}
	if content, meta, _ := h.pageOf(h.actor, first); !strings.HasPrefix(content, "**Speaker 1** (0:00) ") || meta[metaRecognised] != nil {
		t.Fatalf("nobody is known yet:\n%s\n%v", content, meta)
	}
	// The voiceprints are not on the page: they stay with the recording.
	if _, meta, _ := h.pageOf(h.actor, first); meta["voiceprints"] != nil {
		t.Fatalf("voiceprints in the page's frontmatter: %v", meta)
	}

	naming, err := h.svc.NameSpeaker(h.ctx, h.actor, *first.Document, "Speaker 1", "Tornike", true)
	if err != nil {
		t.Fatal(err)
	}
	if !naming.Voiced || naming.Remembered != 1 {
		t.Fatalf("naming: %+v", naming)
	}
	if !reflect.DeepEqual(naming.Recording.VoicedSpeakers, []string{"Tornike", "Speaker 2"}) {
		t.Fatalf("voiced speakers after naming %v", naming.Recording.VoicedSpeakers)
	}
	voices, err := h.svc.Voices(h.ctx, h.actor)
	if err != nil || len(voices) != 1 || voices[0].Name != "Tornike" || voices[0].Samples != 1 || voices[0].Seconds != 60 {
		t.Fatalf("voices %+v %v", voices, err)
	}

	// Another day: the engine numbers the speakers the other way round, and
	// there is someone new. Tornike is named; nobody else is.
	second := h.recorded(h.actor, "Tuesday", sounding("m1", map[string][]float32{"Speaker 1": stranger, "Speaker 2": heard(tornike, 11)}))
	content, meta, version := h.pageOf(h.actor, second)
	want := "**Speaker 1** (0:00) Let's start with the budget. It is over by a tenth.\n\n" +
		"**Tornike** (0:09) I sent the numbers on Friday.\n\n" +
		"**Speaker 1** (1:10) Then we are agreed.\n"
	if content != want || version != 2 {
		t.Fatalf("v%d:\n%s", version, content)
	}
	if !reflect.DeepEqual(meta["speakers"], []any{"Speaker 1", "Tornike"}) ||
		!reflect.DeepEqual(meta[metaRecognised], map[string]any{"Tornike": []any{"Speaker 2"}}) || meta[metaNamedSpeakers] != nil {
		t.Fatalf("frontmatter: %v", meta)
	}
	if !reflect.DeepEqual(second.VoicedSpeakers, []string{"Speaker 1", "Tornike"}) {
		t.Fatalf("voiced speakers %v", second.VoicedSpeakers)
	}

	// Saying "yes, that is Tornike" makes the name theirs, not the voice's,
	// and the voice is known from two recordings now.
	if naming, err = h.svc.NameSpeaker(h.ctx, h.actor, *second.Document, "Tornike", "Tornike", true); err != nil || naming.Remembered != 1 {
		t.Fatalf("confirming: %+v %v", naming, err)
	}
	content, meta, version = h.pageOf(h.actor, second)
	if content != want || version != 3 || meta[metaRecognised] != nil ||
		!reflect.DeepEqual(meta[metaNamedSpeakers], map[string]any{"Tornike": []any{"Speaker 2"}}) {
		t.Fatalf("after confirming, v%d: %v", version, meta)
	}
	if voices, _ = h.svc.Voices(h.ctx, h.actor); len(voices) != 1 || voices[0].Samples != 2 {
		t.Fatalf("voices %+v", voices)
	}

	// The voices someone named are theirs: a colleague's recording of the
	// same people names nobody, and they see no voices.
	other := h.person("colleague@codna.test")
	theirs := h.recorded(other, "Theirs", sounding("m1", map[string][]float32{"Speaker 1": heard(tornike, 12), "Speaker 2": nino}))
	me := h.actor
	h.actor = other
	if content, meta, _ := h.pageOf(other, theirs); strings.Contains(content, "Tornike") || meta[metaRecognised] != nil {
		t.Fatalf("a colleague's recording was named from someone else's voices:\n%s", content)
	}
	h.actor = me
	if voices, err := h.svc.Voices(h.ctx, other); err != nil || len(voices) != 0 {
		t.Fatalf("a colleague sees %+v %v", voices, err)
	}

	// A voice named wrongly is put right by hand, and the right name is
	// what is remembered of that speaker.
	third := h.recorded(h.actor, "Wednesday", sounding("m1", map[string][]float32{"Speaker 1": heard(tornike, 13), "Speaker 2": nino}))
	if content, _, _ := h.pageOf(h.actor, third); !strings.HasPrefix(content, "**Tornike** (0:00) ") {
		t.Fatalf("not named:\n%s", content)
	}
	if naming, err = h.svc.NameSpeaker(h.ctx, h.actor, *third.Document, "Tornike", "Levan", true); err != nil || naming.Remembered != 1 {
		t.Fatalf("putting a name right: %+v %v", naming, err)
	}
	_, meta, _ = h.pageOf(h.actor, third)
	if meta[metaRecognised] != nil || !reflect.DeepEqual(meta[metaNamedSpeakers], map[string]any{"Levan": []any{"Speaker 1"}}) {
		t.Fatalf("after putting it right: %v", meta)
	}
	if voices, _ = h.svc.Voices(h.ctx, h.actor); len(voices) != 2 || voices[0].Name != "Levan" || voices[1].Samples != 2 {
		t.Fatalf("voices %+v", voices)
	}

	// Forgotten, a voice is nobody's again.
	if err := h.svc.ForgetVoice(h.ctx, h.actor, "Tornike"); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.ForgetVoice(h.ctx, h.actor, "Levan"); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.ForgetVoice(h.ctx, h.actor, "Tornike"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("forgetting twice: %v", err)
	}
	fourth := h.recorded(h.actor, "Thursday", sounding("m1", map[string][]float32{"Speaker 1": heard(tornike, 14), "Speaker 2": nino}))
	if content, _, _ := h.pageOf(h.actor, fourth); strings.Contains(content, "Tornike") || strings.Contains(content, "Levan") {
		t.Fatalf("a forgotten voice was named:\n%s", content)
	}
	// The transcripts that carry the name keep it.
	if content, _, _ := h.pageOf(h.actor, second); !strings.Contains(content, "**Tornike** (0:09)") {
		t.Fatalf("forgetting a voice changed a transcript:\n%s", content)
	}
}

// Naming can leave the voice out, take back what was kept, and never keeps
// a voice under one of the engine's own labels.
func TestWhatIsRememberedOfAVoiceIsTheNamersToSay(t *testing.T) {
	h := newHarness(t, true)
	rec := h.recorded(h.actor, "Monday", sounding("m1", map[string][]float32{"Speaker 1": voice(1), "Speaker 2": voice(2)}))
	doc := *rec.Document
	count := func() map[string]int {
		voices, err := h.svc.Voices(h.ctx, h.actor)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, v := range voices {
			out[v.Name] = v.Samples
		}
		return out
	}

	// Named, and asked not to remember.
	if n, err := h.svc.NameSpeaker(h.ctx, h.actor, doc, "Speaker 1", "Nino", false); err != nil || !n.Voiced || n.Remembered != 0 || len(count()) != 0 {
		t.Fatalf("named without remembering: %+v %v %v", n, err, count())
	}
	// The same name again, to be remembered after all: no new version.
	if n, err := h.svc.NameSpeaker(h.ctx, h.actor, doc, "Nino", "Nino", true); err != nil || n.Remembered != 1 {
		t.Fatalf("remembering after all: %+v %v", n, err)
	}
	if d := h.page(rec); d.Version != 3 {
		t.Fatalf("v%d", d.Version)
	}
	// Called something else: the one voiceprint is under the new name.
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, doc, "Nino", "Nino Beridze", true); err != nil {
		t.Fatal(err)
	}
	if got := count(); !reflect.DeepEqual(got, map[string]int{"Nino Beridze": 1}) {
		t.Fatalf("after another name: %v", got)
	}
	// The engine split her in two: both voiceprints are hers.
	if n, err := h.svc.NameSpeaker(h.ctx, h.actor, doc, "Speaker 2", "Nino Beridze", true); err != nil || n.Remembered != 2 {
		t.Fatalf("two labels, one person: %+v %v", n, err)
	}
	// And taken back.
	if n, err := h.svc.NameSpeaker(h.ctx, h.actor, doc, "Nino Beridze", "Nino Beridze", false); err != nil || n.Remembered != 0 || len(count()) != 0 {
		t.Fatalf("taken back: %+v %v %v", n, err, count())
	}

	// One of the engine's labels names nobody: nothing is kept under it.
	other := h.recorded(h.actor, "Tuesday", sounding("m1", map[string][]float32{"Speaker 1": voice(5), "Speaker 2": voice(6)}))
	if n, err := h.svc.NameSpeaker(h.ctx, h.actor, *other.Document, "Speaker 2", "Speaker 1", true); err != nil || n.Remembered != 0 || len(count()) != 0 {
		t.Fatalf("folded into an engine label: %+v %v %v", n, err, count())
	}
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, *other.Document, "Speaker 1", "Levan", true); err != nil {
		t.Fatal(err)
	}
	if got := count(); !reflect.DeepEqual(got, map[string]int{"Levan": 2}) {
		t.Fatalf("named: %v", got)
	}
	if n, err := h.svc.NameSpeaker(h.ctx, h.actor, *other.Document, "Levan", "Speaker 1", true); err != nil || n.Remembered != 0 || len(count()) != 0 {
		t.Fatalf("named back to the engine's label: %+v %v %v", n, err, count())
	}

	// An unattended run neither lists nor forgets voices.
	unattended := h.actor
	unattended.Unattended = true
	if _, err := h.svc.Voices(h.ctx, unattended); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an unattended run listing voices: %v", err)
	}
	if err := h.svc.ForgetVoice(h.ctx, unattended, "Levan"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an unattended run forgetting a voice: %v", err)
	}
}

// A speaker is given a name only when their voice is close to that person's
// and to nobody else's.
func TestMatchVoices(t *testing.T) {
	a, b, c := voice(1), voice(2), voice(3)
	prints := func(m map[string][]float32) *recordingVoiceprints {
		return keptVoiceprints(transcribe.Result{Speakers: []string{"Speaker 1", "Speaker 2", "Speaker 3"}, Voiceprints: sounding("m1", m)})
	}
	names := func(ms []voiceMatch) map[string]string {
		out := map[string]string{}
		for _, m := range ms {
			out[m.label] = m.name
		}
		return out
	}
	known := map[string][][]float32{"Ana": {a}, "Beka": {b}}

	got := names(matchVoices(prints(map[string][]float32{"Speaker 1": heard(b, 1), "Speaker 2": c, "Speaker 3": heard(a, 2)}), known, nil))
	if !reflect.DeepEqual(got, map[string]string{"Speaker 1": "Beka", "Speaker 3": "Ana"}) {
		t.Fatalf("got %v", got)
	}
	// A stranger is nobody, however few people are known.
	if got := matchVoices(prints(map[string][]float32{"Speaker 1": c}), known, nil); got != nil {
		t.Fatalf("a stranger was named: %+v", got)
	}
	// Two speakers who both sound like Ana: the closer one is Ana, the other nobody.
	got = names(matchVoices(prints(map[string][]float32{"Speaker 1": heard(a, 3), "Speaker 2": a}), known, nil))
	if !reflect.DeepEqual(got, map[string]string{"Speaker 2": "Ana"}) {
		t.Fatalf("got %v", got)
	}
	// Two people who sound alike: a voice close to both is neither.
	twins := map[string][][]float32{"Ana": {a}, "Anano": {heard(a, 4)}}
	if got := matchVoices(prints(map[string][]float32{"Speaker 1": heard(a, 5)}), twins, nil); got != nil {
		t.Fatalf("named one of two alike: %+v", got)
	}
	// Known from two recordings: the closer of her voiceprints counts.
	twice := map[string][][]float32{"Ana": {c, a}, "Beka": {b}}
	if got := names(matchVoices(prints(map[string][]float32{"Speaker 1": heard(a, 6)}), twice, nil)); got["Speaker 1"] != "Ana" {
		t.Fatalf("got %v", got)
	}
	// A name the transcript already uses is not given to a second speaker.
	if got := matchVoices(prints(map[string][]float32{"Speaker 1": a}), known, []string{"Ana", "Speaker 1"}); got != nil {
		t.Fatalf("a name given twice: %+v", got)
	}
	// Voiceprints of another size are another model's.
	if got := matchVoices(prints(map[string][]float32{"Speaker 1": a}), map[string][][]float32{"Ana": {a[:16]}}, nil); got != nil {
		t.Fatalf("matched across sizes: %+v", got)
	}
	// A service that gave no threshold to go by names nobody.
	loose := prints(map[string][]float32{"Speaker 1": a})
	loose.Threshold = 0
	if got := matchVoices(loose, known, nil); got != nil {
		t.Fatalf("matched with no threshold: %+v", got)
	}
}

// What a service sends is kept only when it is a voiceprint of a speaker the
// transcript has.
func TestKeptVoiceprints(t *testing.T) {
	good := voice(1)
	res := transcribe.Result{Speakers: []string{"Speaker 1", "Speaker 2"}, Voiceprints: &transcribe.Voiceprints{
		Model: " m1 ", Threshold: 0.65, Margin: 0.1,
		Prints: []transcribe.Voiceprint{
			{Speaker: "Speaker 1", Print: b64([]float32{3, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}), Seconds: 20},
			{Speaker: "Speaker 2", Print: "not base64!"},
			{Speaker: "Speaker 3", Print: b64(good)},
			{Speaker: "Speaker 2", Print: b64(make([]float32, 32))},
			{Speaker: "Speaker 2", Print: b64(good[:4])},
		},
	}}
	v := keptVoiceprints(res)
	if v == nil || v.Model != "m1" || len(v.Prints) != 1 || v.Prints["Speaker 1"].Seconds != 20 {
		t.Fatalf("kept %+v", v)
	}
	// Brought to length one.
	if p, ok := readPrint(v.Prints["Speaker 1"].Print); !ok || math.Abs(float64(p[0])-0.6) > 1e-6 || math.Abs(float64(p[1])-0.8) > 1e-6 {
		t.Fatalf("print %v", p)
	}
	res.Voiceprints.Model = ""
	if keptVoiceprints(res) != nil || keptVoiceprints(transcribe.Result{}) != nil {
		t.Fatal("kept voiceprints of no model")
	}
}

// A voice named in someone else's recording is the namer's: it is known in
// the recordings they add themself, and not in the owner's, who named nobody.
func TestAVoiceNamedInASharedRecordingIsTheNamers(t *testing.T) {
	h := newHarness(t, true)
	nino, levan := voice(21), voice(22)
	reader := h.person("invited@codna.test")

	theirs := h.recorded(h.actor, "Monday", sounding("m1", map[string][]float32{"Speaker 1": nino, "Speaker 2": levan}))
	h.shareWith(theirs, reader)
	if v, _ := h.svc.ForDocument(h.ctx, reader, *theirs.Document); !reflect.DeepEqual(v.VoicedSpeakers, []string{"Speaker 1", "Speaker 2"}) {
		t.Fatalf("a reader is shown these voices to remember: %v", v.VoicedSpeakers)
	}
	naming, err := h.svc.NameSpeaker(h.ctx, reader, *theirs.Document, "Speaker 1", "Nino", true)
	if err != nil || !naming.Voiced || naming.Remembered != 1 {
		t.Fatalf("a reader naming: %+v %v", naming, err)
	}
	if voices, err := h.svc.Voices(h.ctx, reader); err != nil || len(voices) != 1 || voices[0].Name != "Nino" {
		t.Fatalf("the reader's voices %+v %v", voices, err)
	}
	if voices, err := h.svc.Voices(h.ctx, h.actor); err != nil || len(voices) != 0 {
		t.Fatalf("the owner's voices %+v %v", voices, err)
	}

	// The owner's next recording of the same people names nobody by voice.
	next := h.recorded(h.actor, "Tuesday", sounding("m1", map[string][]float32{"Speaker 1": heard(nino, 31), "Speaker 2": levan}))
	if content, meta, _ := h.pageOf(h.actor, next); strings.Contains(content, "Nino") || meta[metaRecognised] != nil {
		t.Fatalf("the owner's recording was named from a reader's voices:\n%s", content)
	}
	// The reader's own recording does.
	mine := h.recorded(reader, "Mine", sounding("m1", map[string][]float32{"Speaker 1": heard(nino, 32), "Speaker 2": levan}))
	if content, meta, _ := h.pageOf(reader, mine); !strings.HasPrefix(content, "**Nino** (0:00) ") ||
		!reflect.DeepEqual(meta[metaRecognised], map[string]any{"Nino": []any{"Speaker 1"}}) {
		t.Fatalf("the reader's recording was not named:\n%s\n%v", content, meta)
	}

	// Named without remembering, a reader forgets what they kept of that
	// speaker, and nothing of the owner's is touched.
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, *theirs.Document, "Speaker 2", "Levan", true); err != nil {
		t.Fatal(err)
	}
	if naming, err = h.svc.NameSpeaker(h.ctx, reader, *theirs.Document, "Nino", "Nino", false); err != nil || naming.Remembered != 0 {
		t.Fatalf("forgetting: %+v %v", naming, err)
	}
	if voices, _ := h.svc.Voices(h.ctx, reader); len(voices) != 0 {
		t.Fatalf("the reader still keeps %+v", voices)
	}
	if voices, _ := h.svc.Voices(h.ctx, h.actor); len(voices) != 1 || voices[0].Name != "Levan" {
		t.Fatalf("the owner keeps %+v", voices)
	}
}
