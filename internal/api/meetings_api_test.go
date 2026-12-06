package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/meet"
	"github.com/Co-DNA/codna/internal/meet/meettest"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/transcribe"
	"github.com/Co-DNA/codna/internal/transcribe/transcribetest"
)

// withMeetings adds recordings that hold meetings through meetings, and
// transcribe through scribe.
func withMeetings(t *testing.T, meetings *meettest.Service, scribe *transcribetest.Service, out **recording.Service) func(*api.Config) {
	return func(cfg *api.Config) {
		blobs, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cfg.Ingest = ingest.New(st, blobs)
		mc, err := meet.New(meetings.Start(), meetings.Token, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(meetings.Close)
		tc, err := transcribe.New(scribe.Start(), scribe.Token, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(scribe.Close)
		*out = recording.New(st, cfg.Ingest, blobs, recording.WithBackoff(0),
			recording.WithMeetings(mc, "Acme", "https://kb.acme.test"), recording.WithTranscriber(tc))
		cfg.Recordings = *out
	}
}

func TestMeetingThroughTheAPI(t *testing.T) {
	meetings := meettest.New()
	meetings.ReadyOnEnd = true
	scribe := transcribetest.New()
	scribe.AutoFinish = true
	scribe.Policy.Tracks = true
	var svc *recording.Service
	setup(t, withMeetings(t, meetings, scribe, &svc))
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	makeUser(t, "eve@codna.test", "Eve", testPassword)
	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)
	eve := newClient(t)
	eve.login("eve@codna.test", testPassword)

	if _, body := dana.do("GET", "/api/instance", nil); body["meetings"] != true {
		t.Fatalf("instance: %v", body)
	}

	// Started: the page is filed, and a link opens the call for Dana.
	status, body := dana.do("POST", "/api/meetings", map[string]any{"title": "Weekly sync"})
	if status != http.StatusCreated || !strings.Contains(body["join_url"].(string), "/j/ticket-") {
		t.Fatalf("start: %d %v", status, body)
	}
	rec := body["recording"].(map[string]any)
	docID := rec["document_id"].(string)
	address := rec["address"].(string)
	if rec["status"] != "meeting" || rec["source"] != "meeting" || rec["media_url"] != nil {
		t.Fatalf("started: %v", rec)
	}
	m := rec["meeting"].(map[string]any)
	if m["on"] != true || m["can_end"] != true || m["status"] != "waiting" ||
		!strings.Contains(m["guest_url"].(string), "/j/guest-") {
		t.Fatalf("meeting: %v", m)
	}
	if joins := meetings.Joins(); len(joins) != 1 || joins[0].Person.Name != "Dana" {
		t.Fatalf("joins: %+v", joins)
	}

	// The page shows the meeting.
	_, body = dana.do("GET", "/api/documents/by-address?address="+address, nil)
	doc := body["document"].(map[string]any)
	onPage := doc["recording"].(map[string]any)["meeting"].(map[string]any)
	if onPage["on"] != true || !strings.Contains(doc["content"].(string), "This meeting is in progress") {
		t.Fatalf("page: %v", doc)
	}

	// Someone the page is not shared with can neither join nor end it.
	if status, _ := eve.do("POST", "/api/documents/"+docID+"/meeting/join", nil); status != http.StatusNotFound {
		t.Fatalf("join unshared: %d", status)
	}
	if status, _ := eve.do("GET", "/api/meetings/"+rec["id"].(string), nil); status != http.StatusNotFound {
		t.Fatalf("the meeting's page, unshared: %d", status)
	}
	// Inviting shares the page, and tells them once: an invitation, not a
	// "shared with you" as well.
	status, body = dana.do("POST", "/api/documents/"+docID+"/meeting/invite", map[string]any{
		"recipients": []string{"eve@codna.test", "nobody@elsewhere.test"},
	})
	if status != http.StatusOK || body["told"] != float64(1) || len(body["invited"].([]any)) != 1 || len(body["skipped"].([]any)) != 1 {
		t.Fatalf("invite: %d %v", status, body)
	}
	_, body = eve.do("GET", "/api/me/meeting-invites", nil)
	invites := body["invites"].([]any)
	if len(invites) != 1 || invites[0].(map[string]any)["title"] != "Weekly sync" ||
		invites[0].(map[string]any)["invited_by"] != "Dana" || invites[0].(map[string]any)["address"] != address {
		t.Fatalf("eve's invitations: %v", invites)
	}
	_, body = eve.do("GET", "/api/me/notifications", nil)
	if items := body["notifications"].([]any); len(items) != 1 || items[0].(map[string]any)["type"] != "meeting.invite" {
		t.Fatalf("eve's inbox: %v", items)
	}
	if status, body := eve.do("GET", "/api/meetings/"+rec["id"].(string), nil); status != http.StatusOK || body["address"] != address {
		t.Fatalf("the meeting's page, shared: %d %v", status, body)
	}
	// Renaming is Dana's.
	if status, _ := eve.do("PATCH", "/api/documents/"+docID+"/meeting", map[string]any{"title": "Eve's"}); status != http.StatusForbidden {
		t.Fatalf("rename by someone else: %d", status)
	}
	if status, body := dana.do("PATCH", "/api/documents/"+docID+"/meeting", map[string]any{"title": "Weekly sync, Monday"}); status != http.StatusOK ||
		body["recording"].(map[string]any)["title"] != "Weekly sync, Monday" {
		t.Fatalf("rename: %d %v", status, body)
	}
	// Invited, they join under their own name; ending it stays Dana's.
	status, body = eve.do("POST", "/api/documents/"+docID+"/meeting/join", nil)
	if status != http.StatusOK || body["url"] == "" {
		t.Fatalf("join shared: %d %v", status, body)
	}
	if joins := meetings.Joins(); len(joins) != 2 || joins[1].Person.Name != "Eve" {
		t.Fatalf("joins: %+v", joins)
	}
	if status, _ := eve.do("POST", "/api/documents/"+docID+"/meeting/end", nil); status != http.StatusForbidden {
		t.Fatalf("end by someone else: %d", status)
	}

	// Whoever can read the page can have what was said so far transcribed,
	// once someone is in the call.
	id := meetings.Meetings()[0].ID
	if status, body := eve.do("POST", "/api/documents/"+docID+"/meeting/transcribe", nil); status != http.StatusConflict || body["error"] == nil {
		t.Fatalf("before anyone joined: %d %v", status, body)
	}
	meetings.Live(id, meet.Participant{Name: "Dana"})
	status, body = eve.do("POST", "/api/documents/"+docID+"/meeting/transcribe", nil)
	if status != http.StatusAccepted || body["n"] != float64(1) || body["status"] != "cutting" || body["asked_by"] != "Eve" {
		t.Fatalf("transcribe so far: %d %v", status, body)
	}
	_, body = dana.do("GET", "/api/documents/by-address?address="+address, nil)
	onPage = body["document"].(map[string]any)["recording"].(map[string]any)["meeting"].(map[string]any)
	if parts, _ := onPage["parts"].([]any); onPage["can_transcribe"] != true || len(parts) != 1 ||
		parts[0].(map[string]any)["status"] != "cutting" {
		t.Fatalf("the page shows the part: %v", onPage)
	}

	// Dana ends it; the recording arrives and is transcribed.
	meetings.Live(id, meet.Participant{Name: "Dana"}, meet.Participant{Name: "Eve"})
	meetings.SetRecording(id, wavBytes(4000), "audio/wav",
		meettest.Track{Speaker: "Dana", ContentType: "audio/wav", Body: wavBytes(1000)},
		meettest.Track{Speaker: "Eve", Offset: 12, ContentType: "audio/wav", Body: wavBytes(900)})
	if status, _ := dana.do("POST", "/api/documents/"+docID+"/meeting/end", nil); status != http.StatusAccepted {
		t.Fatalf("end: %d", status)
	}
	drainMeetings(t, svc)

	_, body = dana.do("GET", "/api/documents/by-address?address="+address, nil)
	doc = body["document"].(map[string]any)
	got := doc["recording"].(map[string]any)
	if got["status"] != "done" || got["media_url"] == nil || got["meeting"].(map[string]any)["on"] != false {
		t.Fatalf("after the meeting: %v", got)
	}
	if content := doc["content"].(string); !strings.Contains(content, "**Dana** (0:00)") ||
		!strings.Contains(content, "**Eve** (0:12)") {
		t.Fatalf("transcript: %s", content)
	}
	if status, _ := dana.do("POST", "/api/documents/"+docID+"/meeting/join", nil); status != http.StatusConflict {
		t.Fatalf("join an ended meeting: %d", status)
	}
	if _, body := eve.do("GET", "/api/me/meeting-invites", nil); len(body["invites"].([]any)) != 0 {
		t.Fatalf("invitations after the meeting: %v", body)
	}
	if doc["title"] != "Weekly sync, Monday" {
		t.Fatalf("the transcript kept the new name: %v", doc["title"])
	}

	// Down when someone starts one: 503, with words.
	meetings.Unavailable = 1
	status, body = dana.do("POST", "/api/meetings", map[string]any{"title": "Later"})
	if status != http.StatusServiceUnavailable ||
		!strings.Contains(body["error"].(map[string]any)["message"].(string), "Try again") {
		t.Fatalf("start while down: %d %v", status, body)
	}
}

func TestNoMeetingsWithoutAService(t *testing.T) {
	var svc *recording.Service
	setup(t, withRecordings(t, nil, &svc))
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)
	if _, body := dana.do("GET", "/api/instance", nil); body["meetings"] != false {
		t.Fatalf("instance: %v", body)
	}
	if status, _ := dana.do("POST", "/api/meetings", map[string]any{"title": "x"}); status != http.StatusBadRequest {
		t.Fatalf("start: %d", status)
	}
}

func drainMeetings(t *testing.T, svc *recording.Service) {
	t.Helper()
	for i := 0; i < 20; i++ {
		if _, err := st.Pool().Exec(context.Background(),
			`UPDATE recordings SET check_at = now() WHERE status IN ('queued','transcribing')`); err != nil {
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

// A meeting planned for a time: its page has the guest link and people to
// invite at once, no call to join until it opens, and the time in the
// planner's own zone.
func TestPlanningAMeetingThroughTheAPI(t *testing.T) {
	meetings := meettest.New()
	scribe := transcribetest.New()
	var svc *recording.Service
	setup(t, withMeetings(t, meetings, scribe, &svc))
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)

	at := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Minute)
	status, body := dana.do("POST", "/api/meetings", map[string]any{
		"title": "Budget review", "starts_at": at.Format(time.RFC3339), "time_zone": "Asia/Tbilisi",
	})
	if status != http.StatusCreated || body["join_url"] != nil {
		t.Fatalf("plan: %d %v", status, body)
	}
	rec := body["recording"].(map[string]any)
	m := rec["meeting"].(map[string]any)
	starts, _ := time.Parse(time.RFC3339, fmt.Sprint(m["starts_at"]))
	if m["status"] != "scheduled" || m["on"] != false || m["can_end"] != true || !starts.Equal(at) ||
		m["opens_at"] == nil || !strings.Contains(fmt.Sprint(m["guest_url"]), "/j/guest-") {
		t.Fatalf("planned: %v", m)
	}
	if started := meetings.Meetings(); len(started) != 1 || started[0].StartsAt == nil || !started[0].StartsAt.Equal(at) {
		t.Fatalf("asked for: %+v", started)
	}
	_, body = dana.do("GET", "/api/documents/by-address?address="+rec["address"].(string), nil)
	content := body["document"].(map[string]any)["content"].(string)
	if !strings.Contains(content, at.In(mustZone(t, "Asia/Tbilisi")).Format("Monday 2 January 2006, 15:04")+" (Asia/Tbilisi)") {
		t.Fatalf("page: %s", content)
	}
	if status, _ := dana.do("POST", "/api/documents/"+rec["document_id"].(string)+"/meeting/join", nil); status != http.StatusConflict {
		t.Fatalf("join before it opens: %d", status)
	}
	// A time zone that is not one, and a time that has passed.
	if status, _ := dana.do("POST", "/api/meetings", map[string]any{"title": "x", "starts_at": at.Format(time.RFC3339), "time_zone": "Mars/Olympus"}); status != http.StatusBadRequest {
		t.Fatalf("a made-up zone: %d", status)
	}
	if status, _ := dana.do("POST", "/api/meetings", map[string]any{"title": "x", "starts_at": time.Now().Add(-time.Hour).Format(time.RFC3339)}); status != http.StatusBadRequest {
		t.Fatalf("a time that has passed: %d", status)
	}

	// Moved to another day by whoever planned it; nobody else may.
	move := "/api/documents/" + rec["document_id"].(string) + "/meeting/move"
	later := at.Add(24 * time.Hour)
	status, body = dana.do("POST", move, map[string]any{"starts_at": later.Format(time.RFC3339), "time_zone": "Asia/Tbilisi"})
	if status != http.StatusOK {
		t.Fatalf("move: %d %v", status, body)
	}
	moved := body["recording"].(map[string]any)["meeting"].(map[string]any)
	if starts, _ := time.Parse(time.RFC3339, fmt.Sprint(moved["starts_at"])); !starts.Equal(later) || moved["guest_url"] != m["guest_url"] {
		t.Fatalf("moved: %v", moved)
	}
	if status, _ := dana.do("POST", move, map[string]any{"starts_at": later.Format(time.RFC3339), "time_zone": "Mars/Olympus"}); status != http.StatusBadRequest {
		t.Fatalf("moved with a made-up zone: %d", status)
	}
	makeUser(t, "ana@codna.test", "Ana", testPassword)
	ana := newClient(t)
	ana.login("ana@codna.test", testPassword)
	if status, _ := ana.do("POST", move, map[string]any{"starts_at": later.Format(time.RFC3339), "time_zone": "UTC"}); status != http.StatusNotFound && status != http.StatusForbidden {
		t.Fatalf("someone else moving it: %d", status)
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	z, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return z
}
