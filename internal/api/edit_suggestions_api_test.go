package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// A reader suggests a change over the API the web uses (adr/0024); the
// page's author finds it in their inbox, with the diff, and accepts it in one
// step. A rejection is for good, and only the suggester withdraws.
func TestSuggestedChangesOverHTTP(t *testing.T) {
	setup(t)
	author := personClient(t, "author@acme.test", "Author")
	dana := personClient(t, "dana@acme.test", "Dana")

	_, created := author.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "title": "Runbook", "content": "# Runbook\n\nStep one.\n\nStep two.\n",
	})
	id := docID(created)
	if status, body := author.do("POST", "/api/share", map[string]any{
		"documents": []string{id}, "recipient": "dana@acme.test", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share = %d (%v)", status, body)
	}

	suggestEdit := func(old, replacement, reason string) (int, map[string]any) {
		t.Helper()
		return dana.do("POST", "/api/documents/"+id+"/edit-suggestions", map[string]any{
			"edits":  []map[string]any{{"op": "replace", "old": old, "new": replacement}},
			"reason": reason,
		})
	}
	status, body := suggestEdit("Step one.", "Step one, done carefully.", "Clearer.")
	if status != http.StatusCreated {
		t.Fatalf("suggest = %d (%v)", status, body)
	}
	first := body["suggestion"].(map[string]any)
	if first["status"] != "pending" || !strings.Contains(first["diff"].(string), "+Step one, done carefully.") {
		t.Errorf("suggestion = %v, want pending with its diff", first)
	}

	changes := func(c *client) any {
		t.Helper()
		_, counts := c.do("GET", "/api/me/inbox-counts", nil)
		return counts["changes"]
	}
	if got := changes(author); got != float64(1) {
		t.Errorf("the author's waiting changes = %v, want 1", got)
	}
	if got := changes(dana); got != float64(0) {
		t.Errorf("the suggester's waiting changes = %v, want 0: she cannot decide", got)
	}

	_, inbox := author.do("GET", "/api/me/edit-suggestions", nil)
	list, _ := inbox["suggestions"].([]any)
	if len(list) != 1 {
		t.Fatalf("the author's inbox = %v, want the one suggestion", inbox)
	}
	item := list[0].(map[string]any)
	if by := item["suggested_by"].(map[string]any); by["name"] != "Dana" || by["id"] == nil || item["reason"] != "Clearer." {
		t.Errorf("inbox item = %v, want Dana's, with her reason", item)
	}
	// The edits as asked for, which the review shows as the call under the
	// diff.
	if edits, _ := item["edits"].([]any); len(edits) != 1 ||
		edits[0].(map[string]any)["op"] != "replace" || edits[0].(map[string]any)["old"] != "Step one." {
		t.Errorf("inbox item's edits = %v, want the one replace of \"Step one.\"", item["edits"])
	}

	// Dana cannot decide her own; the author can.
	if status, _ := dana.do("POST", "/api/edit-suggestions/"+first["id"].(string)+"/accept", nil); status == http.StatusOK {
		t.Errorf("a reader accepted a change to a page she cannot edit")
	}
	status, body = author.do("POST", "/api/edit-suggestions/"+first["id"].(string)+"/accept", nil)
	if status != http.StatusOK || body["version"] != float64(2) {
		t.Fatalf("accept = %d (%v), want the page at v2", status, body)
	}
	_, got := author.do("GET", "/api/documents/"+id, nil)
	if content := got["document"].(map[string]any)["content"].(string); !strings.Contains(content, "Step one, done carefully.") {
		t.Errorf("content after accepting = %q", content)
	}

	// The version it made says so in the history, for whoever reads the
	// page: whose suggestion, why, and the edits; the first version, nothing.
	for name, c := range map[string]*client{"the author": author, "the suggester": dana} {
		_, hist := c.do("GET", "/api/documents/"+id+"/history", nil)
		revs, _ := hist["revisions"].([]any)
		if len(revs) != 2 {
			t.Fatalf("%s's history = %v", name, hist)
		}
		v2, v1 := revs[0].(map[string]any), revs[1].(map[string]any)
		sg, _ := v2["suggestion"].(map[string]any)
		if sg == nil || sg["suggested_by"].(map[string]any)["name"] != "Dana" || sg["reason"] != "Clearer." ||
			sg["edits"].([]any)[0].(map[string]any)["old"] != "Step one." {
			t.Errorf("%s: v2's suggestion = %v", name, v2["suggestion"])
		}
		if v1["suggestion"] != nil {
			t.Errorf("%s: v1 has a suggestion: %v", name, v1["suggestion"])
		}
	}

	// What it wrote into the page, for the margin: the line it changed, whose
	// AI it was, why, and who accepted it.
	for name, c := range map[string]*client{"the author": author, "the suggester": dana} {
		_, written := c.do("GET", "/api/documents/"+id+"/ai-written", nil)
		list, _ := written["accepted"].([]any)
		if len(list) != 1 {
			t.Fatalf("%s: ai-written = %v", name, written)
		}
		got := list[0].(map[string]any)
		lines, _ := got["lines"].([]any)
		if got["version"] != float64(2) || got["reason"] != "Clearer." ||
			got["suggested_by"].(map[string]any)["name"] != "Dana" ||
			got["accepted_by"].(map[string]any)["name"] != "Author" || got["accepted_at"] == nil ||
			len(lines) != 1 || lines[0].(map[string]any)["text"] != "Step one, done carefully." ||
			lines[0].(map[string]any)["replaced"] != true {
			t.Errorf("%s: ai-written = %v", name, got)
		}
	}

	// Rejected, with a reason she reads; the same change is refused after.
	_, body = suggestEdit("Step two.", "Step 2.", "Digits read faster.")
	second := body["suggestion"].(map[string]any)["id"].(string)
	status, body = author.do("POST", "/api/edit-suggestions/"+second+"/reject", map[string]any{"reason": "We spell numbers out."})
	if status != http.StatusOK || body["suggestion"].(map[string]any)["decision_reason"] != "We spell numbers out." {
		t.Fatalf("reject = %d (%v)", status, body)
	}
	if status, body := suggestEdit("Step two.", "Step 2.", "Still faster."); status != http.StatusConflict {
		t.Errorf("suggesting a rejected change again = %d (%v), want 409", status, body)
	}
	_, mine := dana.do("GET", "/api/documents/"+id+"/edit-suggestions", nil)
	if list, _ := mine["suggestions"].([]any); len(list) != 2 {
		t.Errorf("Dana's suggestions on the page = %v, want her two", mine)
	}

	// Rejected with no reason at all, and withdrawn only by its suggester.
	_, body = suggestEdit("Step two.", "Step two, last.", "It is the last.")
	third := body["suggestion"].(map[string]any)["id"].(string)
	if status, _ := author.do("POST", "/api/edit-suggestions/"+third+"/withdraw", nil); status == http.StatusOK {
		t.Errorf("the author withdrew Dana's suggestion")
	}
	if status, body := dana.do("POST", "/api/edit-suggestions/"+third+"/withdraw", nil); status != http.StatusOK ||
		body["suggestion"].(map[string]any)["status"] != "withdrawn" {
		t.Errorf("withdraw = %d (%v)", status, body)
	}
	_, body = suggestEdit("Step two.", "Step two, finally.", "It ends here.")
	fourth := body["suggestion"].(map[string]any)["id"].(string)
	if status, body := author.do("POST", "/api/edit-suggestions/"+fourth+"/reject", nil); status != http.StatusOK {
		t.Errorf("reject with no body = %d (%v)", status, body)
	}
	if got := changes(author); got != float64(0) {
		t.Errorf("the author's waiting changes after deciding all = %v, want 0", got)
	}
}
