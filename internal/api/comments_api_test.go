package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// Comments over the API the web uses (adr/0048): offsets are UTF-16, as a
// browser counts, so a Georgian page's passage is marked where it is; a
// stranger sees none of it.
func TestCommentsAreReadAndWrittenBesideAPage(t *testing.T) {
	setup(t)
	makeUser(t, "owner@acme.test", "Owner", testPassword)
	makeUser(t, "stranger@acme.test", "Stranger", testPassword)
	owner := newClient(t)
	owner.login("owner@acme.test", testPassword)
	content := "# გეგმა\n\nშეხვედრა ორშაბათს. Check it."
	_, body := owner.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "ops", "title": "Plan", "content": content,
	})
	id := docID(body)

	// "Check it." starts after the Georgian text, at its UTF-16 offset.
	start := len([]rune(content[:strings.Index(content, "Check")]))
	status, body := owner.do("POST", "/api/documents/"+id+"/comments", map[string]any{
		"quote": "Check it.", "start": start, "version": 1, "body": "Who checks?",
	})
	if status != http.StatusCreated {
		t.Fatalf("open = %d (%v)", status, body)
	}
	th := body["thread"].(map[string]any)
	if th["start"] != float64(start) || th["end"] != float64(start+9) || th["can_resolve"] != true {
		t.Fatalf("thread = %v", th)
	}
	tid := th["id"].(string)
	if status, body := owner.do("POST", "/api/comment-threads/"+tid+"/replies", map[string]any{"body": "Me."}); status != http.StatusCreated ||
		len(body["thread"].(map[string]any)["comments"].([]any)) != 2 {
		t.Fatalf("reply = %d (%v)", status, body)
	}
	_, list := owner.do("GET", "/api/documents/"+id+"/comments", nil)
	if threads := list["threads"].([]any); len(threads) != 1 || list["can_comment"] != true {
		t.Fatalf("list = %v", list)
	}

	stranger := newClient(t)
	stranger.login("stranger@acme.test", testPassword)
	for _, call := range [][2]string{
		{"GET", "/api/documents/" + id + "/comments"},
		{"POST", "/api/comment-threads/" + tid + "/resolve"},
	} {
		if status, _ := stranger.do(call[0], call[1], map[string]any{}); status != http.StatusNotFound {
			t.Errorf("%s %s by a stranger = %d, want 404", call[0], call[1], status)
		}
	}

	if status, body := owner.do("POST", "/api/comment-threads/"+tid+"/resolve", nil); status != http.StatusOK ||
		body["thread"].(map[string]any)["status"] != "resolved" {
		t.Fatalf("resolve = %d (%v)", status, body)
	}
	// The open threads alone still say how many are resolved, so the page
	// can offer them rather than say there are no comments.
	if _, list := owner.do("GET", "/api/documents/"+id+"/comments", nil); len(list["threads"].([]any)) != 0 || list["resolved_count"] != float64(1) {
		t.Fatalf("list after resolving = %v", list)
	}
	if status, _ := owner.do("DELETE", "/api/comment-threads/"+tid, nil); status != http.StatusNoContent {
		t.Fatalf("delete = %d", status)
	}
}
