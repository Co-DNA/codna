package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/teams"
)

// Home asks how fetching Teams recordings goes (docs/adr/0041). Where none
// are fetched it is told only that, and it shows nothing.
func TestTeamsProgressWhereNoneAreFetched(t *testing.T) {
	setup(t)
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)

	status, body := dana.do("GET", "/api/me/teams", nil)
	if status != http.StatusOK || body["fetched"] != false || len(body) != 1 {
		t.Fatalf("status %d: %v, want only fetched false", status, body)
	}
	if status, _ := newClient(t).do("GET", "/api/me/teams", nil); status != http.StatusUnauthorized {
		t.Errorf("signed out: status %d, want 401", status)
	}
}

// Someone who organised a meeting sees its recording on the way, and that
// Microsoft has not been answering about their meetings; someone else sees
// only when CoDNA last asked.
func TestTeamsProgressIsEachPersonsOwn(t *testing.T) {
	setup(t, func(c *api.Config) { c.Teams = teams.NewWatcher(st, 5*time.Minute) })
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	makeUser(t, "sam@codna.test", "Sam", testPassword)
	ctx := context.Background()
	if _, err := st.Pool().Exec(ctx, `
		INSERT INTO teams_organisers (ms_user_id, email, last_polled_at, last_error)
		VALUES ('ms-dana', 'Dana@codna.test', now() - interval '1 minute', 'Microsoft answered 504 (UnknownError): ')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `
		INSERT INTO teams_recordings (graph_id, ms_user_id, meeting_id, content_url, subject, recorded_at)
		VALUES ('rec-1', 'ms-dana', 'mtg-1', 'https://graph.test/rec-1', 'Weekly', now() - interval '40 minutes'),
		       ('rec-old', 'ms-dana', 'mtg-0', 'https://graph.test/rec-old', 'Long ago', now() - interval '30 days')`); err != nil {
		t.Fatal(err)
	}

	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)
	status, body := dana.do("GET", "/api/me/teams", nil)
	if status != http.StatusOK || body["fetched"] != true || body["every_seconds"] != float64(300) {
		t.Fatalf("dana: status %d: %v", status, body)
	}
	if body["last_asked_at"] == nil || body["unanswered_at"] == nil {
		t.Errorf("dana is not told when CoDNA asked, or that Microsoft did not answer: %v", body)
	}
	on, _ := body["on_the_way"].([]any)
	if len(on) != 1 {
		t.Fatalf("dana's recordings on their way: %v, want the recent one", body["on_the_way"])
	}
	if r := on[0].(map[string]any); r["state"] != "fetching" || r["title"] == "" {
		t.Errorf("dana's recording: %v", r)
	}

	sam := newClient(t)
	sam.login("sam@codna.test", testPassword)
	_, body = sam.do("GET", "/api/me/teams", nil)
	if on, _ := body["on_the_way"].([]any); len(on) != 0 || body["unanswered_at"] != nil || body["last_asked_at"] == nil {
		t.Errorf("sam sees someone else's recordings or trouble: %v", body)
	}
}
