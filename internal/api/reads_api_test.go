package api_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/mcpserver"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/testidp"
	"github.com/Co-DNA/codna/internal/usage"
)

// Each AI tool is named by what it said it was when it connected, kept by
// the OAuth client its token came from (docs/adr/0033). The pages it opens
// are counted under it, its versions say it made them, and the margin marks
// what it wrote. Everyone who can read the page sees what read it by tool,
// with no one named; each person sees their own reads; colleagues are named
// only once management turns that on.
func TestAIToolsAreNamedInReadsAndEdits(t *testing.T) {
	rs := reads.New(st, nil)
	setup(t, func(c *api.Config) { c.Reads = rs })
	tools := serveAITools(t, rs)
	mint := func(subject, email, name, client string) string {
		return idp.Mint(t, testidp.TokenOpts{Subject: subject, Email: email, Name: name, Audience: "codna-mcp", Azp: client})
	}
	// call connects as the named tool and calls one tool, for its text.
	call := func(t *testing.T, token, tool, name string, args map[string]any) string {
		t.Helper()
		return tools(t, token, tool, name, args).Content[0].(*mcp.TextContent).Text
	}

	danaClaude := mint("sub-dana", "dana@acme.test", "Dana", "dcr-claude-1")
	erinChatGPT := mint("sub-erin", "erin@acme.test", "Erin", "dcr-chatgpt-1")
	dana := signedIn(t, danaClaude)
	erin := signedIn(t, erinChatGPT)
	if status, _ := erin.do("GET", "/api/auth/me", nil); status != http.StatusOK {
		t.Fatalf("erin: %d", status)
	}
	status, body := dana.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "title": "Refunds", "content": "# Refunds\n\nWithin 90 days.\n",
	})
	if status != http.StatusCreated {
		t.Fatalf("create = %d %v", status, body)
	}
	id := docID(body)
	if status, body := dana.do("POST", "/api/share", map[string]any{
		"documents": []string{id}, "recipient": "erin@acme.test", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share = %d %v", status, body)
	}

	// Dana's Claude reads it twice and adds a line; Erin's ChatGPT reads it once.
	call(t, danaClaude, "claude-ai", "get_document", map[string]any{"document": id})
	call(t, danaClaude, "claude-ai", "get_document", map[string]any{"document": id})
	call(t, erinChatGPT, "openai-mcp", "get_document", map[string]any{"document": id})
	call(t, danaClaude, "claude-ai", "edit_document", map[string]any{"document": id, "edits": []map[string]any{
		{"op": "append", "text": "Refunds over $2,000 need a second approver.\n"},
	}})

	byTool := func(rows []any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, r := range rows {
			row := r.(map[string]any)
			out[row["tool"].(string)] = row
		}
		return out
	}

	t.Run("a reader sees what read it by tool, and no one named", func(t *testing.T) {
		status, body := erin.do("GET", "/api/documents/"+id+"/reads", nil)
		if status != http.StatusOK {
			t.Fatalf("reads = %d %v", status, body)
		}
		r := body["reads"].(map[string]any)
		week := byTool(r["week"].([]any))
		if c := week["Claude"]; c == nil || c["reads"].(float64) != 2 || c["people"].(float64) != 1 {
			t.Errorf("Claude this week = %v", c)
		}
		if c := week["ChatGPT"]; c == nil || c["reads"].(float64) != 1 {
			t.Errorf("ChatGPT this week = %v", c)
		}
		if r["names"] != false || r["people"] != nil {
			t.Errorf("colleagues are named by default: %v", r)
		}
		if strings.Contains(stringOf(body), "dana@acme.test") {
			t.Errorf("Dana is named to Erin: %v", body)
		}
		mine := r["mine"].([]any)
		if len(mine) != 1 || mine[0].(map[string]any)["tool"] != "ChatGPT" {
			t.Errorf("Erin's own reads = %v", mine)
		}
	})

	t.Run("the version says the tool made it, and the margin marks what it wrote", func(t *testing.T) {
		status, body := dana.do("GET", "/api/documents/"+id+"/history", nil)
		if status != http.StatusOK {
			t.Fatalf("history = %d %v", status, body)
		}
		revs := body["revisions"].([]any)
		latest, first := revs[0].(map[string]any), revs[len(revs)-1].(map[string]any)
		if latest["via"] != "mcp:Claude" || latest["tool"] != "Claude" {
			t.Errorf("the tool's version = via %v, tool %v", latest["via"], latest["tool"])
		}
		if first["via"] != "web" || first["tool"] != nil {
			t.Errorf("the version made in the web app = via %v, tool %v", first["via"], first["tool"])
		}
		status, body = erin.do("GET", "/api/documents/"+id+"/ai-written", nil)
		if status != http.StatusOK {
			t.Fatalf("ai-written = %d %v", status, body)
		}
		written := body["accepted"].([]any)
		if len(written) != 1 {
			t.Fatalf("ai-written = %v", written)
		}
		w := written[0].(map[string]any)
		by := w["suggested_by"].(map[string]any)
		lines := w["lines"].([]any)
		if w["direct"] != true || by["tool"] != "Claude" || by["name"] != "Dana" || len(lines) != 1 ||
			lines[0].(map[string]any)["text"] != "Refunds over $2,000 need a second approver." {
			t.Errorf("what Dana's Claude wrote = %v", w)
		}
	})

	t.Run("each person's week: what their tools read and edited", func(t *testing.T) {
		status, body := dana.do("GET", "/api/me/ai-week", nil)
		if status != http.StatusOK {
			t.Fatalf("ai-week = %d %v", status, body)
		}
		week := body["tools"].([]any)
		if len(week) != 1 {
			t.Fatalf("Dana's tools = %v", week)
		}
		c := week[0].(map[string]any)
		read, edited := c["read"].([]any), c["edited"].([]any)
		if c["tool"] != "Claude" || c["reads"].(float64) != 2 || len(read) != 1 || len(edited) != 1 ||
			read[0].(map[string]any)["title"] != "Refunds" {
			t.Errorf("Dana's Claude this week = %v", c)
		}
	})

	t.Run("management may name colleagues; a person may not", func(t *testing.T) {
		if status, _ := dana.do("PATCH", "/api/manage/reads-policy", map[string]any{"names": true}); status == http.StatusOK {
			t.Fatal("a person turned names on")
		}
		m := managementClient(t)
		status, body := m.do("PATCH", "/api/manage/reads-policy", map[string]any{"names": true})
		if status != http.StatusOK || body["policy"].(map[string]any)["names"] != true {
			t.Fatalf("policy = %d %v", status, body)
		}
		_, body = erin.do("GET", "/api/documents/"+id+"/reads", nil)
		r := body["reads"].(map[string]any)
		named := map[string]string{}
		for _, p := range r["people"].([]any) {
			row := p.(map[string]any)
			named[row["person"].(map[string]any)["name"].(string)] = row["tool"].(string)
		}
		if r["names"] != true || named["Dana"] != "Claude" || named["Erin"] != "ChatGPT" {
			t.Errorf("named reads = %v", r["people"])
		}
	})
}

// "Your AI tools this week" lists a page only while you can read it. A page
// unshared from you since your tool read or edited it is gone from the list,
// and its title and address now, which may be new, with it.
func TestYourWeekShowsOnlyPagesYouCanStillRead(t *testing.T) {
	rs := reads.New(st, nil)
	setup(t, func(c *api.Config) { c.Reads = rs })
	call := serveAITools(t, rs)
	mint := func(subject, email, name, client string) string {
		return idp.Mint(t, testidp.TokenOpts{Subject: subject, Email: email, Name: name, Audience: "codna-mcp", Azp: client})
	}
	owner := signedIn(t, mint("sub-owner", "owner@acme.test", "Owner", "dcr-claude-1"))
	erinClaude := mint("sub-erin", "erin@acme.test", "Erin", "dcr-claude-2")
	erin := signedIn(t, erinClaude)
	if status, _ := erin.do("GET", "/api/auth/me", nil); status != http.StatusOK {
		t.Fatalf("erin: %d", status)
	}
	page := func(title, permission string) string {
		t.Helper()
		status, body := owner.do("POST", "/api/documents", map[string]any{
			"space": "wiki", "title": title, "content": "# " + title + "\n\nNotes.\n",
		})
		if status != http.StatusCreated {
			t.Fatalf("create = %d %v", status, body)
		}
		id := docID(body)
		if status, body := owner.do("POST", "/api/share", map[string]any{
			"documents": []string{id}, "recipient": "erin@acme.test", "permission": permission,
		}); status != http.StatusOK {
			t.Fatalf("share = %d %v", status, body)
		}
		return id
	}
	hiring, notes, lunch := page("Hiring plan", "read"), page("Shared notes", "write"), page("Team lunch", "read")

	call(t, erinClaude, "claude-ai", "get_document", map[string]any{"document": hiring})
	call(t, erinClaude, "claude-ai", "get_document", map[string]any{"document": lunch})
	call(t, erinClaude, "claude-ai", "edit_document", map[string]any{"document": notes, "edits": []map[string]any{
		{"op": "append", "text": "Erin's Claude was here.\n"},
	}})

	for _, id := range []string{hiring, notes} {
		if status, body := owner.do("DELETE", "/api/documents/"+id+"/access?principal=erin@acme.test", nil); status != http.StatusNoContent {
			t.Fatalf("revoke = %d %v", status, body)
		}
	}
	if status, body := owner.do("PATCH", "/api/documents/"+hiring, map[string]any{"title": "Q1 reductions: Sales team"}); status != http.StatusOK {
		t.Fatalf("rename = %d %v", status, body)
	}
	if status, _ := erin.do("GET", "/api/documents/"+hiring, nil); status != http.StatusNotFound {
		t.Fatalf("Erin still reads the page: %d", status)
	}

	status, body := erin.do("GET", "/api/me/ai-week", nil)
	if status != http.StatusOK {
		t.Fatalf("ai-week = %d %v", status, body)
	}
	said := stringOf(body)
	for _, leak := range []string{hiring, notes, "Q1 reductions", "Hiring plan", "Shared notes"} {
		if strings.Contains(said, leak) {
			t.Errorf("Erin's week shows %q, a page she can no longer read: %v", leak, body)
		}
	}
	week := body["tools"].([]any)
	if len(week) != 1 {
		t.Fatalf("Erin's tools = %v", week)
	}
	c := week[0].(map[string]any)
	read, edited := c["read"].([]any), c["edited"].([]any)
	if c["reads"].(float64) != 1 || len(read) != 1 || read[0].(map[string]any)["id"] != lunch || len(edited) != 0 {
		t.Errorf("Erin's Claude this week = %v", c)
	}
}

// The margin marks what a tool wrote, and nothing it only filed or put back.
// Raw is source material as it came: the tool that filed a vendor's email
// wrote none of it. A revert restores what an earlier version said, often
// what a person wrote: only a line that version did not have is the tool's.
func TestTheMarginMarksOnlyWhatAToolWrote(t *testing.T) {
	rs := reads.New(st, nil)
	setup(t, func(c *api.Config) { c.Reads = rs })
	call := serveAITools(t, rs)
	danaClaude := idp.Mint(t, testidp.TokenOpts{Subject: "sub-dana", Email: "dana@acme.test", Name: "Dana", Audience: "codna-mcp", Azp: "dcr-claude-1"})
	dana := signedIn(t, danaClaude)

	written := func(t *testing.T, id string) []map[string]any {
		t.Helper()
		status, body := dana.do("GET", "/api/documents/"+id+"/ai-written", nil)
		if status != http.StatusOK {
			t.Fatalf("ai-written = %d %v", status, body)
		}
		var out []map[string]any
		for _, w := range body["accepted"].([]any) {
			out = append(out, w.(map[string]any))
		}
		return out
	}
	lines := func(w map[string]any) []string {
		var out []string
		for _, l := range w["lines"].([]any) {
			out = append(out, l.(map[string]any)["text"].(string))
		}
		return out
	}
	latestVia := func(t *testing.T, id string) string {
		t.Helper()
		_, body := dana.do("GET", "/api/documents/"+id+"/history", nil)
		via, _ := body["revisions"].([]any)[0].(map[string]any)["via"].(string)
		return via
	}

	t.Run("a capture into raw is its source's writing, not the tool's", func(t *testing.T) {
		res := call(t, danaClaude, "claude-ai", "ingest_text", map[string]any{
			"title": "Vendor email", "source": "an email from the vendor",
			"content": "Hello Dana,\n\nOur prices go up in January.\n\nRegards, the vendor\n",
		})
		id, _ := res.StructuredContent.(map[string]any)["id"].(string)
		if via := latestVia(t, id); via != "mcp:Claude" {
			t.Fatalf("the capture's version = via %q", via)
		}
		if w := written(t, id); len(w) != 0 {
			t.Errorf("the margin says Dana's Claude wrote the vendor's email: %v", w)
		}
		// Filed into the wiki later, it is still the vendor's writing; what
		// the tool writes there from now on is the tool's.
		if status, body := dana.do("POST", "/api/documents/"+id+"/move", map[string]any{
			"address": "wiki:vendors/acme-email",
		}); status != http.StatusOK {
			t.Fatalf("move = %d %v", status, body)
		}
		if w := written(t, id); len(w) != 0 {
			t.Errorf("moved out of raw, the vendor's email is marked as Dana's Claude's: %v", w)
		}
		call(t, danaClaude, "claude-ai", "edit_document", map[string]any{"document": id, "edits": []map[string]any{
			{"op": "append", "text": "Claude's note: ask about a longer contract.\n"},
		}})
		w := written(t, id)
		if len(w) != 1 || strings.Join(lines(w[0]), "|") != "Claude's note: ask about a longer contract." {
			t.Errorf("after the move, what Dana's Claude wrote = %v", w)
		}
	})

	t.Run("a revert puts back a person's text, which the tool did not write", func(t *testing.T) {
		const erins = "Erin's paragraph, as she wrote it."
		status, body := dana.do("POST", "/api/documents", map[string]any{
			"space": "wiki", "title": "Margin plan", "content": "# Margin plan\n\n" + erins + "\n",
		})
		if status != http.StatusCreated {
			t.Fatalf("create = %d %v", status, body)
		}
		id := docID(body)
		call(t, danaClaude, "claude-ai", "edit_document", map[string]any{"document": id, "edits": []map[string]any{
			{"op": "replace", "old": erins, "new": "Claude's paragraph in its place."},
		}})
		call(t, danaClaude, "claude-ai", "revert_document", map[string]any{"document": id, "version": 1})
		if via := latestVia(t, id); via != "mcp:Claude" {
			t.Fatalf("the revert's version = via %q", via)
		}
		w := written(t, id)
		for _, e := range w {
			if e["version"].(float64) == 3 || slices.Contains(lines(e), erins) {
				t.Errorf("the margin marks the revert as the tool's writing: %v", e)
			}
		}
		if len(w) != 1 || w[0]["version"].(float64) != 2 || !slices.Equal(lines(w[0]), []string{"Claude's paragraph in its place."}) {
			t.Errorf("what Dana's Claude wrote = %v", w)
		}

		// Saying it restored a version does not hide what a version adds.
		call(t, danaClaude, "claude-ai", "edit_document", map[string]any{"document": id, "change_summary": "Restored v1", "edits": []map[string]any{
			{"op": "append", "text": "A line Claude added.\n"},
		}})
		w = written(t, id)
		if len(w) != 2 || w[0]["version"].(float64) != 4 || !slices.Equal(lines(w[0]), []string{"A line Claude added."}) {
			t.Errorf("an edit that says it restored v1 = %v", w)
		}
	})
}

// serveAITools serves MCP beside the API, recording reads in rs, and gives
// a call that connects as the named tool, as an MCP client does, and calls
// one tool with a person's token.
func serveAITools(t *testing.T, rs *reads.Service) func(t *testing.T, token, tool, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	return serveAIToolsWith(t, rs, true)
}

// serveAIToolsWith is serveAITools; strict fails the test on a tool's
// error, and otherwise hands the error back to be looked at.
func serveAIToolsWith(t *testing.T, rs *reads.Service, strict bool) func(t *testing.T, token, tool, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tools := mcpserver.New(mcpserver.Config{
		Auth: authSvc, Documents: document.New(st), Ingest: ingest.New(st, blobs),
		People: people.New(st, people.WithAgentIssuer(idp.Issuer())),
		Usage:  usage.New(st, nil), Reads: rs, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		PublicURL: "http://codna.test", OIDCIssuer: idp.Issuer(), OrgName: "Acme",
	})
	mux := http.NewServeMux()
	tools.Register(mux)
	mcpHTTP := httptest.NewServer(mux)
	t.Cleanup(mcpHTTP.Close)
	return func(t *testing.T, token, tool, name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		session, err := mcp.NewClient(&mcp.Implementation{Name: tool, Version: "1.2"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:   mcpHTTP.URL + "/mcp",
			HTTPClient: &http.Client{Transport: &bearer{token: token}},
		}, nil)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		defer session.Close()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || (strict && res.IsError) {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
		return res
	}
}

func stringOf(v any) string {
	var b strings.Builder
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				b.WriteString(k + " ")
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case string:
			b.WriteString(x + " ")
		}
	}
	walk(v)
	return b.String()
}
