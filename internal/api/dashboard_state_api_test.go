package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// What a dashboard keeps of what people change in it (docs/adr/0042), over
// the API: read by whoever can read the page, changed and cleared by whoever
// can edit it, and given to the drawing when it is served.
func TestWhatADashboardKeepsOverTheAPI(t *testing.T) {
	setup(t, withDashboards(t))
	dana := personClient(t, "dana@codna.test", "Dana")
	sam := personClient(t, "sam@codna.test", "Sam")
	erin := personClient(t, "erin@codna.test", "Erin")

	status, body := dana.do("POST", "/api/dashboards", map[string]any{
		"document": "wiki:pm/tasks", "title": "Tasks", "description": "The tasks of the week.",
		"html": "<p id=s></p>",
	})
	if status != http.StatusCreated {
		t.Fatalf("publish: %d %v", status, body)
	}
	id := docID(body)
	state := "/api/documents/" + id + "/state"
	if status, got := dana.do("POST", "/api/share", map[string]any{
		"documents": []string{id}, "recipient": "sam@codna.test", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share: %d %v", status, got)
	}

	// Empty to begin with, and its owner may change it.
	status, got := dana.do("GET", state, nil)
	if status != http.StatusOK || got["editable"] != true || len(got["state"].(map[string]any)) != 0 || got["max_bytes"] != float64(256<<10) {
		t.Fatalf("state at first: %d %v", status, got)
	}

	status, got = dana.do("POST", state, map[string]any{"changes": []map[string]any{
		{"key": "done.1", "value": true},
		{"key": "note.2", "value": map[string]any{"text": "waiting on finance"}},
		{"key": "votes", "add": 2},
	}})
	if status != http.StatusOK {
		t.Fatalf("change: %d %v", status, got)
	}
	kept, _ := got["kept"].([]any)
	if len(kept) != 3 || kept[2].(map[string]any)["value"] != float64(2) || kept[0].(map[string]any)["by"] != "Dana" {
		t.Fatalf("kept = %v", kept)
	}

	// The drawing named must be one the page shows.
	if status, got := dana.do("POST", state, map[string]any{
		"changes": []map[string]any{{"key": "x", "value": 1}}, "drawing": "other.html",
	}); status != http.StatusBadRequest {
		t.Errorf("through a drawing the page does not show: %d %v", status, got)
	}
	if status, got := dana.do("POST", state, map[string]any{
		"changes": []map[string]any{{"key": "votes", "add": 1}}, "drawing": "dashboard.html",
	}); status != http.StatusOK {
		t.Errorf("through its own drawing: %d %v", status, got)
	}
	// What cannot be kept is refused, and says why.
	if status, got := dana.do("POST", state, map[string]any{"changes": []map[string]any{{"key": "", "value": 1}}}); status != http.StatusBadRequest {
		t.Errorf("an empty key: %d %v", status, got)
	}
	if status, got := dana.do("POST", state, map[string]any{}); status != http.StatusBadRequest {
		t.Errorf("no changes: %d %v", status, got)
	}

	// A reader sees it, with who changed it, and changes nothing.
	status, got = sam.do("GET", state, nil)
	seen, _ := got["state"].(map[string]any)
	changed, _ := got["changed"].(map[string]any)
	if status != http.StatusOK || got["editable"] != false || seen["done.1"] != true || seen["votes"] != float64(3) ||
		changed["done.1"].(map[string]any)["by"] != "Dana" {
		t.Fatalf("sam sees: %d %v", status, got)
	}
	if status, _ := sam.do("POST", state, map[string]any{"changes": []map[string]any{{"key": "done.1", "value": false}}}); status != http.StatusForbidden {
		t.Errorf("a reader's change: %d, want 403", status)
	}
	if status, _ := sam.do("DELETE", state, nil); status != http.StatusForbidden {
		t.Errorf("a reader clearing it: %d, want 403", status)
	}
	// Someone who cannot read the page gets what a missing page gets.
	for _, method := range []string{"GET", "POST", "DELETE"} {
		var in any
		if method == "POST" {
			in = map[string]any{"changes": []map[string]any{{"key": "x", "value": 1}}}
		}
		if status, _ := erin.do(method, state, in); status != http.StatusNotFound {
			t.Errorf("erin's %s: %d, want 404", method, status)
		}
	}

	// The drawing is served with it, and told whether its changes are taken.
	frame := http.Header{"Sec-Fetch-Dest": {"iframe"}}
	resp, data := dana.get("/api/dashboards/wiki/pm/tasks.files/dashboard.html", frame)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"done.1":true`) ||
		!strings.Contains(string(data), `"editable":true`) || !strings.Contains(string(data), `"by":"Dana"`) {
		t.Errorf("served to dana: %d\n%s", resp.StatusCode, data)
	}
	if _, data := sam.get("/api/dashboards/wiki/pm/tasks.files/dashboard.html", frame); !strings.Contains(string(data), `"editable":false`) ||
		!strings.Contains(string(data), `"votes":3`) {
		t.Errorf("served to sam:\n%s", data)
	}

	// Cleared by hand: one key, then the rest.
	if status, got := dana.do("DELETE", state+"?key=done.1", nil); status != http.StatusOK || got["cleared"] != float64(1) {
		t.Errorf("clearing one key: %d %v", status, got)
	}
	if status, got := dana.do("DELETE", state, nil); status != http.StatusOK || got["cleared"] != float64(2) {
		t.Errorf("clearing the rest: %d %v", status, got)
	}
	if _, got := dana.do("GET", state, nil); len(got["state"].(map[string]any)) != 0 {
		t.Errorf("after clearing: %v", got)
	}
	// No drawing of the page is held: its publisher can read it. A reader
	// cannot take the drawing; its publisher taking it changes nothing.
	if _, got := dana.do("GET", state, nil); len(got["held"].(map[string]any)) != 0 {
		t.Errorf("held = %v, want none", got["held"])
	}
	if status, _ := sam.do("POST", "/api/documents/"+id+"/drawing/adopt", nil); status != http.StatusForbidden {
		t.Errorf("a reader taking the drawing: %d, want 403", status)
	}
	if status, _ := erin.do("POST", "/api/documents/"+id+"/drawing/adopt", nil); status != http.StatusNotFound {
		t.Errorf("someone who cannot read the page taking its drawing: %d, want 404", status)
	}
	if status, got := dana.do("POST", "/api/documents/"+id+"/drawing/adopt", nil); status != http.StatusOK ||
		got["drawing"].(map[string]any)["name"] != "dashboard.html" {
		t.Errorf("its publisher taking it: %d %v", status, got["drawing"])
	}
	// Its publisher is told there is nothing left to name, and naming what
	// the page does not link is refused; a reader is not let near it.
	if _, got := dana.do("GET", state, nil); len(got["unnamed"].(map[string]any)) != 0 {
		t.Errorf("unnamed = %v, want none", got["unnamed"])
	}
	naming := map[string]any{"drawing": "dashboard.html", "name": "issues", "document": id}
	if status, _ := dana.do("POST", "/api/documents/"+id+"/drawing/sources", naming); status != http.StatusBadRequest {
		t.Errorf("naming a link the page does not have: %d, want 400", status)
	}
	if status, _ := sam.do("POST", "/api/documents/"+id+"/drawing/sources", naming); status != http.StatusForbidden {
		t.Errorf("a reader naming a data page: %d, want 403", status)
	}
	if status, _ := erin.do("POST", "/api/documents/"+id+"/drawing/sources", naming); status != http.StatusNotFound {
		t.Errorf("someone who cannot read the page naming a data page: %d, want 404", status)
	}
	// And none of it was a version of the page.
	if _, got := dana.do("GET", "/api/documents/"+id, nil); got["document"].(map[string]any)["version"] != float64(1) {
		t.Errorf("version = %v, want 1", got["document"].(map[string]any)["version"])
	}
}
