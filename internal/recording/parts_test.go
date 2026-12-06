package recording

import (
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/meet"
	"github.com/Co-DNA/codna/internal/meet/meettest"
)

func TestMeetingTranscribedSoFarWhileTheCallGoesOn(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.Policy.Tracks = true
	h.fake.AutoFinish = true

	rec, id := h.startMeeting("Weekly sync")
	fake.Live(id, meet.Participant{Name: "Nino Beridze"}, meet.Participant{Name: "Levan (guest)", Guest: true})
	h.follow()
	if rec = h.get(rec.ID); !rec.Meeting.CanTranscribe {
		t.Fatalf("a meeting on can be transcribed so far: %+v", rec.Meeting)
	}

	// Asked from the page: the service cuts the recording there.
	p, err := h.svc.AskTranscript(h.ctx, h.actor, *rec.Document)
	if err != nil || p.N != 1 || p.Status != partCutting {
		t.Fatalf("asked: %+v %v", p, err)
	}
	if asked := fake.Asked(); len(asked) != 1 || asked[0] != id+"/recorder" {
		t.Fatalf("asked the service: %v", asked)
	}
	h.follow()
	if rec = h.get(rec.ID); len(rec.Meeting.Parts) != 1 || rec.Meeting.Parts[0].Status != partCutting {
		t.Fatalf("the part is being cut: %+v", rec.Meeting.Parts)
	}

	// Handed over, it is transcribed on its own, and the page shows it at once.
	t1, t2 := wav(3000, 1), wav(2000, 2)
	fake.Cut(id, 1, 95,
		meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1},
		meettest.Track{Speaker: "Levan (guest)", Offset: 63.4, ContentType: "audio/wav", Body: t2})
	h.follow() // sent
	h.follow() // transcribed
	rec = h.get(rec.ID)
	if rec.Status != StatusMeeting || len(rec.Meeting.Parts) != 1 || rec.Meeting.Parts[0].Status != partDone ||
		rec.Meeting.Parts[0].Until != 95 {
		t.Fatalf("the part should be transcribed while the call is on: %+v %+v", rec, rec.Meeting.Parts)
	}
	sent := h.fake.Sent()
	if len(sent) != 1 || len(sent[0].Tracks) != 2 || sent[0].Tracks[0].SHA256 != sum(t1) || sent[0].Tracks[1].Offset != 63.4 ||
		sent[0].Filename != "weekly-sync-part-1" {
		t.Fatalf("the part went as its tracks: %+v", sent)
	}
	d := h.page(rec)
	if !strings.Contains(d.Content, "This meeting is in progress. What was said up to 1:35 is transcribed below") ||
		!strings.Contains(d.Content, "**Nino Beridze** (0:00) This is Nino Beridze speaking.") ||
		!strings.Contains(d.Content, "**Levan (guest)** (1:03)") ||
		meta(t, d, "transcription") != "partial" || meta(t, d, "transcribed_until") != "1:35" {
		t.Fatalf("the page so far: %s %v", d.Content, d.FrontmatterExtra)
	}

	// A second part adds to it.
	if p, err = h.svc.AskTranscript(h.ctx, h.actor, *rec.Document); err != nil || p.N != 2 {
		t.Fatalf("asked again: %+v %v", p, err)
	}
	t3 := wav(2500, 3)
	fake.Cut(id, 2, 200, meettest.Track{Speaker: "Nino Beridze", Offset: 95, ContentType: "audio/wav", Body: t3})
	h.follow()
	h.follow()
	d = h.page(h.get(rec.ID))
	if !strings.Contains(d.Content, "up to 3:20") || !strings.Contains(d.Content, "(1:35) This is Nino Beridze speaking.") ||
		strings.Index(d.Content, "(1:03)") > strings.Index(d.Content, "(1:35)") {
		t.Fatalf("the page should hold both parts, in order: %s", d.Content)
	}

	// Over, the page keeps what was said so far.
	if err := h.svc.EndMeeting(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatal(err)
	}
	h.follow()
	if d = h.page(h.get(rec.ID)); !strings.Contains(d.Content, "This meeting is over. What was said up to 3:20 is transcribed below") ||
		!strings.Contains(d.Content, "(1:35) This is Nino Beridze speaking.") {
		t.Fatalf("the page once over: %s", d.Content)
	}
	if _, err := h.svc.AskTranscript(h.ctx, h.actor, *rec.Document); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an ended meeting has nothing more to cut: %v", err)
	}

	// Ready, only what no part holds is transcribed, and the transcript is
	// every part's together.
	t4 := wav(1500, 4)
	fake.SetRecording(id, wav(6000, 9), "audio/wav",
		meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1, Part: 1},
		meettest.Track{Speaker: "Levan (guest)", Offset: 63.4, ContentType: "audio/wav", Body: t2, Part: 1},
		meettest.Track{Speaker: "Nino Beridze", Offset: 95, ContentType: "audio/wav", Body: t3, Part: 2},
		meettest.Track{Speaker: "Levan (guest)", Offset: 210, ContentType: "audio/wav", Body: t4, Part: 3},
	)
	fake.Ready(id)
	h.follow()
	rec = h.get(rec.ID)
	if rec.Status != StatusDone {
		t.Fatalf("after the meeting: %+v", rec)
	}
	sent = h.fake.Sent()
	if len(sent) != 3 || len(sent[2].Tracks) != 1 || sent[2].Tracks[0].SHA256 != sum(t4) || sent[2].Tracks[0].Offset != 210 {
		t.Fatalf("only the rest should be sent at the end: %+v", sent)
	}
	d = h.page(rec)
	lines := []string{"(0:00) This is Nino Beridze speaking.", "(1:03) This is Levan (guest) speaking.",
		"(1:35) This is Nino Beridze speaking.", "(3:30) This is Levan (guest) speaking."}
	at := -1
	for _, l := range lines {
		i := strings.Index(d.Content, l)
		if i <= at {
			t.Fatalf("the whole transcript should hold %q after what came before: %s", l, d.Content)
		}
		at = i
	}
	if strings.Contains(d.Content, "transcribed below") || meta(t, d, "transcription") != "done" ||
		strings.Count(d.Content, "This is") != 4 {
		t.Fatalf("the whole transcript, once: %s %v", d.Content, d.FrontmatterExtra)
	}
	if speakers, _ := meta(t, d, "speakers").([]any); len(speakers) != 2 {
		t.Fatalf("speakers: %v", d.FrontmatterExtra)
	}
}

func TestAMeetingWhollyTranscribedInPartsSendsNothingAtTheEnd(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.Policy.Tracks = true
	h.fake.AutoFinish = true
	rec, id := h.startMeeting("Sync")
	fake.Live(id, meet.Participant{Name: "Nino Beridze"})
	h.follow()
	if _, err := h.svc.AskTranscript(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatal(err)
	}
	t1 := wav(3000, 1)
	fake.Cut(id, 1, 40, meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1})
	h.follow()
	fake.SetRecording(id, wav(3000, 9), "audio/wav",
		meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1, Part: 1})
	fake.Ready(id)
	h.follow()
	rec = h.get(rec.ID)
	if rec.Status != StatusDone || len(h.fake.Sent()) != 1 {
		t.Fatalf("done without another job: %+v, %d jobs", rec, len(h.fake.Sent()))
	}
	if d := h.page(rec); !strings.Contains(d.Content, "**Nino Beridze** (0:00) This is Nino Beridze speaking.") ||
		meta(t, d, "transcription") != "done" {
		t.Fatalf("transcript: %s", d.Content)
	}
}

func TestAPartBeingTranscribedIsWaitedForAtTheEnd(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.Policy.Tracks = true
	rec, id := h.startMeeting("Sync")
	fake.Live(id, meet.Participant{Name: "Nino Beridze"})
	h.follow()
	if _, err := h.svc.AskTranscript(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatal(err)
	}
	t1, t2 := wav(3000, 1), wav(2000, 2)
	fake.Cut(id, 1, 40, meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1})
	h.follow()
	if rec = h.get(rec.ID); rec.Meeting.Parts[0].Status != partTranscribing {
		t.Fatalf("the part should be transcribing: %+v", rec.Meeting.Parts)
	}
	fake.SetRecording(id, wav(5000, 9), "audio/wav",
		meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1, Part: 1},
		meettest.Track{Speaker: "Nino Beridze", Offset: 40, ContentType: "audio/wav", Body: t2, Part: 2})
	fake.Ready(id)
	h.follow()
	if rec = h.get(rec.ID); rec.Status != StatusMeeting || len(h.fake.Sent()) != 1 {
		t.Fatalf("the meeting should wait for its part: %+v, %d jobs", rec, len(h.fake.Sent()))
	}
	h.fake.Finish(h.fake.Sent()[0].ID)
	h.fake.AutoFinish = true
	h.follow()
	rec = h.get(rec.ID)
	sent := h.fake.Sent()
	if rec.Status != StatusDone || len(sent) != 2 || len(sent[1].Tracks) != 1 || sent[1].Tracks[0].SHA256 != sum(t2) {
		t.Fatalf("the rest alone after the part: %+v %+v", rec, sent)
	}
	if d := h.page(rec); strings.Count(d.Content, "This is Nino Beridze speaking.") != 2 {
		t.Fatalf("both stretches, once each: %s", d.Content)
	}
}

func TestATranscriptOfPartsGivesWayToTheWholeWhereTracksSayNoPart(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.Policy.Tracks = true
	h.fake.AutoFinish = true
	rec, id := h.startMeeting("Sync")
	fake.Live(id, meet.Participant{Name: "Nino Beridze"})
	h.follow()
	if _, err := h.svc.AskTranscript(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatal(err)
	}
	t1, t2 := wav(3000, 1), wav(2000, 2)
	fake.Cut(id, 1, 40, meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1})
	h.follow()
	// A recording whose tracks do not say their part: transcribed whole.
	fake.SetRecording(id, wav(5000, 9), "audio/wav",
		meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1},
		meettest.Track{Speaker: "Nino Beridze", Offset: 40, ContentType: "audio/wav", Body: t2})
	fake.Ready(id)
	h.follow()
	rec = h.get(rec.ID)
	sent := h.fake.Sent()
	if rec.Status != StatusDone || len(sent) != 2 || len(sent[1].Tracks) != 2 {
		t.Fatalf("transcribed whole: %+v %+v", rec, sent)
	}
	if d := h.page(rec); strings.Count(d.Content, "This is Nino Beridze speaking.") != 2 {
		t.Fatalf("each stretch once, not the part's twice: %s", d.Content)
	}
	if rec.Meeting != nil && len(rec.Meeting.Parts) != 0 {
		t.Fatalf("the parts set aside are not shown: %+v", rec.Meeting.Parts)
	}
}
