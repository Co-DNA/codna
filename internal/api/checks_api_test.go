package api_test

import (
	"net/http"
	"testing"
	"time"
)

// A wiki page's check over the API the web uses (docs/adr/0056): its owner
// checks it, a reader marks it outdated and the owner is told, the page
// says where it stands, and the buttons offered match what each may do.
func TestChecksOverTheAPI(t *testing.T) {
	setup(t)
	makeUser(t, "owner@acme.test", "Owner", testPassword)
	makeUser(t, "reader@acme.test", "Reader", testPassword)
	owner := newClient(t)
	owner.login("owner@acme.test", testPassword)
	_, created := owner.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "ops", "title": "Deploy runbook", "content": "Run deploy.sh.",
	})
	id := docID(created)
	if status, body := owner.do("POST", "/api/share", map[string]any{
		"documents": []string{id}, "recipient": "reader@acme.test", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share = %d (%v)", status, body)
	}

	status, body := owner.do("POST", "/api/documents/"+id+"/check", map[string]any{"state": "checked", "until": "30d"})
	if status != http.StatusOK || body["check"].(map[string]any)["state"] != "checked" {
		t.Fatalf("check = %d (%v)", status, body)
	}

	reader := newClient(t)
	reader.login("reader@acme.test", testPassword)
	_, got := reader.do("GET", "/api/documents/"+id+"/check", nil)
	can := got["can"].(map[string]any)
	if can["check"] != false || can["outdate"] != true || can["clear"] != false {
		t.Fatalf("a reader may = %v", can)
	}
	if status, _ := reader.do("POST", "/api/documents/"+id+"/check", map[string]any{"state": "checked"}); status != http.StatusForbidden {
		t.Fatalf("a reader checked the page: %d", status)
	}
	status, body = reader.do("POST", "/api/documents/"+id+"/check", map[string]any{"state": "outdated", "reason": "The host moved."})
	if status != http.StatusOK || body["check"].(map[string]any)["state"] != "outdated" || body["can"].(map[string]any)["clear"] != true {
		t.Fatalf("outdated = %d (%v)", status, body)
	}

	_, doc := owner.do("GET", "/api/documents/"+id, nil)
	c, ok := doc["document"].(map[string]any)["check"].(map[string]any)
	if !ok || c["state"] != "outdated" || c["outdated"].(map[string]any)["reason"] != "The host moved." ||
		c["checked"].(map[string]any)["by"].(map[string]any)["name"] != "Owner" {
		t.Fatalf("the page's check = %v", doc["document"])
	}
	_, listed := owner.do("GET", "/api/documents?space=wiki&check=outdated", nil)
	if docs := listed["documents"].([]any); len(docs) != 1 {
		t.Fatalf("listed outdated = %v", listed)
	}
	_, history := owner.do("GET", "/api/documents/"+id+"/check", nil)
	if marks := history["marks"].([]any); len(marks) != 2 {
		t.Fatalf("marks = %v", history)
	}
	_, inbox := owner.do("GET", "/api/me/notifications", nil)
	found := false
	for _, n := range inbox["notifications"].([]any) {
		if n.(map[string]any)["type"] == "check.outdated" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the owner was not told: %v", inbox)
	}
}

// The web sends the checker's time zone with a check until a date: the check
// runs to the end of that day there, and says which zone its day is in, so a
// page checked in Tbilisi (+04:00) until a day reads as that day.
func TestACheckUntilADayInTheCheckersZone(t *testing.T) {
	setup(t)
	makeUser(t, "nino@acme.test", "Nino", testPassword)
	nino := newClient(t)
	nino.login("nino@acme.test", testPassword)
	_, created := nino.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "support", "title": "Refunds", "content": "Refunds take five days.",
	})
	id := docID(created)

	tbilisi, err := time.LoadLocation("Asia/Tbilisi")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Now().In(tbilisi).AddDate(0, 0, 60)
	until := day.Format("2006-01-02")
	end := time.Date(day.Year(), day.Month(), day.Day(), 23, 59, 59, 0, tbilisi)
	// A time is written in the server's own offset; the moment is what counts.
	at := func(v any) bool {
		s, _ := v.(string)
		got, err := time.Parse(time.RFC3339, s)
		return err == nil && got.Equal(end)
	}

	status, body := nino.do("POST", "/api/documents/"+id+"/check", map[string]any{
		"state": "checked", "until": until, "time_zone": "Asia/Tbilisi",
	})
	c, _ := body["check"].(map[string]any)
	if status != http.StatusOK || !at(c["until"]) || c["until_zone"] != "Asia/Tbilisi" {
		t.Fatalf("check = %d (%v), want until %s in Asia/Tbilisi", status, body, end)
	}
	if m := c["checked"].(map[string]any); !at(m["until"]) || m["until_zone"] != "Asia/Tbilisi" {
		t.Fatalf("the check's mark = %v", m)
	}
	if status, body := nino.do("POST", "/api/documents/"+id+"/check", map[string]any{
		"state": "checked", "until": until, "time_zone": "Tbilisi",
	}); status != http.StatusBadRequest {
		t.Fatalf("a zone that is not one = %d (%v)", status, body)
	}
}
