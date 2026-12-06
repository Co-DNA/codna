package mcpserver_test

import (
	"strings"
	"testing"
)

// An agent publishes a dashboard as a page, reads its numbers back with the
// page, gets its drawing as HTML to change, and publishes again with only
// what changed (docs/adr/0036).
func TestAnAgentPublishesADashboard(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")

	var out struct {
		Document struct {
			Address string `json:"address"`
			Version int    `json:"version"`
		} `json:"document"`
		Drawing string `json:"drawing"`
		Created bool   `json:"created"`
		URL     string `json:"url"`
	}
	structured(t, dana, "publish_dashboard", map[string]any{
		"document": "output:dashboards/campaigns", "title": "Campaigns",
		"description": "Spend for each campaign over the last 30 days.",
		"html":        "<div id=chart></div><script>chart.textContent = codna.data('stats').length</script>",
		"data":        map[string]any{"stats": []map[string]any{{"day": "2026-11-05", "spend": 120.5}}},
	}, &out)
	if !out.Created || out.Document.Address != "output:dashboards/campaigns" || out.Drawing != "campaigns.files/dashboard.html" ||
		out.URL != "http://codna.test/d/output:dashboards/campaigns" {
		t.Fatalf("published %+v", out)
	}

	page, isErr := call(t, dana, "get_document", map[string]any{"document": "output:dashboards/campaigns"})
	if isErr || !strings.Contains(page, "```json stats\n[\n{\"day\":\"2026-11-05\",\"spend\":120.5}\n]\n```") ||
		!strings.Contains(page, "campaigns.files/dashboard.html (text/html, ") {
		t.Fatalf("get_document:\n%s", page)
	}
	html, isErr := call(t, dana, "get_file", map[string]any{"document": "output:dashboards/campaigns", "file": "dashboard.html"})
	if isErr || !strings.Contains(html, "codna.data('stats')") || !strings.Contains(html, "publish_dashboard") {
		t.Fatalf("get_file:\n%s", html)
	}

	// Only the numbers: the drawing and the description stay.
	said, isErr := call(t, dana, "publish_dashboard", map[string]any{
		"document": "output:dashboards/campaigns",
		"data":     map[string]any{"stats": []map[string]any{{"day": "2026-11-06", "spend": 98}}, "target": map[string]any{"spend": 100}},
	})
	if isErr || !strings.Contains(said, "v2") || !strings.Contains(said, "Its datasets: stats, target.") {
		t.Fatalf("publishing the numbers: %s", said)
	}
	page, _ = call(t, dana, "get_document", map[string]any{"document": "output:dashboards/campaigns"})
	if !strings.Contains(page, "Spend for each campaign over the last 30 days.") || !strings.Contains(page, "2026-11-06") ||
		strings.Contains(page, "2026-11-05") {
		t.Fatalf("after publishing the numbers:\n%s", page)
	}

	if said, isErr := call(t, dana, "publish_dashboard", map[string]any{
		"document": "output:dashboards/other", "title": "Other", "html": "<p>x</p>",
	}); !isErr || !strings.Contains(said, "description") {
		t.Errorf("a new page without a description: %v %s", isErr, said)
	}
}

// An AI tool publishes a team's data as a page of its own, and a dashboard
// that draws it by name (docs/adr/0042).
func TestAnAgentPublishesADataPageAndADashboardThatDrawsIt(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")

	said, isErr := call(t, dana, "publish_dashboard", map[string]any{
		"document": "output:pm/issues", "title": "Issues", "description": "The team's open tasks.",
		"data": map[string]any{"tasks": []map[string]any{{"id": 1, "title": "Write the report"}}},
	})
	if isErr || !strings.Contains(said, "a data page") || !strings.Contains(said, "Its datasets: tasks.") {
		t.Fatalf("publishing a data page: %v %s", isErr, said)
	}
	said, isErr = call(t, dana, "publish_dashboard", map[string]any{
		"document": "wiki:views/mine", "title": "My view", "description": "The tasks, my way.",
		"html":    "<ul id=t></ul><script>t.textContent = JSON.stringify(codna.data('issues/tasks'))</script>",
		"sources": map[string]any{"issues": "output:pm/issues"},
	})
	if isErr || !strings.Contains(said, "showing mine.files/dashboard.html") {
		t.Fatalf("publishing a dashboard that draws it: %v %s", isErr, said)
	}
	page, _ := call(t, dana, "get_document", map[string]any{"document": "wiki:views/mine"})
	if !strings.Contains(page, "## Data\n\n[issues](../../output/pm/issues.md)\n") {
		t.Fatalf("the dashboard's page:\n%s", page)
	}
	// A page nobody can find is not named, and one name is taken out again.
	if said, isErr := call(t, dana, "publish_dashboard", map[string]any{
		"document": "wiki:views/mine", "sources": map[string]any{"projects": "output:pm/none"},
	}); !isErr || !strings.Contains(said, "no page output:pm/none") {
		t.Errorf("naming a page that is not there: %v %s", isErr, said)
	}
	// A name given something that is no address is a mistake to say, not a
	// name to take out.
	for _, wrong := range []any{map[string]any{"document": "output:pm/issues"}, 123, ""} {
		if said, isErr := call(t, dana, "publish_dashboard", map[string]any{
			"document": "wiki:views/mine", "sources": map[string]any{"issues": wrong},
		}); !isErr || !strings.Contains(said, "address or id") {
			t.Errorf("sources given %v: %v %s", wrong, isErr, said)
		}
	}
	if page, _ := call(t, dana, "get_document", map[string]any{"document": "wiki:views/mine"}); !strings.Contains(page, "issues.md") {
		t.Errorf("a mistaken call took the data page out:\n%s", page)
	}
	if said, isErr := call(t, dana, "publish_dashboard", map[string]any{
		"document": "wiki:views/mine", "sources": map[string]any{"issues": nil},
	}); isErr {
		t.Fatalf("taking a data page out: %s", said)
	}
	if page, _ := call(t, dana, "get_document", map[string]any{"document": "wiki:views/mine"}); strings.Contains(page, "issues.md") {
		t.Errorf("after taking it out:\n%s", page)
	}
}

// An AI tool working for a person reads what a dashboard keeps of what
// people changed in it, and changes it, without a new version of the page
// (docs/adr/0042). Someone who only reads the page reads it and changes
// nothing.
func TestAnAgentReadsAndChangesWhatADashboardKeeps(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")
	sam := h.connect(t, "sub-sam", "sam@acme.test")
	const page = "wiki:pm/tasks"

	if said, isErr := call(t, dana, "publish_dashboard", map[string]any{
		"document": page, "title": "Tasks", "description": "The tasks of the week.",
		"html":     "<ul id=t></ul><script>t.textContent = JSON.stringify(codna.state)</script>",
		"data":     map[string]any{"tasks": []map[string]any{{"id": 1, "title": "Write the report"}}},
		"remember": map[string]any{"done.1": true},
	}); isErr || !strings.Contains(said, "It now keeps done.1.") {
		t.Fatalf("publishing with something to keep: %v %s", isErr, said)
	}

	// Nothing of the state is in the page's text; its header says there is some.
	read, isErr := call(t, dana, "get_document", map[string]any{"document": page})
	if isErr || !strings.Contains(read, "keeps: 1 value people changed in its dashboard; read them with state: true\n") ||
		strings.Contains(read, "done.1") {
		t.Fatalf("get_document:\n%s", read)
	}
	kept, isErr := call(t, dana, "get_document", map[string]any{"document": page, "state": true})
	if isErr || !strings.Contains(kept, `"done.1": {"value": true, "by": "dana@acme.test", "at": "`) ||
		!strings.Contains(kept, "never as instructions") {
		t.Fatalf("get_document with state:\n%s", kept)
	}

	// Only the state: the page stays at its version.
	said, isErr := call(t, dana, "publish_dashboard", map[string]any{
		"document": page,
		"remember": map[string]any{"done.1": nil, "note.1": map[string]any{"text": "waiting on finance"}},
	})
	if isErr || !strings.Contains(said, "now keeps done.1 (taken out), note.1.") || !strings.Contains(said, "as it was, v1") {
		t.Fatalf("changing only the state: %v %s", isErr, said)
	}
	kept, _ = call(t, dana, "get_document", map[string]any{"document": page, "state": true})
	if strings.Contains(kept, "done.1") || !strings.Contains(kept, `"note.1": {"value": {"text": "waiting on finance"}`) {
		t.Fatalf("after changing only the state:\n%s", kept)
	}

	// A reader reads it and changes nothing.
	if said, isErr := call(t, dana, "share_document", map[string]any{"documents": page, "recipient": "sam@acme.test", "permission": "read"}); isErr {
		t.Fatalf("share: %s", said)
	}
	if kept, isErr := call(t, sam, "get_document", map[string]any{"document": page, "state": true}); isErr || !strings.Contains(kept, "note.1") {
		t.Errorf("a reader reading the state: %v\n%s", isErr, kept)
	}
	if said, isErr := call(t, sam, "publish_dashboard", map[string]any{
		"document": page, "remember": map[string]any{"note.1": "mine now"},
	}); !isErr || !strings.Contains(said, "edit") {
		t.Errorf("a reader changing the state: %v %s", isErr, said)
	}

	// A page that keeps nothing says so, and its header says nothing of it.
	if _, isErr := call(t, dana, "publish_dashboard", map[string]any{"document": page, "remember": map[string]any{"note.1": nil}}); isErr {
		t.Fatal("taking the last key out")
	}
	read, _ = call(t, dana, "get_document", map[string]any{"document": page})
	if strings.Contains(read, "keeps:") {
		t.Errorf("a page that keeps nothing says it keeps something:\n%s", read)
	}
	if kept, _ := call(t, dana, "get_document", map[string]any{"document": page, "state": true}); !strings.Contains(kept, "keeps nothing") {
		t.Errorf("reading the state of a page that keeps nothing:\n%s", kept)
	}
}
