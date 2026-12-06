package recording

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/meet"
	"github.com/Co-DNA/codna/internal/meet/meettest"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/transcribe"
	"github.com/Co-DNA/codna/internal/transcribe/transcribetest"
)

// newMeetingHarness is a recording service that holds meetings through a fake
// meetings service, transcribing through a fake transcription service when
// transcribes is true.
func newMeetingHarness(t *testing.T, transcribes bool) (*harness, *meettest.Service) {
	t.Helper()
	h := newHarness(t, false)
	fake := meettest.New()
	url := fake.Start()
	t.Cleanup(fake.Close)
	client, err := meet.New(url, fake.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := []Option{WithBackoff(0), WithPoll(time.Millisecond), WithMeetings(client, "Acme", "https://kb.acme.test")}
	if transcribes {
		h.fake = transcribetest.New()
		turl := h.fake.Start()
		t.Cleanup(h.fake.Close)
		tc, err := transcribe.New(turl, h.fake.Token, nil)
		if err != nil {
			t.Fatal(err)
		}
		opts = append(opts, WithTranscriber(tc))
	}
	h.svc = New(st, h.ingest, h.blobs, opts...)
	return h, fake
}

// follow has the worker look at every meeting still on now, then runs it
// until nothing is due.
func (h *harness) follow() {
	h.t.Helper()
	if _, err := st.Pool().Exec(h.ctx, `UPDATE recordings SET check_at = now() WHERE status = 'meeting'`); err != nil {
		h.t.Fatal(err)
	}
	h.work()
}

func (h *harness) startMeeting(title string) (Recording, string) {
	h.t.Helper()
	rec, err := h.svc.StartMeeting(h.ctx, h.actor, title)
	if err != nil {
		h.t.Fatalf("start: %v", err)
	}
	m, err := st.GetMeeting(h.ctx, rec.ID)
	if err != nil {
		h.t.Fatalf("meeting: %v", err)
	}
	return rec, m.ServiceID
}

func (h *harness) ingestionRow(r Recording) uuid.UUID {
	h.t.Helper()
	if r.Ingestion == nil {
		h.t.Fatalf("recording %s has no ingestion", r.ID)
	}
	return *r.Ingestion
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestMeetingStartsWithItsPage(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.Policy = transcribe.Policy{Retained: true, Notice: "Recordings here are kept to train speech recognition."}

	rec, id := h.startMeeting("  Weekly   sync ")
	if rec.Status != StatusMeeting || rec.Source != SourceMeeting || rec.Title != "Weekly sync" {
		t.Fatalf("started as %+v", rec)
	}
	started := fake.Meetings()
	if len(started) != 1 {
		t.Fatalf("meetings started: %v", started)
	}
	got := started[0]
	if got.Key != rec.ID.String() || got.Title != "Weekly sync" || got.Workspace != "Acme" || !got.Guests ||
		got.Host.ID != h.actor.ID.String() || got.Host.Name != "recorder" || got.Notice != h.fake.Policy.Notice {
		t.Fatalf("asked for %+v", got)
	}

	// The page is there at once, saying the meeting is on.
	d := h.page(rec)
	if d.Address.Space != domain.SpaceRaw || !strings.Contains(d.Content, "This meeting is in progress") ||
		meta(t, d, "source") != "meeting" || meta(t, d, "transcription") != "pending" {
		t.Fatalf("page: %s %v", d.Content, d.FrontmatterExtra)
	}
	if rec.Meeting == nil || !rec.Meeting.On || !rec.Meeting.CanEnd || rec.Meeting.Status != meet.StatusWaiting ||
		!strings.Contains(rec.Meeting.GuestURL, "/j/guest-") {
		t.Fatalf("meeting: %+v", rec.Meeting)
	}
	if rec.CanRetry {
		t.Fatal("a meeting with no recording yet offers to transcribe it")
	}
	if _, err := h.svc.Media(h.ctx, *rec.Document); err == nil {
		t.Fatal("a meeting still on serves a recording")
	}

	// Joining is a ticket under the person's name.
	ticket, err := h.svc.JoinMeeting(h.ctx, h.actor, *rec.Document)
	if err != nil || ticket.URL == "" {
		t.Fatalf("join: %v %+v", err, ticket)
	}
	if joins := fake.Joins(); len(joins) != 1 || joins[0].Meeting != id || joins[0].Person.Name != "recorder" ||
		joins[0].Person.ID != h.actor.ID.String() {
		t.Fatalf("joins: %+v", joins)
	}

	// Followed while it is on: who is in the call is recorded.
	fake.Live(id, meet.Participant{ID: h.actor.ID.String(), Name: "recorder"},
		meet.Participant{Name: "Levan (guest)", Guest: true})
	h.follow()
	rec = h.get(rec.ID)
	if rec.Status != StatusMeeting || rec.Meeting.Status != meet.StatusLive || len(rec.Meeting.Participants) != 2 ||
		rec.Meeting.StartedAt == nil {
		t.Fatalf("live: %+v %+v", rec, rec.Meeting)
	}
	// Someone else does not see whether they could end it.
	other := h.person("other@codna.test")
	if v, _ := h.svc.ForDocument(h.ctx, other, *rec.Document); v.Meeting == nil || v.Meeting.CanEnd || !v.Meeting.On {
		t.Fatalf("for someone else: %+v", v.Meeting)
	}
}

func TestMeetingTranscribedFromItsTracks(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.Policy.Tracks = true
	h.fake.AutoFinish = true

	rec, id := h.startMeeting("Weekly sync")
	fake.Live(id, meet.Participant{Name: "Nino Beridze"}, meet.Participant{Name: "Levan (guest)", Guest: true})
	h.follow()

	// Over, while the service puts the recording together: the page no
	// longer says the meeting is in progress, and says it once.
	if err := h.svc.EndMeeting(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatal(err)
	}
	h.follow()
	h.follow()
	if d := h.page(rec); !strings.Contains(d.Content, "This meeting is over") || d.Version != 2 ||
		meta(t, d, "transcription") != "pending" {
		t.Fatalf("page once over: v%d %s %v", d.Version, d.Content, d.FrontmatterExtra)
	}

	mix, t1, t2 := wav(6000, 1), wav(3000, 2), wav(2000, 3)
	fake.SetRecording(id, mix, "audio/wav",
		meettest.Track{Speaker: "Nino Beridze", Offset: 0, ContentType: "audio/wav", Body: t1},
		meettest.Track{Speaker: "Levan (guest)", Offset: 63.4, ContentType: "audio/wav", Body: t2},
	)
	fake.Ready(id)
	h.follow()

	rec = h.get(rec.ID)
	if rec.Status != StatusDone || rec.Meeting == nil || rec.Meeting.On || rec.Meeting.GuestURL != "" {
		t.Fatalf("after the meeting: %+v %+v", rec, rec.Meeting)
	}
	if got := h.original(rec); !bytes.Equal(got, mix) {
		t.Fatalf("original is %d bytes, not the mix", len(got))
	}
	if rec.MIMEType != "audio/wav" || rec.Filename != "weekly-sync.wav" || rec.Bytes != int64(len(mix)) {
		t.Fatalf("media: %s %s %d", rec.MIMEType, rec.Filename, rec.Bytes)
	}

	// The tracks went together, each under its speaker's name.
	jobs := h.fake.Sent()
	if len(jobs) != 1 || len(jobs[0].Tracks) != 2 {
		t.Fatalf("jobs: %+v", jobs)
	}
	tr := jobs[0].Tracks
	if tr[0].Speaker != "Nino Beridze" || tr[0].Offset != 0 || tr[0].SHA256 != sum(t1) || tr[0].MIMEType != "audio/wav" ||
		tr[1].Speaker != "Levan (guest)" || tr[1].Offset != 63.4 || tr[1].SHA256 != sum(t2) ||
		tr[0].Filename != "weekly-sync-t1.wav" || jobs[0].Filename != "weekly-sync.wav" {
		t.Fatalf("tracks: %+v", tr)
	}

	// The transcript names real people.
	d := h.page(rec)
	if !strings.Contains(d.Content, "**Nino Beridze** (0:00) This is Nino Beridze speaking.") ||
		!strings.Contains(d.Content, "**Levan (guest)** (1:03) This is Levan (guest) speaking.") {
		t.Fatalf("transcript: %s", d.Content)
	}
	speakers, _ := meta(t, d, "speakers").([]any)
	people, _ := meta(t, d, "participants").([]any)
	if len(speakers) != 2 || speakers[0] != "Nino Beridze" || len(people) != 2 || people[1] != "Levan (guest)" ||
		meta(t, d, "source") != "meeting" || meta(t, d, "meeting_started") == nil || meta(t, d, "meeting_ended") == nil {
		t.Fatalf("frontmatter: %v", d.FrontmatterExtra)
	}
	// In progress, over, recorded, transcribed.
	if d.Version != 4 {
		t.Fatalf("version %d", d.Version)
	}

	// Both services were let go of, and the tracks are gone: the mix stays.
	if released := fake.Released(); len(released) != 1 || released[0] != id {
		t.Fatalf("meetings released: %v", released)
	}
	if fake.Status(id) != "" {
		t.Fatal("the meetings service still has the meeting")
	}
	if released := h.fake.Released(); len(released) != 1 {
		t.Fatalf("jobs released: %v", released)
	}
	if n := h.uploads(); n != 0 {
		t.Fatalf("%d tracks left behind", n)
	}
	if tracks, _ := st.RecordingTracks(h.ctx, rec.ID); len(tracks) != 0 {
		t.Fatalf("track rows left: %d", len(tracks))
	}
	if ing := h.ingestion(rec); ing.Status != "ready" {
		t.Fatalf("ingestion: %+v", ing)
	}
}

func TestMeetingMixAloneWhereTracksAreNotTaken(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.AutoFinish = true // and no Tracks in its policy

	rec, id := h.startMeeting("Standup")
	mix := wav(5000, 4)
	fake.SetRecording(id, mix, "audio/wav",
		meettest.Track{Speaker: "Nino Beridze", ContentType: "audio/wav", Body: wav(100, 5)})
	fake.Ready(id)
	h.follow()

	rec = h.get(rec.ID)
	jobs := h.fake.Sent()
	if rec.Status != StatusDone || len(jobs) != 1 || len(jobs[0].Tracks) != 0 || jobs[0].SHA256 != sum(mix) ||
		jobs[0].MIMEType != "audio/wav" {
		t.Fatalf("sent %+v as %s", jobs, rec.Status)
	}
	if d := h.page(rec); !strings.Contains(d.Content, "**Speaker 2** (0:09)") {
		t.Fatalf("transcript: %s", d.Content)
	}
	if n := h.uploads(); n != 0 {
		t.Fatalf("%d tracks left behind", n)
	}
}

func TestMeetingTracksKeptForTranscribingAgain(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.Policy.Tracks = true
	h.fake.FailWith = "The recording has no sound in it."

	rec, id := h.startMeeting("Retro")
	fake.SetRecording(id, wav(4000, 6), "audio/wav",
		meettest.Track{Speaker: "Nino Beridze", ContentType: "audio/wav", Body: wav(1000, 7)})
	fake.Ready(id)
	h.follow()
	rec = h.get(rec.ID)
	if rec.Status != StatusFailed || !rec.CanRetry || h.uploads() != 1 {
		t.Fatalf("failed: %+v, %d tracks kept", rec, h.uploads())
	}

	h.fake.FailWith, h.fake.AutoFinish = "", true
	if _, err := h.svc.Retry(h.ctx, h.actor, rec.ID); err != nil {
		t.Fatal(err)
	}
	h.work()
	rec = h.get(rec.ID)
	jobs := h.fake.Sent()
	last := jobs[0]
	for _, j := range jobs {
		if j.Status == transcribe.StatusDone {
			last = j
		}
	}
	if rec.Status != StatusDone || len(last.Tracks) != 1 || last.Tracks[0].Speaker != "Nino Beridze" {
		t.Fatalf("again: %+v, jobs %+v", rec, jobs)
	}
	if h.uploads() != 0 {
		t.Fatal("tracks kept after the transcript")
	}
}

func TestMeetingWithoutTranscription(t *testing.T) {
	h, fake := newMeetingHarness(t, false)
	rec, id := h.startMeeting("Planning")
	if d := h.page(rec); meta(t, d, "transcription") != "none" || strings.Contains(d.Content, "transcript") {
		t.Fatalf("page: %s %v", d.Content, d.FrontmatterExtra)
	}
	mix := wav(3000, 8)
	fake.SetRecording(id, mix, "audio/wav", meettest.Track{Speaker: "Nino", ContentType: "audio/wav", Body: wav(10, 9)})
	fake.Ready(id)
	h.follow()

	rec = h.get(rec.ID)
	if rec.Status != StatusUntranscribed || !bytes.Equal(h.original(rec), mix) || h.uploads() != 0 {
		t.Fatalf("kept as %+v, %d tracks", rec, h.uploads())
	}
	if fetched := fake.Fetched(); len(fetched) != 1 {
		t.Fatalf("fetched %v: tracks are for transcripts", fetched)
	}
	if d := h.page(rec); !strings.Contains(d.Content, "not transcribed") || d.Version != 2 {
		t.Fatalf("page: v%d %s", d.Version, d.Content)
	}
}

func TestMeetingThatRecordedNothing(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	rec, id := h.startMeeting("Quiet one")
	fake.Ready(id)
	h.follow()

	rec = h.get(rec.ID)
	if rec.Status != StatusFailed || rec.CanRetry || !strings.Contains(rec.Error, "nothing was recorded") {
		t.Fatalf("nothing recorded: %+v", rec)
	}
	if d := h.page(rec); !strings.Contains(d.Content, "Nothing was recorded in this meeting") {
		t.Fatalf("page: %s", d.Content)
	}
	if _, err := h.svc.Retry(h.ctx, h.actor, rec.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("retry: %v", err)
	}
	if len(fake.Released()) != 1 || len(h.fake.Sent()) != 0 {
		t.Fatalf("released %v, jobs %v", fake.Released(), h.fake.Sent())
	}
	if ing := h.ingestion(rec); ing.Status != "failed" {
		t.Fatalf("ingestion: %+v", ing)
	}
}

func TestMeetingThatFailedOrWasLost(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	failed, id := h.startMeeting("Failed")
	lost, lostID := h.startMeeting("Lost")
	fake.Fail(id, "The recording could not be put together.")
	fake.Forget(lostID)
	h.follow()

	failed = h.get(failed.ID)
	if failed.Status != StatusFailed || !strings.Contains(h.page(failed).Content,
		"did not reach CoDNA: The recording could not be put together.") {
		t.Fatalf("failed: %+v %s", failed, h.page(failed).Content)
	}
	lost = h.get(lost.ID)
	if lost.Status != StatusFailed || !strings.Contains(lost.Error, "no longer has this meeting") {
		t.Fatalf("lost: %+v", lost)
	}
	if released := fake.Released(); len(released) != 2 {
		t.Fatalf("released: %v", released)
	}
	if _, err := h.svc.JoinMeeting(h.ctx, h.actor, *failed.Document); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("join a failed meeting: %v", err)
	}
}

// A step cut short after the meeting was fetched and let go of carries on
// from what was kept, rather than taking the service's 404 for a lost meeting.
func TestMeetingFetchedThenCutShort(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.Policy.Tracks = true
	h.fake.AutoFinish = true
	rec, id := h.startMeeting("Cut short")
	fake.SetRecording(id, wav(3000, 11), "audio/wav",
		meettest.Track{Speaker: "Nino Beridze", ContentType: "audio/wav", Body: wav(500, 12)})
	fake.Ready(id)
	h.follow()
	// As if the worker died after letting go of it, before it handed it on,
	// and the track it had kept went missing meanwhile: it carries on, and
	// sends the mix in the track's place.
	if _, err := st.Pool().Exec(h.ctx, `UPDATE recordings SET status = 'meeting', check_at = now() WHERE id = $1`, rec.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(h.ctx, `INSERT INTO recording_tracks (recording_id, n, speaker, filename, mime_type, byte_size, storage_key)
		VALUES ($1, 0, 'Nino Beridze', 'x.wav', 'audio/wav', 1, 'gone')`, rec.ID); err != nil {
		t.Fatal(err)
	}
	h.follow()
	sent := h.fake.Sent()
	if rec = h.get(rec.ID); rec.Status != StatusDone || len(sent) != 2 || len(sent[1].Tracks) != 0 ||
		!strings.Contains(h.page(rec).Content, "**Speaker 1**") {
		t.Fatalf("carried on as %+v, sent %+v", rec, sent)
	}
	if len(fake.Released()) != 1 {
		t.Fatalf("released %v", fake.Released())
	}

	// Lost at the service once the mix was kept, with tracks part-fetched:
	// transcribed from the mix.
	rec2, id2 := h.startMeeting("Lost halfway")
	fake.SetRecording(id2, wav(3000, 13), "audio/wav")
	fake.Ready(id2)
	ing := h.ingestionRow(rec2)
	if _, err := h.ingest.KeepArrived(h.ctx, ing, "lost-halfway.wav", "audio/wav", bytes.NewReader(wav(3000, 13))); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(h.ctx, `UPDATE recordings SET byte_size = 3044, mime_type = 'audio/wav' WHERE id = $1`, rec2.ID); err != nil {
		t.Fatal(err)
	}
	fake.Forget(id2)
	h.follow()
	if rec2 = h.get(rec2.ID); rec2.Status != StatusDone || !strings.Contains(h.page(rec2).Content, "**Speaker 1**") {
		t.Fatalf("lost halfway: %+v", rec2)
	}
}

func TestEndingAMeeting(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	h.fake.AutoFinish = true
	fake.ReadyOnEnd = true
	rec, id := h.startMeeting("Ends")
	fake.SetRecording(id, wav(2000, 10), "audio/wav")

	other := h.person("other@codna.test")
	if err := h.svc.EndMeeting(h.ctx, other, *rec.Document); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("someone else ends it: %v", err)
	}
	if err := h.svc.EndMeeting(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatal(err)
	}
	if ended := fake.Ended(); len(ended) != 1 || ended[0] != id {
		t.Fatalf("ended: %v", ended)
	}
	// Ending it has the worker look at once, not at its next turn.
	h.work()
	if rec = h.get(rec.ID); rec.Status != StatusDone {
		t.Fatalf("after ending: %+v", rec)
	}
	// Ended already: nothing to do, and no call to join.
	if err := h.svc.EndMeeting(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatalf("end again: %v", err)
	}
	if _, err := h.svc.JoinMeeting(h.ctx, h.actor, *rec.Document); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("join an ended meeting: %v", err)
	}
}

func TestMeetingServiceTrouble(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	rec, id := h.startMeeting("Flaky")

	fake.Unavailable = 1
	h.follow()
	rec = h.get(rec.ID)
	row, _ := st.GetRecording(h.ctx, rec.ID)
	if rec.Status != StatusMeeting || row.Failures != 1 {
		t.Fatalf("after a 503: %s, %d failures", rec.Status, row.Failures)
	}
	fake.Live(id, meet.Participant{Name: "Nino"})
	h.follow()
	row, _ = st.GetRecording(h.ctx, rec.ID)
	if row.Failures != 0 || row.Status != StatusMeeting {
		t.Fatalf("after it answered: %+v", row)
	}

	// Down when someone starts one: they are told to try again.
	fake.Unavailable = 1
	_, err := h.svc.StartMeeting(h.ctx, h.actor, "Later")
	var down *Unavailable
	if !errors.As(err, &down) || !strings.Contains(down.Message, "Try again") {
		t.Fatalf("start while down: %v", err)
	}
	// A token the service refuses ends the meeting, saying what to check.
	fake.Token = "another"
	h.follow()
	if rec = h.get(rec.ID); rec.Status != StatusFailed || !strings.Contains(rec.Error, "CODNA_MEET_TOKEN") {
		t.Fatalf("refused: %+v", rec)
	}
}

func TestMeetingPageLinkAndRename(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	rec, _ := h.startMeeting("Meeting, 19 Oct 15:30")
	// The service is given a link to the page that survives a move.
	if got := fake.Meetings()[0].PageURL; got != "https://kb.acme.test/meetings/"+rec.ID.String()+"?invite" {
		t.Fatalf("page_url %q", got)
	}
	if doc, err := h.svc.MeetingDocument(h.ctx, rec.ID); err != nil || doc != *rec.Document {
		t.Fatalf("meeting's page: %v %v", doc, err)
	}

	other := h.person("other@codna.test")
	if _, err := h.svc.RenameMeeting(h.ctx, other, *rec.Document, "Theirs"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("someone else renames it: %v", err)
	}
	if _, err := h.svc.RenameMeeting(h.ctx, h.actor, *rec.Document, "   "); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an empty name: %v", err)
	}
	before := h.page(rec)
	renamed, err := h.svc.RenameMeeting(h.ctx, h.actor, *rec.Document, "  Design   review ")
	if err != nil || renamed.Title != "Design review" {
		t.Fatalf("rename: %v %+v", err, renamed)
	}
	d := h.page(renamed)
	if d.Title != "Design review" || d.Version != before.Version+1 || d.Content != before.Content ||
		meta(t, d, "source") != "meeting" || d.Address != before.Address {
		t.Fatalf("renamed page: %q v%d %v", d.Title, d.Version, d.FrontmatterExtra)
	}
}

func TestInvitingToAMeeting(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	rec, id := h.startMeeting("Planning")
	nino, levan := h.person("nino@codna.test"), h.person("levan@codna.test")

	told, err := h.svc.InviteToMeeting(h.ctx, h.actor, *rec.Document, []uuid.UUID{nino.ID, levan.ID, nino.ID, h.actor.ID})
	if err != nil || told != 2 {
		t.Fatalf("invite: %d %v", told, err)
	}
	invites, err := h.svc.Invites(h.ctx, nino)
	if err != nil || len(invites) != 1 || invites[0].Document != *rec.Document || invites[0].InvitedBy != "recorder" {
		t.Fatalf("nino's invitations: %+v %v", invites, err)
	}
	if mine, _ := h.svc.Invites(h.ctx, h.actor); len(mine) != 0 {
		t.Fatalf("the inviter invited themself: %+v", mine)
	}

	// Answered: gone from the banner.
	if err := st.MarkNotificationRead(h.ctx, sqlcgen.MarkNotificationReadParams{ID: invites[0].ID, RecipientID: nino.ID}); err != nil {
		t.Fatal(err)
	}
	if left, _ := h.svc.Invites(h.ctx, nino); len(left) != 0 {
		t.Fatalf("after reading: %+v", left)
	}

	// Once the call is over, nobody is offered it.
	fake.Ready(id)
	h.follow()
	if left, _ := h.svc.Invites(h.ctx, levan); len(left) != 0 {
		t.Fatalf("after the meeting: %+v", left)
	}
	var open int
	if err := st.Pool().QueryRow(h.ctx, `SELECT count(*) FROM notifications WHERE type = 'meeting.invite' AND status IN ('unread','read')`).Scan(&open); err != nil || open != 0 {
		t.Fatalf("invitations still open: %d %v", open, err)
	}
	if _, err := h.svc.InviteToMeeting(h.ctx, h.actor, *rec.Document, []uuid.UUID{levan.ID}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("invite to an ended meeting: %v", err)
	}
}

// A link the service would refuse is not sent: it would refuse the meeting
// with it.
func TestNoPageLinkWithoutAWebAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://kb.acme.test/":   "https://kb.acme.test/meetings/x?invite",
		"http://127.0.0.1:8080":   "http://127.0.0.1:8080/meetings/x?invite",
		"kb.acme.test":            "",
		"":                        "",
		"ftp://kb.acme.test/docs": "",
	} {
		s := New(nil, nil, nil, WithMeetings(nil, "Acme", in))
		got := s.pageURL(uuid.Nil)
		if want != "" {
			want = strings.Replace(want, "/x?", "/"+uuid.Nil.String()+"?", 1)
		}
		if got != want {
			t.Errorf("public URL %q: page link %q, want %q", in, got, want)
		}
	}
}

func TestNoMeetingsService(t *testing.T) {
	h := newHarness(t, true)
	if h.svc.Meets() {
		t.Fatal("meets without a service")
	}
	if _, err := h.svc.StartMeeting(h.ctx, h.actor, "Nope"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("start: %v", err)
	}
}

func TestFileExt(t *testing.T) {
	for in, want := range map[string]string{
		"files/mix.ogg": ".ogg", "files/t1.WAV": ".wav", "files/mix": "", "files/mix.o g": "", "x.verylongext": "",
	} {
		if got := fileExt(in); got != want {
			t.Errorf("fileExt(%q) = %q, want %q", in, got, want)
		}
	}
}

// A meeting planned for tomorrow: its page is there at once, saying when in the
// planner's time zone, with the guest link to hand out and people to invite. Its
// call opens shortly before its time; until then nobody joins it, and the people
// invited see no banner. Once it opens, the page says it is on, Join works, and
// the people invited are told in every tab they have open.
func TestAMeetingIsPlannedForATime(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	tbilisi, err := time.LoadLocation("Asia/Tbilisi")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(26 * time.Hour).Truncate(time.Minute)
	rec, err := h.svc.ScheduleMeeting(h.ctx, h.actor, "Budget review", Plan{StartsAt: at, Zone: tbilisi})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	asked := fake.Meetings()
	if len(asked) != 1 || asked[0].StartsAt == nil || !asked[0].StartsAt.Equal(at) {
		t.Fatalf("asked for %+v", asked)
	}
	id := asked[0].ID
	m := rec.Meeting
	if m == nil || m.Status != meet.StatusScheduled || m.On || !m.CanEnd || m.GuestURL == "" || m.CanTranscribe ||
		m.StartsAt == nil || !m.StartsAt.Equal(at) || m.OpensAt == nil || !m.OpensAt.Equal(at.Add(-meettest.OpensBefore)) {
		t.Fatalf("planned: %+v", m)
	}
	d := h.page(rec)
	when := at.In(tbilisi).Format("Monday 2 January 2006, 15:04")
	if !strings.Contains(d.Content, "This meeting is planned for "+when+" (Asia/Tbilisi).") ||
		!strings.Contains(d.Content, "Its call opens at "+at.Add(-meettest.OpensBefore).In(tbilisi).Format("15:04")) ||
		meta(t, d, "meeting_starts") != at.UTC().Format(time.RFC3339) {
		t.Fatalf("page: %s %v", d.Content, d.FrontmatterExtra)
	}
	// Asked after again once its call opens, not every half minute.
	row, err := st.GetRecording(h.ctx, rec.ID)
	if err != nil || row.CheckAt.Before(time.Now().Add(50*time.Minute)) {
		t.Fatalf("next look: %v %v", row.CheckAt, err)
	}

	// Nobody joins yet; people can be invited, and see no banner.
	if _, err := h.svc.JoinMeeting(h.ctx, h.actor, *rec.Document); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("joining before it opens: %v", err)
	}
	nino := h.person("nino@codna.test")
	if told, err := h.svc.InviteToMeeting(h.ctx, h.actor, *rec.Document, []uuid.UUID{nino.ID}); err != nil || told != 1 {
		t.Fatalf("invite: %d %v", told, err)
	}
	var payload string
	if err := st.Pool().QueryRow(h.ctx, `SELECT payload::text FROM notifications WHERE recipient_id = $1`, nino.ID).Scan(&payload); err != nil ||
		!strings.Contains(payload, `"starts_at"`) {
		t.Fatalf("the invitation: %s %v", payload, err)
	}
	if invites, _ := h.svc.Invites(h.ctx, nino); len(invites) != 0 {
		t.Fatalf("a banner before it opens: %+v", invites)
	}
	h.follow()
	if rec = h.get(rec.ID); rec.Meeting.Status != meet.StatusScheduled || h.page(rec).Version != 1 {
		t.Fatalf("followed before it opens: %+v", rec.Meeting)
	}
	if invites, _ := h.svc.Invites(h.ctx, nino); len(invites) != 0 {
		t.Fatalf("a banner before it opens: %+v", invites)
	}

	// It opens: Nino's tabs are told, the page says it is on, Join works.
	conn, err := st.Pool().Acquire(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(h.ctx, "LISTEN codna_live"); err != nil {
		t.Fatal(err)
	}
	fake.Open(id)
	h.follow()
	rec = h.get(rec.ID)
	if !rec.Meeting.On || rec.Meeting.Status != meet.StatusWaiting {
		t.Fatalf("once open: %+v", rec.Meeting)
	}
	if d := h.page(rec); !strings.Contains(d.Content, "This meeting is in progress") || d.Version != 2 {
		t.Fatalf("page once open: v%d %s", d.Version, d.Content)
	}
	if invites, _ := h.svc.Invites(h.ctx, nino); len(invites) != 1 {
		t.Fatalf("nino's banner once open: %+v", invites)
	}
	want := "inbox user:" + nino.ID.String()
	for {
		wctx, cancel := context.WithTimeout(h.ctx, 2*time.Second)
		n, err := conn.Conn().WaitForNotification(wctx)
		cancel()
		if err != nil {
			t.Fatalf("nino's tabs were not told: %v", err)
		}
		if n.Payload == want {
			break
		}
	}
	if _, err := h.svc.JoinMeeting(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatalf("joining once open: %v", err)
	}
}

// Whoever planned a meeting calls it off before it opens: the page says so,
// and the invitations are closed.
func TestAPlannedMeetingCalledOff(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	fake.ReadyOnEnd = true
	rec, err := h.svc.ScheduleMeeting(h.ctx, h.actor, "Budget review", Plan{StartsAt: time.Now().Add(48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	nino := h.person("nino@codna.test")
	if _, err := h.svc.InviteToMeeting(h.ctx, h.actor, *rec.Document, []uuid.UUID{nino.ID}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.EndMeeting(h.ctx, nino, *rec.Document); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("someone else calling it off: %v", err)
	}
	if err := h.svc.EndMeeting(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatalf("calling it off: %v", err)
	}
	h.follow()
	rec = h.get(rec.ID)
	if rec.Status != StatusFailed || rec.CanRetry {
		t.Fatalf("called off: %+v", rec)
	}
	if d := h.page(rec); !strings.Contains(d.Content, "This meeting was called off before it began.") {
		t.Fatalf("page: %s", d.Content)
	}
	var open int
	if err := st.Pool().QueryRow(h.ctx, `SELECT count(*) FROM notifications WHERE type = 'meeting.invite' AND status = 'unread'`).Scan(&open); err != nil || open != 0 {
		t.Fatalf("invitations still open: %d %v", open, err)
	}
}

// Whoever planned a meeting moves it before its call opens: the page says the
// new time, the invitations say it too and are unread again, and the guest
// link stays the same. Moved to now, its call opens at once. Once open, its
// time stays as it is.
func TestAPlannedMeetingIsMoved(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	tbilisi, err := time.LoadLocation("Asia/Tbilisi")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := h.svc.ScheduleMeeting(h.ctx, h.actor, "CoDNA review", Plan{StartsAt: time.Now().Add(26 * time.Hour), Zone: tbilisi})
	if err != nil {
		t.Fatal(err)
	}
	link := rec.Meeting.GuestURL
	nino := h.person("nino@codna.test")
	if _, err := h.svc.InviteToMeeting(h.ctx, h.actor, *rec.Document, []uuid.UUID{nino.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(h.ctx, `UPDATE notifications SET status = 'read', read_at = now() WHERE recipient_id = $1`, nino.ID); err != nil {
		t.Fatal(err)
	}

	later := time.Now().Add(50 * time.Hour).Truncate(time.Minute)
	if _, err := h.svc.MoveMeeting(h.ctx, nino, *rec.Document, Plan{StartsAt: later}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("someone else moving it: %v", err)
	}
	if _, err := h.svc.MoveMeeting(h.ctx, h.actor, *rec.Document, Plan{StartsAt: time.Now().Add(-time.Hour)}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("moved to an hour ago: %v", err)
	}
	moved, err := h.svc.MoveMeeting(h.ctx, h.actor, *rec.Document, Plan{StartsAt: later, Zone: tbilisi})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	m := moved.Meeting
	if m.Status != meet.StatusScheduled || m.On || !m.StartsAt.Equal(later) || !m.OpensAt.Equal(later.Add(-meettest.OpensBefore)) || m.GuestURL != link {
		t.Fatalf("moved: %+v", m)
	}
	d := h.page(moved)
	if d.Version != 2 || !strings.Contains(d.Content, "This meeting is planned for "+later.In(tbilisi).Format("Monday 2 January 2006, 15:04")) ||
		meta(t, d, "meeting_starts") != later.UTC().Format(time.RFC3339) {
		t.Fatalf("page: v%d %s %v", d.Version, d.Content, d.FrontmatterExtra)
	}
	var status string
	var payload []byte
	if err := st.Pool().QueryRow(h.ctx, `SELECT status, payload FROM notifications WHERE recipient_id = $1`, nino.ID).Scan(&status, &payload); err != nil {
		t.Fatal(err)
	}
	var p struct {
		StartsAt time.Time `json:"starts_at"`
		Moved    bool      `json:"moved"`
	}
	if err := json.Unmarshal(payload, &p); err != nil || status != "unread" || !p.StartsAt.Equal(later) || !p.Moved {
		t.Fatalf("the invitation: %s %s %v", status, payload, err)
	}
	row, err := st.GetRecording(h.ctx, rec.ID)
	if err != nil || row.CheckAt.Before(time.Now().Add(50*time.Minute)) {
		t.Fatalf("next look: %v %v", row.CheckAt, err)
	}

	// Moved to now: open at once, and Join works.
	now, err := h.svc.MoveMeeting(h.ctx, h.actor, *rec.Document, Plan{StartsAt: time.Now(), Zone: tbilisi})
	if err != nil || !now.Meeting.On || now.Meeting.Status != meet.StatusWaiting {
		t.Fatalf("moved to now: %+v %v", now.Meeting, err)
	}
	h.follow()
	if d := h.page(h.get(rec.ID)); !strings.Contains(d.Content, "This meeting is in progress") {
		t.Fatalf("page once open: %s", d.Content)
	}
	if _, err := h.svc.JoinMeeting(h.ctx, h.actor, *rec.Document); err != nil {
		t.Fatalf("joining once moved to now: %v", err)
	}
	if invites, _ := h.svc.Invites(h.ctx, nino); len(invites) != 1 {
		t.Fatalf("nino's banner once open: %+v", invites)
	}
	if _, err := h.svc.MoveMeeting(h.ctx, h.actor, *rec.Document, Plan{StartsAt: later}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("moving one whose call is open: %v", err)
	}
	if got := fake.Meetings(); len(got) != 1 {
		t.Fatalf("meetings at the service: %d", len(got))
	}
}

func TestAMeetingIsPlannedOnlyForATimeToCome(t *testing.T) {
	h, fake := newMeetingHarness(t, true)
	for _, at := range []time.Time{time.Now().Add(-time.Hour), time.Now().Add(100 * 24 * time.Hour)} {
		if _, err := h.svc.ScheduleMeeting(h.ctx, h.actor, "x", Plan{StartsAt: at}); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("planned for %v: %v", at, err)
		}
	}
	if len(fake.Meetings()) != 0 {
		t.Fatal("the service was asked")
	}
	// Five minutes from now: its call is open at once.
	rec, err := h.svc.ScheduleMeeting(h.ctx, h.actor, "Soon", Plan{StartsAt: time.Now().Add(5 * time.Minute)})
	if err != nil || !rec.Meeting.On || rec.Meeting.StartsAt == nil {
		t.Fatalf("in five minutes: %+v %v", rec.Meeting, err)
	}
	if d := h.page(rec); !strings.Contains(d.Content, "This meeting is in progress") {
		t.Fatalf("page: %s", d.Content)
	}
}
