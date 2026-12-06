package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/testidp"
)

// An AI tool says whether a page it used helped (docs/adr/0057). One verdict
// is kept per person, tool, page and day; everyone who can read the page
// sees them by tool with no names, and the notes; each person sees their
// own; automations hear of each, with no person; nobody is told.
func TestAIToolsSayWhetherAPageHelped(t *testing.T) {
	rs := reads.New(st, nil)
	setup(t, func(c *api.Config) { c.Reads = rs })
	tools := serveAIToolsWith(t, rs, false)
	mint := func(subject, email, name, client string) string {
		return idp.Mint(t, testidp.TokenOpts{Subject: subject, Email: email, Name: name, Audience: "codna-mcp", Azp: client})
	}
	say := func(t *testing.T, token, tool string, args map[string]any) (string, bool) {
		t.Helper()
		res := tools(t, token, tool, "page_feedback", args)
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}

	danaClaude := mint("sub-dana", "dana@acme.test", "Dana", "dcr-claude-1")
	erinChatGPT := mint("sub-erin", "erin@acme.test", "Erin", "dcr-chatgpt-1")
	dana := signedIn(t, danaClaude)
	erin := signedIn(t, erinChatGPT)
	if status, _ := erin.do("GET", "/api/auth/me", nil); status != http.StatusOK {
		t.Fatalf("erin: %d", status)
	}
	_, body := dana.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "title": "Refunds", "content": "# Refunds\n\nWithin 90 days.\n",
	})
	id := docID(body)
	if status, body := dana.do("POST", "/api/share", map[string]any{
		"documents": []string{id}, "recipient": "erin@acme.test", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share = %d %v", status, body)
	}

	// Dana's Claude says it helped, twice in a day: one verdict.
	for range 2 {
		if out, isErr := say(t, danaClaude, "claude-ai", map[string]any{"document": id, "verdict": "helped"}); isErr {
			t.Fatalf("helped: %s", out)
		}
	}
	// Erin's ChatGPT says it fell short, and why.
	if out, isErr := say(t, erinChatGPT, "openai-mcp", map[string]any{
		"document": id, "verdict": "fell_short", "note": "Does not say whether the 90 days start at delivery or at the order.",
	}); isErr {
		t.Fatalf("fell_short: %s", out)
	}
	// What is refused, with the reason.
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"document": id, "verdict": "fell_short"}, "say what fell short"},
		{map[string]any{"document": id, "verdict": "helped", "note": "great"}, "needs no note"},
		{map[string]any{"document": id, "verdict": "wrong", "note": "x"}, "check_document"},
	} {
		if out, isErr := say(t, erinChatGPT, "openai-mcp", c.args); !isErr || !strings.Contains(out, c.want) {
			t.Errorf("%v: %v %q, want an error saying %q", c.args, isErr, out, c.want)
		}
	}

	// get_document says it, and lists the note with no name.
	header := tools(t, danaClaude, "claude-ai", "get_document", map[string]any{"document": id}).Content[0].(*mcp.TextContent).Text
	if !strings.Contains(header, "feedback: 30 days: helped 1, fell short 1; read the notes with feedback: true") {
		t.Fatalf("no feedback line:\n%s", header)
	}
	notes := tools(t, danaClaude, "claude-ai", "get_document", map[string]any{"document": id, "feedback": true}).Content[0].(*mcp.TextContent).Text
	if !strings.Contains(notes, "ChatGPT: helped 0, fell short 1, for 1 person") || !strings.Contains(notes, "start at delivery") || strings.Contains(notes, "Erin") {
		t.Fatalf("feedback: true =\n%s", notes)
	}

	// The Reads tab: by tool, no names; Erin sees her own note as hers.
	_, got := dana.do("GET", "/api/documents/"+id+"/reads", nil)
	f := got["reads"].(map[string]any)["feedback"].(map[string]any)
	if len(f["by_tool"].([]any)) != 2 || len(f["notes"].([]any)) != 1 {
		t.Fatalf("dana's feedback = %v", f)
	}
	if _, named := f["notes"].([]any)[0].(map[string]any)["person"]; named {
		t.Fatalf("a colleague's note is named: %v", f["notes"])
	}
	if mine := f["mine"].([]any); len(mine) != 1 || mine[0].(map[string]any)["verdict"] != "helped" {
		t.Fatalf("dana's own = %v", f["mine"])
	}
	_, got = erin.do("GET", "/api/documents/"+id+"/reads", nil)
	en := got["reads"].(map[string]any)["feedback"].(map[string]any)["notes"].([]any)[0].(map[string]any)
	if p, ok := en["person"].(map[string]any); !ok || p["name"] != "Erin" {
		t.Fatalf("erin does not see her own note as hers: %v", en)
	}

	// Automations hear of each verdict, with no person.
	var n int
	if err := st.Pool().QueryRow(t.Context(),
		"SELECT count(*) FROM events WHERE event_type = $1 AND document_id = $2::uuid AND actor_id IS NULL", reads.EventFeedback, id,
	).Scan(&n); err != nil || n != 3 {
		t.Fatalf("document.feedback events with no actor = %d (%v), want 3", n, err)
	}
	// Nobody is told.
	_, inbox := dana.do("GET", "/api/me/notifications", nil)
	for _, item := range inbox["notifications"].([]any) {
		if strings.Contains(stringOf(item), "feedback") {
			t.Fatalf("dana was told of feedback: %v", item)
		}
	}
}
