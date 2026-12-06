package recording

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
)

// transcribed is a recording whose transcript has arrived: Speaker 1 and
// Speaker 2, as the fake service answers.
func (h *harness) transcribed() Recording {
	h.t.Helper()
	rec := h.send(wav(5000, 3), 2048, CreateInput{Title: "Standup", Filename: "standup.wav", Source: SourceBrowser})
	if !h.step() {
		h.t.Fatal("nothing to do")
	}
	h.fake.Finish(h.fake.Jobs()[0].ID)
	h.work()
	got := h.get(rec.ID)
	if got.Status != StatusDone {
		h.t.Fatalf("status %s (%s)", got.Status, got.Error)
	}
	return got
}

// Whoever added a recording says who a speaker is, and every paragraph of
// theirs carries the name in the page's next version; the words stay.
func TestNamingASpeaker(t *testing.T) {
	h := newHarness(t, true)
	rec := h.transcribed()
	if !rec.CanNameSpeakers {
		t.Fatal("whoever added it should be able to name its speakers")
	}

	naming, err := h.svc.NameSpeaker(h.ctx, h.actor, *rec.Document, "Speaker 1", "  Nino   Beridze ", true)
	if err != nil {
		t.Fatal(err)
	}
	got := naming.Recording
	// The service sent no voiceprints with this transcript: nothing to remember.
	if naming.Voiced || naming.Remembered != 0 || got.VoicedSpeakers != nil {
		t.Fatalf("a voice remembered with no voiceprint: %+v", naming)
	}
	if got.Status != StatusDone || !got.CanNameSpeakers {
		t.Fatalf("after naming: %+v", got)
	}
	d := h.page(got)
	want := "**Nino Beridze** (0:00) Let's start with the budget. It is over by a tenth.\n\n" +
		"**Speaker 2** (0:09) I sent the numbers on Friday.\n\n" +
		"**Nino Beridze** (1:10) Then we are agreed.\n"
	if d.Version != 3 || d.Content != want {
		t.Fatalf("v%d:\n%s", d.Version, d.Content)
	}
	if got := meta(t, d, "speakers"); !reflect.DeepEqual(got, []any{"Nino Beridze", "Speaker 2"}) {
		t.Fatalf("speakers %v", got)
	}
	if got := meta(t, d, "named_speakers"); !reflect.DeepEqual(got, map[string]any{"Nino Beridze": []any{"Speaker 1"}}) {
		t.Fatalf("named_speakers %v", got)
	}
	// What the engine said of the recording is still there.
	if meta(t, d, "transcription") != "done" || meta(t, d, "length") != "1:15" || meta(t, d, "engine") == nil {
		t.Fatalf("frontmatter lost: %v", d.FrontmatterExtra)
	}

	// The same name again changes nothing.
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, *rec.Document, "Nino Beridze", "Nino Beridze", true); err != nil {
		t.Fatal(err)
	}
	if d := h.page(got); d.Version != 3 {
		t.Fatalf("naming someone what they are called filed v%d", d.Version)
	}

	// The engine split one person in two: the other label takes the name too.
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, *rec.Document, "Speaker 2", "Nino Beridze", true); err != nil {
		t.Fatal(err)
	}
	d = h.page(got)
	if d.Version != 4 || strings.Contains(d.Content, "Speaker") || strings.Count(d.Content, "**Nino Beridze** (") != 3 {
		t.Fatalf("v%d:\n%s", d.Version, d.Content)
	}
	if got := meta(t, d, "speakers"); !reflect.DeepEqual(got, []any{"Nino Beridze"}) {
		t.Fatalf("speakers %v", got)
	}
	if got := meta(t, d, "named_speakers"); !reflect.DeepEqual(got, map[string]any{"Nino Beridze": []any{"Speaker 1", "Speaker 2"}}) {
		t.Fatalf("named_speakers %v", got)
	}

	// A name given before can be given again, and a star in it stays a star.
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, *rec.Document, "Nino Beridze", "Nino *the boss*", true); err != nil {
		t.Fatal(err)
	}
	d = h.page(got)
	if !strings.HasPrefix(d.Content, `**Nino \*the boss\*** (0:00) Let's start`) {
		t.Fatalf("content:\n%s", d.Content)
	}
	if got := meta(t, d, "named_speakers"); !reflect.DeepEqual(got, map[string]any{"Nino *the boss*": []any{"Speaker 1", "Speaker 2"}}) {
		t.Fatalf("named_speakers %v", got)
	}
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, *rec.Document, "Nino *the boss*", "Nino", true); err != nil {
		t.Fatal(err)
	}
	if d = h.page(got); !strings.HasPrefix(d.Content, "**Nino** (0:00) ") {
		t.Fatalf("content:\n%s", d.Content)
	}
}

// Naming is for whoever added the recording, and for a person.
func TestOnlyWhoAddedItNamesItsSpeakers(t *testing.T) {
	h := newHarness(t, true)
	rec := h.transcribed()
	doc := *rec.Document

	other := h.person("reader@codna.test")
	if v, _ := h.svc.ForDocument(h.ctx, other, doc); v.CanNameSpeakers {
		t.Fatal("someone else is offered naming")
	}
	if _, err := h.svc.NameSpeaker(h.ctx, other, doc, "Speaker 1", "Nino", true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("someone else naming: %v", err)
	}
	unattended := h.actor
	unattended.Unattended = true
	if v, _ := h.svc.ForDocument(h.ctx, unattended, doc); v.CanNameSpeakers {
		t.Fatal("an unattended run is offered naming")
	}
	if _, err := h.svc.NameSpeaker(h.ctx, unattended, doc, "Speaker 1", "Nino", true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an unattended run naming: %v", err)
	}

	for _, c := range []struct{ speaker, name string }{
		{"Speaker 3", "Nino"},
		{"Speaker 1", "   "},
		{"Speaker 1", strings.Repeat("ნ", maxSpeakerName+1)},
	} {
		if _, err := h.svc.NameSpeaker(h.ctx, h.actor, doc, c.speaker, c.name, true); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("naming %q %q: %v", c.speaker, c.name, err)
		}
	}
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, doc, "Speaker 1", strings.Repeat("ნ", maxSpeakerName), true); err != nil {
		t.Fatalf("a name of %d characters: %v", maxSpeakerName, err)
	}
	if d := h.page(rec); d.Version != 3 {
		t.Fatalf("v%d after one name given", d.Version)
	}
}

// Until the transcript is here there is nobody to name.
func TestNobodyToNameBeforeTheTranscript(t *testing.T) {
	h := newHarness(t, true)
	rec := h.send(wav(5000, 3), 2048, CreateInput{Title: "Standup", Filename: "standup.wav", Source: SourceBrowser})
	h.step()
	got := h.get(rec.ID)
	if got.CanNameSpeakers {
		t.Fatal("naming offered before the transcript")
	}
	if _, err := h.svc.NameSpeaker(h.ctx, h.actor, *got.Document, "Speaker 1", "Nino", true); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("naming before the transcript: %v", err)
	}
}

func TestRenameSpeaker(t *testing.T) {
	page := "*This file was cut short.*\n\n" +
		"**Speaker 1** (0:00) He said **Speaker 1** (0:05) was late.\n\n" +
		"**Speaker 10** (0:09) Not me.\n\n" +
		"(0:20) Somebody the engine could not place.\n\n" +
		"**Speaker 1** said so.\n\n" +
		"**Speaker 1** (1:02:34) Then we are agreed.\n"
	want := "*This file was cut short.*\n\n" +
		"**Nino** (0:00) He said **Speaker 1** (0:05) was late.\n\n" +
		"**Speaker 10** (0:09) Not me.\n\n" +
		"(0:20) Somebody the engine could not place.\n\n" +
		"**Speaker 1** said so.\n\n" +
		"**Nino** (1:02:34) Then we are agreed.\n"
	if got := renameSpeaker(page, "Speaker 1", "Nino"); got != want {
		t.Fatalf("got:\n%s", got)
	}
}

func TestNamedAfter(t *testing.T) {
	type named = map[string][]string
	cases := []struct {
		what          string
		named         named
		recognised    named
		speakers      []string
		speaker, name string
		want          named
	}{
		{"a first name", named{}, nil, []string{"Speaker 1", "Speaker 2"}, "Speaker 1", "Nino",
			named{"Nino": {"Speaker 1"}}},
		{"another name for the same person", named{"Nino": {"Speaker 1"}}, nil, []string{"Nino", "Speaker 2"}, "Nino", "Nino Beridze",
			named{"Nino Beridze": {"Speaker 1"}}},
		{"two labels, one person", named{"Nino": {"Speaker 1"}}, nil, []string{"Nino", "Speaker 2"}, "Speaker 2", "Nino",
			named{"Nino": {"Speaker 1", "Speaker 2"}}},
		{"one label folded into another", named{}, nil, []string{"Speaker 1", "Speaker 2"}, "Speaker 2", "Speaker 1",
			named{"Speaker 1": {"Speaker 1", "Speaker 2"}}},
		{"named back to the engine's label", named{"Nino": {"Speaker 1"}}, nil, []string{"Nino", "Speaker 2"}, "Nino", "Speaker 1",
			named{}},
		{"others are left alone", named{"Nino": {"Speaker 1"}}, nil, []string{"Nino", "Speaker 2"}, "Speaker 2", "Levan",
			named{"Nino": {"Speaker 1"}, "Levan": {"Speaker 2"}}},
		{"a name given by voice, confirmed", named{}, named{"Nino": {"Speaker 1"}}, []string{"Nino", "Speaker 2"}, "Nino", "Nino",
			named{"Nino": {"Speaker 1"}}},
		{"a name given by voice, put right", named{}, named{"Nino": {"Speaker 1"}}, []string{"Nino", "Speaker 2"}, "Nino", "Levan",
			named{"Levan": {"Speaker 1"}}},
		{"another speaker joins one named by voice", named{}, named{"Nino": {"Speaker 1"}}, []string{"Nino", "Speaker 2"}, "Speaker 2", "Nino",
			named{"Nino": {"Speaker 1", "Speaker 2"}}},
	}
	for _, c := range cases {
		if got := namedAfter(c.named, c.recognised, c.speakers, c.speaker, c.name); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.what, got, c.want)
		}
	}
}
